package main

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"testing"

	"github.com/Microsoft/go-winio"
)

// testIPCPath is a fresh named pipe: on Windows the app's IPC is a pipe, not a file.
func testIPCPath(t *testing.T) string {
	b := make([]byte, 8)
	rand.Read(b)
	return `\\.\pipe\canalpeer-test-` + hex.EncodeToString(b)
}

func listenTestIPC(path string) (net.Listener, error) { return winio.ListenPipe(path, nil) }
