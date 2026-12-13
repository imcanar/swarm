package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeZip(t *testing.T, files map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "u.zip")
	f, _ := os.Create(path)
	w := zip.NewWriter(f)
	for name, body := range files {
		e, _ := w.Create(name)
		e.Write([]byte(body))
	}
	w.Close()
	f.Close()
	return path
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestStageWindowsUpdate(t *testing.T) {
	z := writeZip(t, map[string]string{"Swarm.exe": "new", "mpv/mpv.exe": "mpv2"})
	root, err := stageUpdate(z, t.TempDir(), "windows")
	if err != nil || read(t, filepath.Join(root, "Swarm.exe")) != "new" {
		t.Fatalf("root %q err %v", root, err)
	}
}

func TestStageMacUpdate(t *testing.T) {
	z := writeZip(t, map[string]string{"Swarm.app/Contents/MacOS/swarm": "new"})
	root, err := stageUpdate(z, t.TempDir(), "darwin")
	if err != nil || filepath.Base(root) != "Swarm.app" {
		t.Fatalf("root %q err %v", root, err)
	}
}

// ditto keeps macOS metadata as "._name" entries; inside a bundle they break its signature.
func TestStageSkipsAppleDoubleFiles(t *testing.T) {
	z := writeZip(t, map[string]string{
		"Swarm.app/Contents/MacOS/swarm":   "new",
		"Swarm.app/Contents/MacOS/._swarm": "meta",
		"__MACOSX/Swarm.app/._Contents":    "meta",
	})
	dest := t.TempDir()
	if _, err := stageUpdate(z, dest, "darwin"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"Swarm.app/Contents/MacOS/._swarm", "__MACOSX"} {
		if _, err := os.Stat(filepath.Join(dest, p)); !os.IsNotExist(err) {
			t.Errorf("%s extracted", p)
		}
	}
}

func TestStageRejectsIncompleteOrHostileZips(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"no exe":   {"mpv/mpv.exe": "x"},
		"zip slip": {"Swarm.exe": "x", "../../evil": "x"},
	} {
		if _, err := stageUpdate(writeZip(t, files), t.TempDir(), "windows"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestApplyWindowsUpdateKeepsTheRunningExeAside(t *testing.T) {
	install, staged := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(install, "Swarm.exe"), []byte("old"), 0o755)
	os.MkdirAll(filepath.Join(install, "mpv"), 0o755)
	os.WriteFile(filepath.Join(install, "mpv", "mpv.exe"), []byte("mpv1"), 0o755)
	os.WriteFile(filepath.Join(staged, "Swarm.exe"), []byte("new"), 0o755)
	os.MkdirAll(filepath.Join(staged, "mpv"), 0o755)
	os.WriteFile(filepath.Join(staged, "mpv", "mpv.exe"), []byte("mpv2"), 0o755)
	if _, err := applyExeUpdate(staged, filepath.Join(install, "Swarm.exe"), "windows"); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(install, "Swarm.exe")) != "new" ||
		read(t, filepath.Join(install, "Swarm.exe.old")) != "old" ||
		read(t, filepath.Join(install, "mpv", "mpv.exe")) != "mpv2" {
		t.Fatal("not applied")
	}
	cleanupAfterUpdate(filepath.Join(install, "Swarm.exe"), "windows")
	if _, err := os.Stat(filepath.Join(install, "Swarm.exe.old")); !os.IsNotExist(err) {
		t.Fatal(".old left behind")
	}
}

