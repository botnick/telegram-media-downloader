// Package power keeps the computer from going to sleep while the server has
// work to do (#135). The display may still turn off; only system sleep is
// held back, and the hold ends with Release or when the process exits.
package power

import (
	"errors"
	"sync"
)

// ErrUnsupported is returned where this system offers no way to hold sleep.
var ErrUnsupported = errors.New("this system has no supported way to keep the computer awake")

// Hold is an active request to keep the computer awake.
type Hold struct {
	// Method names the mechanism, for the dashboard.
	Method  string
	release func()
}

// Release ends the hold. It is safe to call more than once.
func (h *Hold) Release() {
	if h != nil && h.release != nil {
		h.release()
	}
}

// Acquire asks the operating system to keep the computer awake. reason is
// shown by tools that list sleep blockers where the system supports it.
func Acquire(reason string) (*Hold, error) { return acquire(reason) }

// NewHold makes a hold that runs release once, for callers' tests.
func NewHold(method string, release func()) *Hold {
	var once sync.Once
	return &Hold{Method: method, release: func() { once.Do(release) }}
}
