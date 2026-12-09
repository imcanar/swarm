//go:build !windows

package mobile

import "golang.org/x/sys/unix"

// errFullDisk is what a write to a full disk fails with here.
var errFullDisk error = unix.ENOSPC
