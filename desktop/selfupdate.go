package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"canalpeer.com/core/route"
)

// Silent self-update: a newer release is downloaded and staged while the app
// runs, and swapped in when the window closes, never mid-match. Anything that
// goes wrong leaves the installed version untouched.

// stageUpdate extracts a release (a zip, a tar.gz on Linux) into dest and
// returns what replaces the installed app: dest itself on Windows,
// dest/Swarm.app on macOS, dest/Swarm on Linux.
func stageUpdate(archive, dest, goos string) (string, error) {
	if goos == "linux" {
		if err := extractTarGz(archive, dest); err != nil {
			return "", err
		}
		root := filepath.Join(dest, "Swarm")
		if _, err := os.Stat(filepath.Join(root, "swarm")); err != nil {
			return "", errors.New("update is missing the app")
		}
		return root, nil
	}
	r, err := zip.OpenReader(archive)
	if err != nil {
		return "", err
	}
	defer r.Close()
	for _, f := range r.File {
		// macOS metadata (AppleDouble "._x", __MACOSX/) is not part of the app,
		// and inside a bundle it breaks the code signature.
		if strings.HasPrefix(f.Name, "__MACOSX/") || strings.HasPrefix(filepath.Base(f.Name), "._") {
			continue
		}
		name, err := safeName(f.Name)
		if err != nil {
			return "", err
		}
		if err := extract(f, filepath.Join(dest, name)); err != nil {
			return "", err
		}
	}
	root, want := dest, filepath.Join(dest, "Swarm.exe")
	if goos == "darwin" {
		root = filepath.Join(dest, "Swarm.app")
		want = filepath.Join(root, "Contents", "MacOS", "swarm")
	}
	if _, err := os.Stat(want); err != nil {
		return "", errors.New("update is missing the app")
	}
	return root, nil
}

// safeName is an archive entry's path, refused if it would land outside the destination.
func safeName(entry string) (string, error) {
	name := filepath.Clean(filepath.FromSlash(entry))
	if filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("unsafe path in update: %q", entry)
	}
	return name, nil
}

// extractTarGz unpacks the Linux release: plain files and folders only.
func extractTarGz(archive, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name, err := safeName(h.Name)
		if err != nil {
			return err
		}
		path := filepath.Join(dest, name)
		switch h.Typeflag {
		case tar.TypeDir:
			err = os.MkdirAll(path, 0o755)
		case tar.TypeReg:
			err = writeFile(path, tr, os.FileMode(h.Mode).Perm())
		default:
			err = fmt.Errorf("unexpected entry in update: %q", h.Name)
		}
		if err != nil {
			return err
		}
	}
}

func writeFile(path string, r io.Reader, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, perm|0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, r); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func extract(f *zip.File, path string) error {
	mode := f.Mode()
	if mode.IsDir() {
		return os.MkdirAll(path, 0o755)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	if mode&os.ModeSymlink != 0 { // frameworks inside the macOS player use them
		target, err := io.ReadAll(rc)
		if err != nil {
			return err
		}
		// A link out of its own folder would let a later entry write through
		// it, outside the staging folder.
		if !filepath.IsLocal(filepath.FromSlash(string(target))) {
			return fmt.Errorf("symlink out of its folder in update: %q", f.Name)
		}
		return os.Symlink(string(target), path)
	}
	return writeFile(path, rc, mode.Perm())
}

// exeName is the app's executable inside its install folder (Windows, Linux).
func exeName(goos string) string {
	if goos == "windows" {
		return "Swarm.exe"
	}
	return "swarm"
}

// applyExeUpdate copies the staged files over the install of the running exe,
// whatever it is called (the Windows download keeps its versioned name): the
// staged executable lands on exe itself. It is first copied whole beside it,
// as exe.new, and flushed to disk: the app killed (or the power cut) mid-copy
// leaves the installed exe as it was, and only a stray exe.new behind
// (cleanupAfterUpdate). The exe that is still running can be renamed but not
// overwritten, so it moves aside as exe.old, and exe.new takes its name: two
// renames in one folder. undo puts the old one back (the other files copied
// stay: they belong to either version).
func applyExeUpdate(staged, exe, goos string) (undo func() error, err error) {
	install := filepath.Dir(exe)
	next, old := exe+".new", exe+".old"
	os.Remove(next)
	found := false
	err = filepath.Walk(staged, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(staged, p)
		dst := filepath.Join(install, rel)
		if info.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		if rel == exeName(goos) {
			found = true
			return copySynced(p, next, info.Mode())
		}
		return copyFile(p, dst, info.Mode())
	})
	if err == nil && !found {
		err = errors.New("update is missing the app")
	}
	if err != nil {
		os.Remove(next)
		return nil, err
	}
	os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		os.Remove(next)
		return nil, err
	}
	if err := os.Rename(next, exe); err != nil {
		os.Rename(old, exe) // keep a working install
		os.Remove(next)
		return nil, err
	}
	syncDir(install)
	return func() error { return os.Rename(old, exe) }, nil
}

