//go:build !windows

package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// runDir is a folder only this user can enter, for the instance socket and
// mpv's: XDG_RUNTIME_DIR, or $TMPDIR where it is the user's own (macOS),
// else one of the app's in the user's cache folder. Never a shared /tmp,
// where another user could make the socket first and take the links, or
// mpv's control.
func runDir() (string, error) {
	for _, dir := range []string{os.Getenv("XDG_RUNTIME_DIR"), os.Getenv("TMPDIR")} {
		if dir != "" && ownedPrivate(dir) {
			return filepath.Clean(dir), nil
		}
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, "Swarm")
	os.MkdirAll(dir, 0o700)
	os.Chmod(dir, 0o700) // made wider by an older version, or by hand
	if !ownedPrivate(dir) {
		return "", fmt.Errorf("%s is not this user's alone", dir)
	}
	return dir, nil
}

// ownedPrivate: dir is a folder (not a link to one) of this user's, closed
// to everyone else.
func ownedPrivate(dir string) bool {
	fi, err := os.Lstat(filepath.Clean(dir))
	if err != nil || !fi.IsDir() {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid() && fi.Mode().Perm()&0o077 == 0
}

// instancePath is the user's own: one user's links never reach another
// user's window. "" (no private folder) leaves the app without one window
// for every link, which it survives. The names are the ones earlier versions
// used there, so a window of one finds the other's while it updates.
func instancePath() string {
	dir, err := runDir()
	if err != nil {
		return ""
	}
	if dir == filepath.Clean(os.Getenv("XDG_RUNTIME_DIR")) {
		return filepath.Join(dir, "swarm.sock")
	}
	return filepath.Join(dir, fmt.Sprintf("swarm-%d.sock", os.Getuid()))
}

// mpvIPCPath is where mpv listens for this process (ipcPath): in the
// user's private folder, else in the app's data folder, also private.
func mpvIPCPath() string {
	dir, err := runDir()
	if err != nil {
		dir = dataDir()
	}
	return filepath.Join(dir, fmt.Sprintf("swarm-mpv-%d.sock", os.Getpid()))
}

func listenInstance(path string) (net.Listener, error) {
	if path == "" {
		return nil, errors.New("no private folder for the instance socket")
	}
	return net.Listen("unix", path)
}

func dialInstance(path string) (net.Conn, error) { return net.DialTimeout("unix", path, time.Second) }

func removeStaleInstance(path string) {
	if path != "" {
		os.Remove(path)
	}
}