// The new exe is written beside the installed one and only then renamed onto
// it: an update cut short leaves the installed exe whole, and its stray
// .new goes at the next start.
func TestApplyExeUpdateNeverLeavesAHalfWrittenExe(t *testing.T) {
	install, staged := t.TempDir(), t.TempDir()
	exe := filepath.Join(install, "swarm")
	os.WriteFile(exe, []byte("old"), 0o755)
	os.WriteFile(exe+".new", []byte("half"), 0o755) // an earlier update killed mid-copy
	os.WriteFile(filepath.Join(staged, "README"), []byte("notes"), 0o644)
	if _, err := applyExeUpdate(staged, exe, "linux"); err == nil {
		t.Fatal("applied an update without the app")
	}
	if read(t, exe) != "old" {
		t.Fatal("the installed exe was touched")
	}
	for _, left := range []string{".new", ".old"} {
		if _, err := os.Stat(exe + left); !os.IsNotExist(err) {
			t.Fatalf("%s left behind", left)
		}
	}
	os.WriteFile(filepath.Join(staged, "swarm"), []byte("new"), 0o755)
	undo, err := applyExeUpdate(staged, exe, "linux")
	if err != nil {
		t.Fatal(err)
	}
	if read(t, exe) != "new" || read(t, exe+".old") != "old" {
		t.Fatal("not swapped")
	}
	if _, err := os.Stat(exe + ".new"); !os.IsNotExist(err) {
		t.Fatal(".new left behind")
	}
	if info, _ := os.Stat(exe); info.Mode().Perm()&0o100 == 0 {
		t.Fatal("lost its executable bit")
	}
	if err := undo(); err != nil || read(t, exe) != "old" {
		t.Fatalf("undo: %v", err)
	}
	os.WriteFile(exe+".new", []byte("half"), 0o755)
	cleanupAfterUpdate(exe, "linux")
	if _, err := os.Stat(exe + ".new"); !os.IsNotExist(err) {
		t.Fatal("stray .new kept")
	}
}

func TestApplyMacUpdateSwapsTheBundle(t *testing.T) {
	dir := t.TempDir()
	installed := filepath.Join(dir, "Applications", "Swarm.app")
	staged := filepath.Join(dir, "staged", "Swarm.app")
	for p, body := range map[string]string{
		filepath.Join(installed, "Contents", "MacOS", "swarm"): "old",
		filepath.Join(staged, "Contents", "MacOS", "swarm"):    "new",
	} {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o755)
	}
	undo, done, err := applyMacUpdate(staged, installed)
	if err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(installed, "Contents", "MacOS", "swarm")) != "new" {
		t.Fatal("not swapped")
	}
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(installed, "Contents", "MacOS", "swarm")) != "old" {
		t.Fatal("undo did not bring the old bundle back")
	}
	if _, err := os.Stat(filepath.Join(dir, "Applications", macNext)); !os.IsNotExist(err) {
		t.Fatal("undo left the new bundle behind")
	}
	if done == nil {
		t.Fatal("no done")
	}
}

// Swapped and kept: done drops the old bundle, and the folder holds only the app.
func TestApplyMacUpdateDoneLeavesOnlyTheApp(t *testing.T) {
	dir := t.TempDir()
	apps := filepath.Join(dir, "Applications")
	installed, staged := filepath.Join(apps, "Swarm.app"), filepath.Join(dir, "staged", "Swarm.app")
	for p, body := range map[string]string{
		filepath.Join(installed, "Contents", "MacOS", "swarm"): "old",
		filepath.Join(staged, "Contents", "MacOS", "swarm"):    "new",
	} {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o755)
	}
	os.MkdirAll(filepath.Join(staged, "Contents", "Frameworks"), 0o755)
	os.Symlink("../MacOS/swarm", filepath.Join(staged, "Contents", "Frameworks", "link"))
	_, done, err := applyMacUpdate(staged, installed)
	if err != nil {
		t.Fatal(err)
	}
	done()
	entries, _ := os.ReadDir(apps)
	if len(entries) != 1 || entries[0].Name() != "Swarm.app" {
		t.Fatalf("left %v", entries)
	}
	if target, _ := os.Readlink(filepath.Join(installed, "Contents", "Frameworks", "link")); target != "../MacOS/swarm" {
		t.Fatalf("symlink became %q", target)
	}
}

