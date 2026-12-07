//go:build windows

package power

import (
	"fmt"
	"runtime"
	"sync"

	"golang.org/x/sys/windows"
)

// SetThreadExecutionState holds per thread, so one locked OS thread keeps the
// request for as long as the hold lasts. ES_DISPLAY_REQUIRED is not set: the
// screen may still turn off.
const (
	esContinuous     = 0x80000000
	esSystemRequired = 0x00000001
)

var setThreadExecutionState = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")

func acquire(string) (*Hold, error) {
	if err := setThreadExecutionState.Find(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	started := make(chan error, 1)
	stop := make(chan struct{})
	go func() {
		// The thread is never unlocked, so it ends with this goroutine and
		// takes nothing of the request to other goroutines.
		runtime.LockOSThread()
		if r, _, err := setThreadExecutionState.Call(esContinuous | esSystemRequired); r == 0 {
			started <- fmt.Errorf("SetThreadExecutionState: %w", err)
			return
		}
		started <- nil
		<-stop
		setThreadExecutionState.Call(esContinuous)
	}()
	if err := <-started; err != nil {
		return nil, err
	}
	var once sync.Once
	return &Hold{Method: "Windows (SetThreadExecutionState)", release: func() { once.Do(func() { close(stop) }) }}, nil
}
