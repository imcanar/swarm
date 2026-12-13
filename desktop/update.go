package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	neturl "net/url"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"canalpeer.com/core/route"
)

// Where the current desktop version is announced: Swarm's GitHub releases,
// each with a desktop.json beside its downloads. A list, so a mirror can be added.
var releaseURLs = []string{
	"https://github.com/imcanar/swarm/releases/latest/download/desktop.json",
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
// fallback otherwise.
func manualDownload(bodies [][]byte, platform, version, fallback string) string {
	if platform != "windows" {
		return fallback
	}
	for _, b := range bodies {
		var r struct{ Version, WindowsExe string }
		if json.Unmarshal(b, &r) == nil && r.Version == version && r.WindowsExe != "" && releaseURLOK(r.WindowsExe) {
			return r.WindowsExe
		}
	}
	return fallback
}

// updateKey is the public half of the key that signs releases (base64; made
// by core/cmd/sign gen). While it is empty nothing can be verified, so the
// app never updates itself and only tells the viewer about a new version.
// Swarm's own key (its private half never leaves the maintainer's machine).
var updateKey = "vIFmP16cOfhmWvhLckSfvip7tUPoZqQzsGa+q3MkshM="

// releaseSig is the signature a source gives for version's download on this
// platform ("sig" in desktop.json, by the download's own name), "" if none does.
func releaseSig(bodies [][]byte, platform, version string) string {
	name := map[string]string{"windows": "windows", "darwin": "mac", "linux-x64": "linuxX64", "linux-arm64": "linuxArm64"}[platform]
	for _, b := range bodies {
		var r struct {
			Version string
			Sig     map[string]string
		}
		if json.Unmarshal(b, &r) == nil && r.Version == version && r.Sig[name] != "" {
			return r.Sig[name]
		}
	}
	return ""
}

// verifyRelease checks a downloaded release against its signature: ed25519
// over the file's SHA-256, by updateKey. Whoever can write desktop.json can
// point every install at any file; only this says the file is ours.
func verifyRelease(path, sig string) error {
	key, err := base64.StdEncoding.DecodeString(updateKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("update: this build has no key to verify releases with")
	}
	s, err := base64.StdEncoding.DecodeString(sig)
	if err != nil {
		return errors.New("update: malformed signature")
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
	if !ed25519.Verify(key, h.Sum(nil), s) {
		return errors.New("update: the download is not signed by Swarm")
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
