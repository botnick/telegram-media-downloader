package engine

import (
	"context"
	"sync"
	"time"
)

type loginChecker interface {
	SignedIn(context.Context) (bool, error)
}

// CheckLogins asks Telegram about every account of the current run. Accounts
// that could not be asked (offline, flood wait) are left out of the answer.
func (c *Controller) CheckLogins(ctx context.Context) map[string]bool {
	c.mu.Lock()
	run, state := c.run, c.state
	c.mu.Unlock()
	out := map[string]bool{}
	if run == nil || state != "running" {
		return out
	}
	// All at once: offline, every account would use up its whole timeout.
	var wg sync.WaitGroup
	var mu sync.Mutex
	attempt, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for _, id := range run.ids {
		checker, ok := run.accounts[id].(loginChecker)
		if !ok {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if signedIn, err := checker.SignedIn(attempt); err == nil {
				mu.Lock()
				out[id] = signedIn
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return out
}
