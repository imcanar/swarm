//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The sockets go where only this user reaches: never a folder others can
// enter, nor a link to one; failing all, the user's cache folder, made private.
func TestRunDirIsThisUsersAlone(t *testing.T) {
	private, shared := t.TempDir(), t.TempDir()
	os.Chmod(private, 0o700)
	os.Chmod(shared, 0o1777) // a /tmp
	link := filepath.Join(t.TempDir(), "link")
	os.Symlink(private, link)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))

	t.Setenv("XDG_RUNTIME_DIR", private)
	t.Setenv("TMPDIR", shared)
	if dir, err := runDir(); err != nil || dir != private {
		t.Fatalf("runtime dir: %q %v", dir, err)
	}
	if got := instancePath(); got != filepath.Join(private, "swarm.sock") {
		t.Fatalf("instance %q", got)
	}
	for _, bad := range []string{shared, link, filepath.Join(home, "missing")} {
		t.Setenv("XDG_RUNTIME_DIR", bad)
		dir, err := runDir()
		if err != nil || dir == bad || !strings.HasPrefix(dir, home) || !ownedPrivate(dir) {
			t.Fatalf("XDG_RUNTIME_DIR %s gave %q %v", bad, dir, err)
		}
	}
	// The cache folder, even if it was left open.
	cache, _ := os.UserCacheDir()
	os.Chmod(filepath.Join(cache, "Swarm"), 0o755)
	if dir, err := runDir(); err != nil || !ownedPrivate(dir) {
		t.Fatalf("%q %v", dir, err)
	}
	if p := mpvIPCPath(); !strings.HasPrefix(p, filepath.Join(cache, "Swarm")+string(filepath.Separator)) {
		t.Fatalf("mpv socket %q", p)
	}
	t.Setenv("TMPDIR", private) // macOS's own
	if dir, _ := runDir(); dir != private {
		t.Fatalf("a private TMPDIR: %q", dir)
	}
	if got := instancePath(); got != filepath.Join(private, "swarm-"+strconv.Itoa(os.Getuid())+".sock") {
		t.Fatalf("instance %q", got)
	}
}
