//go:build !linux && !windows

package llm

import "os/exec"

func run(cmd *exec.Cmd) (over func(), err error) { return func() {}, cmd.Start() }
