//go:build !windows

package main

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

// testIPCPath is a fresh Unix socket path, short: socket names are limited.
func testIPCPath(t *testing.T) string {
	dir, _ := os.MkdirTemp("", "cpi")
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "s")
}

func listenTestIPC(path string) (net.Listener, error) { return net.Listen("unix", path) }
