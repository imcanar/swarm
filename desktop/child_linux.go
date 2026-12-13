package main

import (
	"os/exec"
	"runtime"
	"sync"
	"syscall"
)

// startChild starts mpv with a parent-death signal: when the app dies any
// death (a crash, SIGKILL), where killOnExit never runs, the kernel sends mpv
// SIGTERM. The signal follows the thread that started mpv, not the process,
// so that thread is kept for mpv's life; release lets it go once mpv has
// ended.
func startChild(cmd *exec.Cmd) (release func(), err error) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Pdeathsig = syscall.SIGTERM
	started, done := make(chan error), make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		started <- cmd.Start()
		<-done
	}()
	var once sync.Once
	release = func() { once.Do(func() { close(done) }) }
	if err := <-started; err != nil {
		release()
		return nil, err
	}
	return release, nil
}
