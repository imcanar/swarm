package main

import "testing"

const releaseJSON = `{"version":"1.2.3",
 "windows":"https://dl.canalpeer.com/CanalPeer-1.2.3-windows-x64.zip",
 "mac":"https://dl.canalpeer.com/CanalPeer-1.2.3-mac.zip",
 "linuxX64":"https://dl.canalpeer.com/CanalPeer-1.2.3-linux-x64.tar.gz",
 "linuxArm64":"https://dl.canalpeer.com/CanalPeer-1.2.3-linux-arm64.tar.gz"}`

func TestParseDesktopReleasePicksTheOS(t *testing.T) {
	for goos, want := range map[string]string{
		"windows":                        "https://dl.canalpeer.com/CanalPeer-1.2.3-windows-x64.zip",
		"darwin":                         "https://dl.canalpeer.com/CanalPeer-1.2.3-mac.zip",
		updatePlatform("linux", "amd64"): "https://dl.canalpeer.com/CanalPeer-1.2.3-linux-x64.tar.gz",
		updatePlatform("linux", "arm64"): "https://dl.canalpeer.com/CanalPeer-1.2.3-linux-arm64.tar.gz",
	} {
		v, u, ok := parseDesktopRelease([]byte(releaseJSON), goos)
		if !ok || v != "1.2.3" || u != want {
			t.Errorf("%s: %q %q %v", goos, v, u, ok)
		}
	}
	// A desktop.json from before Linux builds offers Linux nothing; nor does an unknown architecture.
	before := `{"version":"1.2.3","windows":"https://x/a.zip","mac":"https://x/b.zip"}`
	if _, _, ok := parseDesktopRelease([]byte(before), "linux-x64"); ok {
		t.Error("linux offered a build that does not exist")
	}
	if _, _, ok := parseDesktopRelease([]byte(releaseJSON), updatePlatform("linux", "riscv64")); ok {
		t.Error("riscv64 offered another architecture's build")
	}
}

func TestParseRejectsNonHTTPSAndHTML(t *testing.T) {
	for _, body := range []string{
		"<!doctype html><title>CanalPeer</title>",
		`{"version":"1.2.3","windows":"http://x/a.zip","mac":"http://x/b.zip"}`,
		`{"version":"1.2.3","mac":"http://127.0.0.1:80@evil.example/b.zip"}`, // userinfo, not this machine
		`{"version":"1.2","windows":"https://x/a.zip","mac":"https://x/b.zip"}`,
	} {
		if _, _, ok := parseDesktopRelease([]byte(body), "darwin"); ok {
			t.Errorf("accepted %q", body)
		}
	}
}

