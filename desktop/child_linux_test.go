package main

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestHelperDyingParent is not a test: TestKilledAppEndsMpv runs it as a
// process that starts a child the way the app starts mpv, then is killed.
func TestHelperDyingParent(t *testing.T) {
	if os.Getenv("CANALPEER_HELPER") != "2" {
		t.Skip("helper process only")
	}
	cmd := exec.Command("sleep", "60")
	if _, err := startChild(cmd); err != nil {
		t.Fatal(err)
	}
	os.Stdout.WriteString(strconv.Itoa(cmd.Process.Pid) + "\n")
	time.Sleep(time.Minute)
}

// SIGKILL runs nothing of the app's (killOnExit): the kernel ends mpv.
func TestKilledAppEndsMpv(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperDyingParent$")
	cmd.Env = append(os.Environ(), "CANALPEER_HELPER=2")
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	child, _ := strconv.Atoi(strings.TrimSpace(line))
	cmd.Process.Kill()
	cmd.Wait()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if errors.Is(syscall.Kill(child, 0), syscall.ESRCH) {
			return
		}
		var ws syscall.WaitStatus // a zombie reparented to us, if we are the subreaper
		syscall.Wait4(child, &ws, syscall.WNOHANG, nil)
	}
	syscall.Kill(child, syscall.SIGKILL)
	t.Fatal("the child outlived its killed parent")
}