// Staging on another volume than the app: the bundle is copied, symlinks and modes kept.
func TestCopyTreeKeepsSymlinksAndModes(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "a.app"), filepath.Join(t.TempDir(), "b.app")
	os.MkdirAll(filepath.Join(src, "Contents", "MacOS"), 0o755)
	os.WriteFile(filepath.Join(src, "Contents", "MacOS", "swarm"), []byte("bin"), 0o755)
	os.Symlink("MacOS/swarm", filepath.Join(src, "Contents", "link"))
	if err := copyTree(src, dst); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dst, "Contents", "MacOS", "swarm"))
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("binary: %v %v", info, err)
	}
	if target, _ := os.Readlink(filepath.Join(dst, "Contents", "link")); target != "MacOS/swarm" {
		t.Fatalf("symlink became %q", target)
	}
}

// A new version that does not start, or says it is another version, is undone
// and remembered; one that runs stays, and the old exe waits for the next start.
func TestApplyUpdateUndoesAVersionThatDoesNotRun(t *testing.T) {
	old := runSelfTest
	t.Cleanup(func() { runSelfTest = old })
	for name, c := range map[string]struct {
		test   error
		want   string
		failed bool
	}{
		"runs":           {nil, "new", false},
		"does not start": {errors.New("killed"), "old", true},
	} {
		t.Run(name, func(t *testing.T) {
			data, install, dir := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "next")
			next := filepath.Join(dir, "staged", "Swarm")
			exe := filepath.Join(install, "swarm")
			os.WriteFile(exe, []byte("old"), 0o755)
			os.MkdirAll(next, 0o755)
			os.WriteFile(filepath.Join(next, "swarm"), []byte("new"), 0o755)
			var tested string
			runSelfTest = func(path, version string) error {
				tested = path + " " + version
				return c.test
			}
			err := applyUpdate(&staged{"1.2.3", next, dir}, exe, data, "linux")
			if (err != nil) != c.failed || tested != exe+" 1.2.3" {
				t.Fatalf("err %v, tested %q", err, tested)
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatal("the staging folder stayed")
			}
			if got := read(t, exe); got != c.want {
				t.Fatalf("installed %q", got)
			}
			if applyFailed(data, "1.2.3") != c.failed {
				t.Fatal("failure not remembered")
			}
			if _, err := os.Stat(filepath.Join(data, "updated-to")); os.IsNotExist(err) != c.failed {
				t.Fatal("updated-to wrong")
			}
		})
	}
}

func TestApplyMacUpdateUndoesAVersionThatDoesNotRun(t *testing.T) {
	old := runSelfTest
	t.Cleanup(func() { runSelfTest = old })
	runSelfTest = func(path, version string) error {
		if filepath.Base(path) != "swarm" || read(t, path) != "new" {
			t.Errorf("tested %s", path)
		}
		return errors.New("says 1.2.2")
	}
	dir, data := t.TempDir(), t.TempDir()
	installed, next := filepath.Join(dir, "Applications", "Swarm.app"), filepath.Join(dir, "staged", "Swarm.app")
	for p, body := range map[string]string{
		filepath.Join(installed, "Contents", "MacOS", "swarm"): "old",
		filepath.Join(next, "Contents", "MacOS", "swarm"):      "new",
	} {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o755)
	}
	if applyUpdate(&staged{version: "1.2.3", root: next}, installed, data, "darwin") == nil {
		t.Fatal("kept a version that does not run")
	}
	if read(t, filepath.Join(installed, "Contents", "MacOS", "swarm")) != "old" || !applyFailed(data, "1.2.3") {
		t.Fatal("not undone")
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "Applications"))
	if len(entries) != 1 {
		t.Fatalf("left %v", entries)
	}
}

func TestSelfTest(t *testing.T) {
	if selfTest([]string{"swarm"}, "1.2.3") || selfTest([]string{"swarm", "acestream://x"}, "1.2.3") ||
		selfTest([]string{"swarm", selfTestArg, "x"}, "1.2.3") {
		t.Fatal("answered without being asked")
	}
	if checkSelfTest([]byte("1.2.3\n"), "1.2.3") != nil || checkSelfTest([]byte("noise\n1.2.3\r\n"), "1.2.3") != nil {
		t.Fatal("refused the right version")
	}
	for _, out := range []string{"", "1.2.2\n", "1.2.3 extra"} {
		if checkSelfTest([]byte(out), "1.2.3") == nil {
			t.Errorf("accepted %q", out)
		}
	}
}

