//go:build !windows && !linux

package main

import "os/exec"

// startChild starts mpv. macOS has no parent-death signal: killOnExit and the
// Dock's Quit (goTerminate) are what end it.
func startChild(cmd *exec.Cmd) (release func(), err error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() {}, nil
}
