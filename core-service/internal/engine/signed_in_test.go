package engine

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

type loginStub struct {
	Account
	wait time.Duration
	in   bool
}

func (s loginStub) SignedIn(ctx context.Context) (bool, error) {
	select {
	case <-time.After(s.wait):
		return s.in, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func TestCheckLoginsAsksEveryoneAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := &running{ids: []string{"in", "out", "a", "b", "c"}, accounts: map[string]Account{
			"in": loginStub{in: true}, "out": loginStub{}, "a": loginStub{wait: time.Hour}, "b": loginStub{wait: time.Hour}, "c": loginStub{wait: time.Hour},
		}}
		c := &Controller{run: run, state: "running"}
		start := time.Now()
		got := c.CheckLogins(context.Background())
		if len(got) != 2 || !got["in"] || got["out"] {
			t.Fatalf("answers = %v", got)
		}
		if took := time.Since(start); took > 20*time.Second {
			t.Fatalf("took %v", took)
		}
	})
}
