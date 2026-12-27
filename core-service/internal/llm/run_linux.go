package llm

import (
	"os/exec"
	"runtime"
	"syscall"
)

// run starts a program that gives way to everything else on the machine and
// ends when this one does. The latter hangs on the thread that started it, so
// that thread stays with the goroutine, which waits for the program.
func run(cmd *exec.Cmd) (over func(), err error) {
	runtime.LockOSThread()
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	_ = syscall.Setpriority(syscall.PRIO_PROCESS, cmd.Process.Pid, 10)
	return func() {}, nil
}