// The test binary answers selfTestArg as version 9.9.9 (TestMain).
const testBinaryVersion = "9.9.9"

func TestMain(m *testing.M) {
	if selfTest(os.Args, testBinaryVersion) {
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// The real thing: this test binary stands in for the new version.
func TestRunSelfTestRunsTheBinary(t *testing.T) {
	exe, _ := os.Executable()
	if err := runSelfTest(exe, testBinaryVersion); err != nil {
		t.Fatal(err)
	}
	if err := runSelfTest(exe, "1.2.3"); err == nil {
		t.Fatal("another version passed")
	}
	if err := runSelfTest(filepath.Join(t.TempDir(), "missing"), "1.2.3"); err == nil {
		t.Fatal("a missing binary passed")
	}
}

func TestPrepareUpdateLeavesNothingWhenItFails(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "next")
	if _, err := prepareUpdate("1.2.3", "linux-x64", []string{"http://127.0.0.1:1/x.zip"}, "", dir, "linux"); err == nil {
		t.Fatal("prepared from nowhere")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("left the download folder")
	}
	if _, err := prepareUpdate("1.2.3", "linux-x64", nil, "", dir, "linux"); err == nil {
		t.Fatal("prepared without a source")
	}
}

// A release is staged only with a signature of that very version for this
// platform; a file that every source serves unsigned is errUnverified (the
// same next time), while a source not reached leaves it open.
func TestPrepareUpdateDemandsTheVersionsSignature(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	old := updateKey
	t.Cleanup(func() { updateKey = old })
	updateKey = base64.StdEncoding.EncodeToString(pub)
	archive := writeTarGz(t, []tar.Header{
		{Name: "Swarm/", Typeflag: tar.TypeDir, Mode: 0o755},
		{Name: "Swarm/swarm", Typeflag: tar.TypeReg, Mode: 0o755},
	}, "x")
	body, _ := os.ReadFile(archive)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(body) }))
	defer srv.Close()
	sum := sha256.Sum256(body)
	sigOf := func(version, name string) string {
		return base64.StdEncoding.EncodeToString(ed25519.Sign(priv, signedMessage(sum[:], version, name)))
	}
	dir := filepath.Join(t.TempDir(), "next")
	_, err := prepareUpdate("2.0.0", "linux-x64", []string{srv.URL, srv.URL}, sigOf("1.0.0", "linuxX64"), dir, "linux")
	if !errors.Is(err, errUnverified) {
		t.Fatalf("an old release as 2.0.0: %v", err)
	}
	_, err = prepareUpdate("2.0.0", "linux-x64", []string{"http://127.0.0.1:1/x", srv.URL}, sigOf("1.0.0", "linuxX64"), dir, "linux")
	if err == nil || errors.Is(err, errUnverified) {
		t.Fatalf("a source not reached: %v", err)
	}
	s, err := prepareUpdate("2.0.0", "linux-x64", []string{srv.URL}, sigOf("2.0.0", "linuxX64"), dir, "linux")
	if err != nil || s.version != "2.0.0" || s.root != filepath.Join(dir, "staged", "Swarm") {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestSaveLimited(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := saveLimited(strings.NewReader("12345"), path, 5); err != nil || read(t, path) != "12345" {
		t.Fatalf("at the limit: %v", err)
	}
	if err := saveLimited(strings.NewReader("123456"), path, 5); err == nil {
		t.Fatal("took more than the limit")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("left a partial file")
	}
}

// Against a real release zip: CANALPEER_MAC_ZIP=dist/Swarm-x-mac.zip go test -run TestStageRealMacZip
func TestStageRealMacZip(t *testing.T) {
	z := os.Getenv("CANALPEER_MAC_ZIP")
	if z == "" {
		t.Skip("set CANALPEER_MAC_ZIP")
	}
	dest := os.Getenv("CANALPEER_STAGE_DIR")
	root, err := stageUpdate(z, dest, "darwin")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"Contents/MacOS/swarm", "Contents/Resources/Swarm.app/Contents/MacOS/mpv"} {
		info, err := os.Stat(filepath.Join(root, p))
		if err != nil || info.Mode()&0o111 == 0 {
			t.Fatalf("%s not executable: %v %v", p, info, err)
		}
	}
}