func TestNewerVersion(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"1.2.4", "1.2.3", true},
		{"1.2.3", "1.2.3", false},
		{"1.2.3", "1.2.4", false},
		{"1.10.0", "1.9.9", true}, // part by part, not as one number
		{"1.100.0", "2.0.0", false},
		{"2.0.0", "1.99.99", true},
		{"1.2.3", "", true},      // nothing yet: anything well-formed is newer
		{"1.2.3", "0.0.0", true}, // a development build
		{"bad", "1.0.0", false},
		{"1.2", "1.0.0", false},
		{"v1.2.3", "1.0.0", false},
		{"1.2.3-beta", "1.0.0", false},
		{"99999999999999999999.0.0", "1.0.0", false}, // does not fit: malformed
	} {
		if got := newerVersion(c.a, c.b); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

// By hand, Windows gets the exe; the zip is for self-updates. Nothing checks
// what the viewer runs from there: only that version's own downloads in
// Swarm's releases are offered, else the releases page.
func TestManualDownload(t *testing.T) {
	const dl = "https://github.com/imcanar/swarm/releases/download/v1.2.3/"
	const page = "https://github.com/imcanar/swarm/releases/latest"
	body := []byte(`{"version":"1.2.3","windows":"` + dl + `Swarm-1.2.3-windows-x64.zip","windowsExe":"` + dl + `Swarm-1.2.3-windows-x64.exe"}`)
	if got := manualDownload([][]byte{nil, body}, "windows", "1.2.3", dl+"Swarm-1.2.3-windows-x64.zip"); got != dl+"Swarm-1.2.3-windows-x64.exe" {
		t.Errorf("windows: %q", got)
	}
	if got := manualDownload([][]byte{body}, "windows", "1.2.4", "z"); got != page {
		t.Errorf("another version's exe: %q", got)
	}
	if got := manualDownload([][]byte{body}, "darwin", "1.2.3", dl+"Swarm-1.2.3-mac.zip"); got != dl+"Swarm-1.2.3-mac.zip" {
		t.Errorf("mac: %q", got)
	}
	for _, bad := range []string{
		"http://evil/a.exe",
		"https://evil.example/Swarm-1.2.3-windows-x64.exe",
		"http://github.com/imcanar/swarm/releases/download/v1.2.3/a.exe",
		"https://github.com/someone/swarm/releases/download/v1.2.3/a.exe",
		"https://github.com/imcanar/swarm/releases/download/v1.0.0/a.exe", // an older genuine one, as 1.2.3
		dl + "../../../../../evil/x/releases/download/v1.2.3/a.exe",
		dl + "%2e%2e/%2e%2e/a.exe",
		dl + "a.exe?x=1",
		"https://github.com/imcanar/swarm/releases/download/v1.2.3@evil.example/a.exe",
	} {
		b := []byte(`{"version":"1.2.3","windowsExe":"` + bad + `"}`)
		if got := manualDownload([][]byte{b}, "windows", "1.2.3", bad); got != page {
			t.Errorf("offered %q", got)
		}
	}
}

func TestPickReleaseTakesTheNewestAndKeepsEveryURL(t *testing.T) {
	web := []byte(`{"version":"1.2.3","mac":"https://canalpeer.com/dl/CanalPeer-1.2.3-mac.zip"}`)
	gh := []byte(`{"version":"1.2.3","mac":"https://github.com/pineda89/canalpeer/releases/download/v1.2.3/CanalPeer-1.2.3-mac.zip"}`)
	older := []byte(`{"version":"1.2.2","mac":"https://x/old.zip"}`)
	v, urls, ok := pickRelease([][]byte{nil, older, web, gh}, "darwin")
	if !ok || v != "1.2.3" || len(urls) != 2 || urls[0] != "https://canalpeer.com/dl/CanalPeer-1.2.3-mac.zip" {
		t.Fatalf("%q %q %v", v, urls, ok)
	}
	// The web blocked: the repo alone is enough.
	if v, urls, ok := pickRelease([][]byte{nil, gh}, "darwin"); !ok || v != "1.2.3" || len(urls) != 1 {
		t.Fatalf("repo only: %q %q %v", v, urls, ok)
	}
	if _, _, ok := pickRelease([][]byte{nil, nil}, "darwin"); ok {
		t.Fatal("nothing reachable gave a release")
	}
}

func TestReleaseSigComesFromAnySourceOfThatVersion(t *testing.T) {
	web := []byte(`{"version":"1.2.3","mac":"https://x/b.zip"}`) // not signed yet
	gh := []byte(`{"version":"1.2.3","mac":"https://y/b.zip","sig":{"mac":"b2xk"},"sig2":{"mac":"c2ln","linuxX64":"bGludXg="}}`)
	older := []byte(`{"version":"1.2.2","mac":"https://x/old.zip","sig2":{"mac":"b2xk"}}`)
	if got := releaseSig([][]byte{nil, older, web, gh}, "darwin", "1.2.3"); got != "c2ln" {
		t.Fatalf("got %q", got)
	}
	if got := releaseSig([][]byte{gh}, "linux-x64", "1.2.3"); got != "bGludXg=" {
		t.Fatalf("linux: %q", got)
	}
	if got := releaseSig([][]byte{web, older}, "darwin", "1.2.3"); got != "" {
		t.Fatalf("another version's signature: %q", got)
	}
	// Only the old "sig", bound to no version: as good as none.
	v1 := []byte(`{"version":"1.2.3","mac":"https://y/b.zip","sig":{"mac":"b2xk"}}`)
	if got := releaseSig([][]byte{v1}, "darwin", "1.2.3"); got != "" {
		t.Fatalf("took the old sig: %q", got)
	}
}