// copySynced copies src to dst and waits until it is on disk.
func copySynced(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode.Perm()|0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// syncDir makes the renames in dir last through a power cut, where the
// system allows it (not Windows, which needs no such call): best effort.
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}

// Beside the installed bundle while it is swapped: the new one on its way in,
// the old one until the new one has started once. Hidden, and removed by
// cleanupAfterUpdate if the app died in between.
const macNext, macOld = ".Swarm-update.app", ".Swarm-old.app"

// cleanupAfterUpdate removes what an earlier update left beside the install:
// the old exe (Windows, Linux; a running exe cannot be deleted, so it waits
// for the next start) and a new one cut short, or the old and half-moved
// bundles (macOS).
func cleanupAfterUpdate(target, goos string) {
	if goos != "darwin" {
		os.Remove(target + ".old")
		os.Remove(target + ".new")
		return
	}
	dir := filepath.Dir(target)
	os.RemoveAll(filepath.Join(dir, macNext))
	os.RemoveAll(filepath.Join(dir, macOld))
}

// applyMacUpdate swaps the whole bundle; macOS lets a running app's bundle
// move. The new bundle is first brought beside the installed one, so the swap
// itself is two renames in one folder: staging may sit on another volume than
// the app (an external disk), where a rename cannot reach. undo puts the old
// bundle back; done discards it.
func applyMacUpdate(staged, installed string) (undo, done func() error, err error) {
	dir := filepath.Dir(installed)
	next, old := filepath.Join(dir, macNext), filepath.Join(dir, macOld)
	os.RemoveAll(next)
	os.RemoveAll(old)
	if err := os.Rename(staged, next); err != nil {
		if err := copyTree(staged, next); err != nil {
			os.RemoveAll(next)
			return nil, nil, err
		}
	}
	if err := os.Rename(installed, old); err != nil {
		os.RemoveAll(next)
		return nil, nil, err
	}
	if err := os.Rename(next, installed); err != nil {
		os.Rename(old, installed)
		os.RemoveAll(next)
		return nil, nil, err
	}
	undo = func() error {
		if err := os.Rename(installed, next); err != nil {
			return err
		}
		if err := os.Rename(old, installed); err != nil {
			os.Rename(next, installed)
			return err
		}
		return os.RemoveAll(next)
	}
	return undo, func() error { return os.RemoveAll(old) }, nil
}

// copyTree copies a bundle: folders, files with their modes, and symlinks as
// symlinks (the player's frameworks use them).
func copyTree(src, dst string) error {
	return filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(dst, rel)
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(target, to)
		case info.IsDir():
			return os.MkdirAll(to, 0o755)
		}
		return copyFile(p, to, info.Mode())
	})
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	return writeFile(dst, in, mode.Perm())
}

// maxRelease bounds a download: a release is tens of MB, and whoever can
// change desktop.json must not be able to fill the disk before the signature
// check refuses the file.
const maxRelease = 512 << 20

func download(url, path string) error {
	c := route.HTTPClient(10 * time.Minute)
	resp, err := c.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download: %s", resp.Status)
	}
	return saveLimited(resp.Body, path, maxRelease)
}

// saveLimited writes r to path, failing (and removing path) past limit bytes
// or on any write error, a full disk say: no partial file stays behind.
func saveLimited(r io.Reader, path string, limit int64) error {
	out, err := os.Create(path)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(r, limit+1))
	if err == nil && n > limit {
		err = errors.New("download: larger than any release")
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}

// staged is an update ready to swap in when the app closes: root inside the
// staging folder dir (prepareUpdate's), which applyUpdate removes.
type staged struct{ version, root, dir string }

// selfUpdateTarget is what an update replaces (the bundle on macOS, the
// running executable elsewhere), or ok=false when the app runs from somewhere
// it cannot rewrite (a read-only or translocated location) or has no key to
// verify a release with: then the viewer is told about the new version instead.
func selfUpdateTarget(goos string) (string, bool) {
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	if updateKey == "" {
		return "", false
	}
	exe, _ = filepath.EvalSymlinks(exe)
	target, parent := exe, filepath.Dir(exe)
	if goos == "darwin" {
		target = filepath.Clean(filepath.Join(filepath.Dir(exe), "..", ".."))
		parent = filepath.Dir(target)
		if !strings.HasSuffix(target, ".app") || strings.Contains(target, "/AppTranslocation/") {
			return "", false
		}
	}
	probe := filepath.Join(parent, ".swarm-write-test")
	if err := os.WriteFile(probe, nil, 0o600); err != nil {
		return "", false
	}
	os.Remove(probe)
	return target, true
}

