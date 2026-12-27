package llm

import (
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
)

// run starts a program that ends when this one does: Windows closes the job
// of a program that is gone, and with it everything in it.
// over is called when the program has ended.
func run(cmd *exec.Cmd) (over func(), err error) {
	over = func() {}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	// Without a job it runs as well, it is only not ended after a crash.
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return over, nil
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		_ = windows.CloseHandle(job)
		return over, nil
	}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid)) // #nosec G115 -- a process ID
	if err != nil {
		_ = windows.CloseHandle(job)
		return over, nil
	}
	defer windows.CloseHandle(process)
	if err := windows.AssignProcessToJobObject(job, process); err != nil {
		_ = windows.CloseHandle(job)
		return over, nil
	}
	return func() { _ = windows.CloseHandle(job) }, nil
}
