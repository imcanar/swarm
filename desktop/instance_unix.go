//go:build !windows

package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"
)

// instancePath is per user: XDG_RUNTIME_DIR and macOS's $TMPDIR are the
// user's own; a shared /tmp (Linux without a runtime dir) gets the user id in
// the name, so one user's links never reach another user's window.
func instancePath() string {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return filepath.Join(dir, "swarm.sock")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("swarm-%d.sock", os.Getuid()))
}

func listenInstance(path string) (net.Listener, error) { return net.Listen("unix", path) }

func dialInstance(path string) (net.Conn, error) { return net.DialTimeout("unix", path, time.Second) }

func removeStaleInstance(path string) { os.Remove(path) }