// prepareUpdate downloads a release of version for platform (updatePlatform)
// from the first source that serves it with a good signature and stages it
// under dir. Whatever fails, nothing is left in dir; once staged, only the
// staged files are. The error is errUnverified when every source served a
// file the signature is not of.
func prepareUpdate(version, platform string, urls []string, sig, dir, goos string) (s *staged, err error) {
	os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(dir) // a partial download or a half-extracted release
		}
	}()
	zipPath := filepath.Join(dir, "release") // a zip, or a tar.gz on Linux
	err = errors.New("update: no download")
	unverified := 0
	for _, u := range urls {
		if err = download(u, zipPath); err == nil {
			if err = verifyRelease(zipPath, sig, version, platform); err == nil {
				break
			}
			if errors.Is(err, errUnverified) {
				unverified++
			}
		}
	}
	if err != nil {
		// errUnverified only when every source served a wrong file: one that
		// could not be reached may serve the right one next time.
		if errors.Is(err, errUnverified) && unverified < len(urls) {
			err = errors.New(err.Error())
		}
		return nil, err
	}
	root, err := stageUpdate(zipPath, filepath.Join(dir, "staged"), goos)
	if err != nil {
		return nil, err
	}
	os.Remove(zipPath)
	return &staged{version, root, dir}, nil
}

// applyUpdate swaps the staged release in; called once the window has closed.
// The new version is then started once (selfTestArg): if it does not run, or
// says it is another version, the old one is put back. Either failure is
// remembered (update-failed), so the version is offered as a download next
// time instead of being installed and undone at every close. The staging
// folder goes either way: nothing in it is of use any more.
func applyUpdate(s *staged, target, dataDir, goos string) error {
	if s.dir != "" {
		defer os.RemoveAll(s.dir)
	}
	var undo, done func() error
	var err error
	if goos != "darwin" {
		undo, err = applyExeUpdate(s.root, target, goos)
		done = func() error { return nil } // the old exe is still running: cleanupAfterUpdate
	} else {
		undo, done, err = applyMacUpdate(s.root, target)
	}
	if err == nil {
		if err = runSelfTest(updatedExe(target, goos), s.version); err != nil {
			if uerr := undo(); uerr != nil {
				err = fmt.Errorf("%v; putting the old version back: %v", err, uerr)
			}
		} else {
			done()
		}
	}
	if err != nil {
		markFailed(dataDir, s.version)
		return err
	}
	return os.WriteFile(filepath.Join(dataDir, "updated-to"), []byte(s.version), 0o600)
}

// updatedExe is the executable inside what an update replaced.
func updatedExe(target, goos string) string {
	if goos == "darwin" {
		return filepath.Join(target, "Contents", "MacOS", "swarm")
	}
	return target
}

// selfTestArg makes the app print its version and exit, touching nothing:
// how the version being replaced checks the new one runs at all (a damaged
// download, a binary macOS refuses to start, a release built with the wrong
// version). Every future version must keep answering it, or its update is
// undone.
const selfTestArg = "--swarm-self-test"

// selfTest answers selfTestArg; it reports whether it did, and then the
// process must end without doing anything else.
func selfTest(args []string, version string) bool {
	if len(args) != 2 || args[1] != selfTestArg {
		return false
	}
	os.Stdout.WriteString(version + "\n")
	return true
}

// runSelfTest starts exe with selfTestArg and checks it says version. A
// variable, so tests need no real executable.
var runSelfTest = func(exe, version string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second) // a first start may be scanned
	defer cancel()
	out, err := exec.CommandContext(ctx, exe, selfTestArg).Output()
	if err != nil {
		return fmt.Errorf("the new version does not start: %v", err)
	}
	return checkSelfTest(out, version)
}

// checkSelfTest: the version is the last word the new binary prints.
func checkSelfTest(out []byte, version string) error {
	lines := strings.Fields(string(out))
	if len(lines) == 0 || lines[len(lines)-1] != version {
		return fmt.Errorf("the new version says %q, not %s", strings.TrimSpace(string(out)), version)
	}
	return nil
}

// applyFailed reports whether this version failed before: swapping it in (an
// install folder the user cannot write, say) or its signature. It is then
// offered as a download instead of failing the same way at every start or
// close without a word. Only the version named: a later one gets its own try.
func applyFailed(dataDir, version string) bool {
	b, err := os.ReadFile(filepath.Join(dataDir, "update-failed"))
	return err == nil && string(b) == version
}

// markFailed remembers that version failed (applyFailed).
func markFailed(dataDir, version string) {
	os.WriteFile(filepath.Join(dataDir, "update-failed"), []byte(version), 0o600)
}
