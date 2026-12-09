package mobile

import "golang.org/x/sys/windows"

// errFullDisk is what a write to a full disk fails with here.
var errFullDisk error = windows.ERROR_DISK_FULL
