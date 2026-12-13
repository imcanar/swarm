//go:build !windows

package main

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The data folder and what the app writes there are the user's alone: an
// earlier version's 0755 folder is closed too.
func TestDataIsPrivate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	base, _ := os.UserConfigDir()
	os.MkdirAll(filepath.Join(base, "Swarm"), 0o755)
	dir := dataDir()
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("%s: %v %v", dir, info.Mode(), err)
	}
	f := openLog(dir)
	f.Close()
	newPlayer(newFakeCtl(), nil, filepath.Join(dir, "cuts.jsonl")).logCut(&Cut{})
	for _, name := range []string{"swarm.log", "cuts.jsonl"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v", name, info.Mode(), err)
		}
	}
}

// TestHelperParent is not a test: TestSignalStopsChild runs it as a separate
// process that owns a child, the way the app owns mpv.
func TestHelperParent(t *testing.T) {
	if os.Getenv("CANALPEER_HELPER") != "1" {
		t.Skip("helper process only")
	}
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	killOnExit(func() { cmd.Process.Kill() })
	os.Stdout.WriteString(strconv.Itoa(cmd.Process.Pid) + "\n")
	time.Sleep(time.Minute)
}

func TestSignalStopsChild(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperParent$")
	cmd.Env = append(os.Environ(), "CANALPEER_HELPER=1")
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	child, _ := strconv.Atoi(strings.TrimSpace(line))
	cmd.Process.Signal(syscall.SIGTERM)
	cmd.Wait()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if errors.Is(syscall.Kill(child, 0), syscall.ESRCH) {
			return
		}
	}
	syscall.Kill(child, syscall.SIGKILL)
	t.Fatal("the child outlived its parent")
}