func writeTarGz(t *testing.T, entries []tar.Header, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "release")
	f, _ := os.Create(path)
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, h := range entries {
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(body))
		}
		tw.WriteHeader(&h)
		if h.Typeflag == tar.TypeReg {
			tw.Write([]byte(body))
		}
	}
	tw.Close()
	gz.Close()
	f.Close()
	return path
}

func TestStageLinuxUpdateKeepsTheExecutableBit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows files have no executable bit")
	}
	z := writeTarGz(t, []tar.Header{
		{Name: "Swarm/", Typeflag: tar.TypeDir, Mode: 0o755},
		{Name: "Swarm/swarm", Typeflag: tar.TypeReg, Mode: 0o755},
		{Name: "Swarm/THIRD-PARTY-NOTICES.txt", Typeflag: tar.TypeReg, Mode: 0o644},
	}, "x")
	dest := t.TempDir()
	root, err := stageUpdate(z, dest, "linux")
	if err != nil || root != filepath.Join(dest, "Swarm") {
		t.Fatal(root, err)
	}
	if fi, err := os.Stat(filepath.Join(root, "swarm")); err != nil || fi.Mode().Perm()&0o100 == 0 {
		t.Fatal("not executable", err)
	}
}

func TestStageLinuxUpdateRefusesBadArchives(t *testing.T) {
	for name, entries := range map[string][]tar.Header{
		"no app":  {{Name: "Swarm/THIRD-PARTY-NOTICES.txt", Typeflag: tar.TypeReg, Mode: 0o644}},
		"escapes": {{Name: "../swarm", Typeflag: tar.TypeReg, Mode: 0o755}},
		"symlink": {{Name: "Swarm/swarm", Typeflag: tar.TypeSymlink, Linkname: "/bin/sh"}},
	} {
		if _, err := stageUpdate(writeTarGz(t, entries, "x"), t.TempDir(), "linux"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestApplyLinuxUpdateReplacesTheBinary(t *testing.T) {
	install, staged := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(install, "swarm"), []byte("old"), 0o755)
	os.WriteFile(filepath.Join(staged, "swarm"), []byte("new"), 0o755)
	if _, err := applyExeUpdate(staged, filepath.Join(install, "swarm"), "linux"); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(install, "swarm")) != "new" {
		t.Fatal("not applied")
	}
	cleanupAfterUpdate(filepath.Join(install, "swarm"), "linux")
	if _, err := os.Stat(filepath.Join(install, "swarm.old")); !os.IsNotExist(err) {
		t.Fatal(".old left behind")
	}
}

// The Windows download keeps its versioned name: the update replaces that
// file, not a Swarm.exe that is not there.
func TestApplyWindowsUpdateToAnExeWithItsDownloadName(t *testing.T) {
	install, staged := t.TempDir(), t.TempDir()
	exe := filepath.Join(install, "Swarm-1.6.1-windows-x64.exe")
	os.WriteFile(exe, []byte("old"), 0o755)
	os.WriteFile(filepath.Join(staged, "Swarm.exe"), []byte("new"), 0o755)
	if _, err := applyExeUpdate(staged, exe, "windows"); err != nil {
		t.Fatal(err)
	}
	if read(t, exe) != "new" || read(t, exe+".old") != "old" {
		t.Fatal("not applied to the running exe")
	}
	if _, err := os.Stat(filepath.Join(install, "Swarm.exe")); !os.IsNotExist(err) {
		t.Fatal("left a second exe beside the running one")
	}
}

// A link out of its folder would let the next entry write outside staging.
func TestStageRefusesSymlinkOutOfItsFolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "u.zip")
	f, _ := os.Create(path)
	w := zip.NewWriter(f)
	h := &zip.FileHeader{Name: "Swarm.app/x"}
	h.SetMode(os.ModeSymlink | 0o777)
	e, _ := w.CreateHeader(h)
	e.Write([]byte("../../.."))
	e, _ = w.Create("Swarm.app/Contents/MacOS/swarm")
	e.Write([]byte("bin"))
	w.Close()
	f.Close()
	if _, err := stageUpdate(path, t.TempDir(), "darwin"); err == nil {
		t.Fatal("accepted a symlink leaving the bundle")
	}
}

