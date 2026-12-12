package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The log is appended to on every run: a large one is set aside, once.
func TestOpenLogSetsALargeLogAside(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "swarm.log")
	os.WriteFile(path, []byte(strings.Repeat("x", maxLog+1)), 0o644)
	f := openLog(dir)
	if f == nil {
		t.Fatal("no log")
	}
	f.WriteString("new\n")
	f.Close()
	if b, _ := os.ReadFile(path); string(b) != "new\n" {
		t.Fatalf("log holds %d bytes", len(b))
	}
	if info, err := os.Stat(path + ".1"); err != nil || info.Size() != maxLog+1 {
		t.Fatal("the old log was not kept")
	}
	f = openLog(dir) // small: appended to
	f.WriteString("more\n")
	f.Close()
	if b, _ := os.ReadFile(path); string(b) != "new\nmore\n" {
		t.Fatalf("log = %q", b)
	}
}
