package main

import (
	"log"
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
)

// startChild starts mpv inside a job that kills it when the job's last
// handle closes: ours, closed by Windows when the app dies any death (a
// crash, the Task Manager), where killOnExit never runs. release closes it
// once mpv has ended.
func startChild(cmd *exec.Cmd) (release func(), err error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		log.Print("mpv: no job: ", err)
		return func() {}, nil
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE},
	}
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	if err == nil {
		var p windows.Handle
		if p, err = windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid)); err == nil {
			err = windows.AssignProcessToJobObject(job, p)
			windows.CloseHandle(p)
		}
	}
	if err != nil { // mpv runs anyway, as before
		log.Print("mpv: not in a job: ", err)
	}
	return func() { windows.CloseHandle(job) }, nil
}
