//go:build darwin || linux

package power

import (
	"bytes"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// startHelper runs a command that holds sleep while it runs. A helper that
// exits at once (no permission, no logind) is reported with its output.
func startHelper(method string, cmd *exec.Cmd) (*Hold, error) {
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		msg := strings.TrimSpace(out.String())
		if msg == "" && err != nil {
			msg = err.Error()
		}
		if msg == "" {
			msg = "the helper exited at once"
		}
		return nil, errors.New(msg)
	case <-time.After(startupGrace):
	}
	var once sync.Once
	return &Hold{Method: method, release: func() {
		once.Do(func() {
			if cmd.Process != nil {
				killGroup(cmd)
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
			}
		})
	}}, nil
}

var startupGrace = 300 * time.Millisecond
