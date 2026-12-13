package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"canalpeer.com/core/route"
)

// repoReleases is where every Swarm release is published
// (scripts/publish-github.sh), and the only place a download by hand may lead.
const repoReleases = repoURL + "/releases/"

// Where the current desktop version is announced: Swarm's GitHub releases,
// each with a desktop.json beside its downloads. A list, so a mirror can be added.
var releaseURLs = []string{
	repoReleases + "latest/download/desktop.json",
}

var semver = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)$`)

// parseVersion reads "major.minor.patch"; ok is false for anything else.
func parseVersion(v string) (n [3]int, ok bool) {
	m := semver.FindStringSubmatch(v)
	if m == nil {
		return n, false
	}
	for i := range n {
		var err error
		if n[i], err = strconv.Atoi(m[i+1]); err != nil {
			return n, false
		}
	}
	return n, true
}

// newerVersion reports whether a is a later version than b, part by part (so
// 1.10.0 is after 1.9.0). A malformed a is never newer; a malformed b is older
// than any well-formed a.
func newerVersion(a, b string) bool {
	x, ok := parseVersion(a)
	if !ok {
		return false
	}
	y, ok := parseVersion(b)
	if !ok {
		return true
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

// updatePlatform is what desktop.json calls this build: the OS, plus the
// architecture on Linux, the only one released for two.
func updatePlatform(goos, goarch string) string {
	if goos == "linux" {
		return map[string]string{"amd64": "linux-x64", "arm64": "linux-arm64"}[goarch]
	}
	return goos
}

func parseDesktopRelease(body []byte, platform string) (version, url string, ok bool) {
	var r struct {
		Version, Windows, Mac string
		LinuxX64              string `json:"linuxX64"`
		LinuxArm64            string `json:"linuxArm64"`
	}
	if json.Unmarshal(body, &r) != nil {
		return "", "", false
	}
	if _, ok := parseVersion(r.Version); !ok {
		return "", "", false
	}
	url = map[string]string{"windows": r.Windows, "darwin": r.Mac, "linux-x64": r.LinuxX64, "linux-arm64": r.LinuxArm64}[platform]
	if !releaseURLOK(url) {
		return "", "", false
	}
	return r.Version, url, true
}

// releaseURLOK: https only; plain http only to this machine, for testing the update path.
func releaseURLOK(url string) bool {
	u, err := neturl.Parse(url)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http" && u.Hostname() == "127.0.0.1")
}

// manualDownload is what a viewer fetches by hand for version: on Windows the
// installer-free exe ("windowsExe"), not the zip that self-updates take;
// archive otherwise. Nothing checks what the viewer runs from there, so it
// must be that version's own download in Swarm's releases (manualURLOK);
// anything else gives the releases page instead.
func manualDownload(bodies [][]byte, platform, version, archive string) string {
	if platform == "windows" {
		for _, b := range bodies {
			var r struct{ Version, WindowsExe string }
			if json.Unmarshal(b, &r) == nil && r.Version == version && manualURLOK(r.WindowsExe, version) {
				return r.WindowsExe
			}
		}
	}
	if manualURLOK(archive, version) {
		return archive
	}
	return repoReleases + "latest"
}

// manualURLOK: a download of version in Swarm's GitHub releases, under its
// own tag, written plainly: no escapes or dot segments a browser would
// resolve to somewhere else.
func manualURLOK(url, version string) bool {
	u, err := neturl.Parse(url)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" || path.Clean(u.Path) != u.Path {
		return false
	}
	return parseVersionOK(version) && u.String() == url && strings.HasPrefix(url, repoReleases+"download/v"+version+"/")
}

func parseVersionOK(v string) bool { _, ok := parseVersion(v); return ok }

// updateKey is the public half of the key that signs releases (base64; made
// by core/cmd/sign gen). While it is empty nothing can be verified, so the
// app never updates itself and only tells the viewer about a new version.
// Swarm's own key (its private half never leaves the maintainer's machine).
var updateKey = "vIFmP16cOfhmWvhLckSfvip7tUPoZqQzsGa+q3MkshM="

// sigName is what desktop.json calls platform's download: its key in the
// "sig" and "sig2" maps, and the name sig2 signs.
func sigName(platform string) string {
	return map[string]string{"windows": "windows", "darwin": "mac", "linux-x64": "linuxX64", "linux-arm64": "linuxArm64"}[platform]
}

// releaseSig is the signature a source gives for version's download on this
// platform ("sig2" in desktop.json, by the download's name), "" if none does.
// The older "sig", over the archive alone, stays in desktop.json for the
// 1.0.0 installs that only know it, and is never taken here: it would let any
// genuine archive pass for whatever version desktop.json announces.
func releaseSig(bodies [][]byte, platform, version string) string {
	name := sigName(platform)
	for _, b := range bodies {
		var r struct {
			Version string
			Sig2    map[string]string `json:"sig2"`
		}
		if json.Unmarshal(b, &r) == nil && r.Version == version && r.Sig2[name] != "" {
			return r.Sig2[name]
		}
	}
	return ""
}

// signedMessage is what a release's "sig2" signs (core/cmd/sign makes it the
// same way): the archive's SHA-256 (32 bytes), the version as announced
// ("1.2.3", ASCII), one zero byte, and the download's name in desktop.json
// ("windows", "mac", "linuxX64" or "linuxArm64", ASCII). A genuine archive
// then cannot be announced as another version, nor offered to another platform.
func signedMessage(sum []byte, version, name string) []byte {
	msg := append(append([]byte{}, sum...), version...)
	return append(append(msg, 0), name...)
}

// errUnverified: a release was downloaded and its signature does not hold.
// Unlike a failed download, trying again would end the same way.
var errUnverified = errors.New("update: the download is not signed by Swarm")

// verifyRelease checks a downloaded release of version for platform against
// its signature: ed25519 by updateKey over signedMessage. Whoever can write
// desktop.json can point every install at any file and call it any version;
// only this says the file is ours, and that version for this platform.
func verifyRelease(path, sig, version, platform string) error {
	key, err := base64.StdEncoding.DecodeString(updateKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("update: this build has no key to verify releases with")
	}
	name := sigName(platform)
	if name == "" || !parseVersionOK(version) {
		return fmt.Errorf("update: no release %q for %q", version, platform)
	}
	s, err := base64.StdEncoding.DecodeString(sig)
	if err != nil || len(s) != ed25519.SignatureSize {
		return fmt.Errorf("%w (malformed signature)", errUnverified)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if !ed25519.Verify(key, signedMessage(h.Sum(nil), version, name), s) {
		return errUnverified
	}
	return nil
}

// pickRelease takes the newest version any source announces, with the
// download of every source that announces it, in the sources' order.
func pickRelease(bodies [][]byte, platform string) (version string, urls []string, ok bool) {
	for _, b := range bodies {
		v, u, ok := parseDesktopRelease(b, platform)
		switch {
		case !ok:
		case newerVersion(v, version):
			version, urls = v, []string{u}
		case v == version:
			urls = append(urls, u)
		}
	}
	return version, urls, version != ""
}

// release is a newer version found by checkForUpdate.
type release struct {
	version string
	urls    []string // the signed archive, from every source that has it
	sig     string
	manual  string // what the viewer downloads by hand when the app cannot update itself
}

// checkForUpdate returns a newer release for this OS, or ok=false (no network
// bothers nobody). reached says whether any source answered at all, so a check
// by hand can tell "nothing newer" from "no connection".
func checkForUpdate(current string) (r release, ok, reached bool) {
	c := route.HTTPClient(15 * time.Second) // through WARP when the viewer chose it
	sources := releaseURLs
	if v := os.Getenv("CANALPEER_RELEASE_URL"); v != "" { // for testing the update path
		sources = []string{v}
	}
	bodies := make([][]byte, len(sources))
	var answered atomic.Bool
	var wg sync.WaitGroup
	for i, u := range sources {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := c.Get(u)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			answered.Store(true)
			if resp.StatusCode == http.StatusOK {
				bodies[i], _ = io.ReadAll(io.LimitReader(resp.Body, 64<<10))
			}
		}()
	}
	wg.Wait()
	platform := updatePlatform(runtime.GOOS, runtime.GOARCH)
	version, urls, ok := pickRelease(bodies, platform)
	if !ok || !newerVersion(version, current) {
		return release{}, false, answered.Load()
	}
	return release{version, urls, releaseSig(bodies, platform, version), manualDownload(bodies, platform, version, urls[0])}, true, true
}

func openInBrowser(url string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "linux":
		return exec.Command("xdg-open", url).Start()
	}
	return exec.Command("open", url).Start()
}