func TestVerifyRelease(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	old := updateKey
	t.Cleanup(func() { updateKey = old })
	file := filepath.Join(t.TempDir(), "release")
	os.WriteFile(file, []byte("the release"), 0o600)
	sum := sha256.Sum256([]byte("the release"))
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, signedMessage(sum[:], "1.2.3", "mac")))

	updateKey = ""
	if verifyRelease(file, sig, "1.2.3", "darwin") == nil {
		t.Fatal("a build without a key verified a release")
	}
	updateKey = base64.StdEncoding.EncodeToString(pub)
	if err := verifyRelease(file, sig, "1.2.3", "darwin"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "not base64!", "c2ln"} {
		if err := verifyRelease(file, bad, "1.2.3", "darwin"); !errors.Is(err, errUnverified) {
			t.Fatalf("signature %q: %v", bad, err)
		}
	}
	// The archive is genuine, but announced as another version or for
	// another platform: a replay of an old release as a new one.
	if err := verifyRelease(file, sig, "99.0.0", "darwin"); !errors.Is(err, errUnverified) {
		t.Fatalf("another version: %v", err)
	}
	if err := verifyRelease(file, sig, "1.2.3", "windows"); !errors.Is(err, errUnverified) {
		t.Fatalf("another platform: %v", err)
	}
	// The old "sig", over the archive alone, is not enough any more.
	v1 := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, sum[:]))
	if verifyRelease(file, v1, "1.2.3", "darwin") == nil {
		t.Fatal("accepted a signature bound to no version")
	}
	os.WriteFile(file, []byte("another file"), 0o600)
	if err := verifyRelease(file, sig, "1.2.3", "darwin"); !errors.Is(err, errUnverified) {
		t.Fatalf("accepted a file the signature is not of: %v", err)
	}
}

// core/cmd/sign signed these (its main_test.go): the app checks the very
// bytes that command signs.
func TestVerifyReleaseSignedBySign(t *testing.T) {
	old := updateKey
	t.Cleanup(func() { updateKey = old })
	priv := ed25519.NewKeyFromSeed([]byte(strings.Repeat("\x07", ed25519.SeedSize)))
	updateKey = base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey))
	file := filepath.Join(t.TempDir(), "Swarm-1.2.3-mac.zip")
	os.WriteFile(file, []byte("the release"), 0o600)
	const sig2 = "NQsp5Zt+a67zQRM6HThVyDYn5KagWajfbZ2puHnn4+kRA5CR/Bxt2qFuNr+Wl6uM5MqDhc4xaMtMJTpJtqijCw=="
	if err := verifyRelease(file, sig2, "1.2.3", "darwin"); err != nil {
		t.Fatal(err)
	}
}

// A release that could not be swapped in is remembered, so it is offered as a
// download next time; a newer one gets its own try.
func TestFailedApplyIsRemembered(t *testing.T) {
	data := t.TempDir()
	missing := filepath.Join(t.TempDir(), "nothing-staged")
	if err := applyUpdate(&staged{version: "1.2.3", root: missing}, filepath.Join(t.TempDir(), "swarm"), data, "linux"); err == nil {
		t.Fatal("applied a release that is not there")
	}
	if !applyFailed(data, "1.2.3") || applyFailed(data, "1.2.4") {
		t.Fatalf("failed 1.2.3: %v, 1.2.4: %v", applyFailed(data, "1.2.3"), applyFailed(data, "1.2.4"))
	}
}
