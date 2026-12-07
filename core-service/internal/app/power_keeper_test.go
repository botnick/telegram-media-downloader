package app

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/power"
)

func waitPower(t *testing.T, a *App, active bool) map[string]any {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		a.wakePowerKeeper()
		s := historyHTTP(t, a, "GET", "/api/power/status", "")
		if s["active"] == active {
			return s
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("keep awake never became %v: %v", active, historyHTTP(t, a, "GET", "/api/power/status", ""))
	return nil
}

// #135: the server holds sleep itself, by the chosen mode.
func TestKeepAwakeModes(t *testing.T) {
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	var holds, releases atomic.Int64
	a.power.mu.Lock()
	a.power.acquire = func(reason string) (*power.Hold, error) {
		holds.Add(1)
		return power.NewHold("test", func() { releases.Add(1) }), nil
	}
	a.power.mu.Unlock()
	if s := waitPower(t, a, false); s["mode"] != "off" {
		t.Fatal(s)
	}
	historyHTTP(t, a, "POST", "/api/config", `{"download":{"preventSleep":"always"}}`)
	if s := waitPower(t, a, true); s["mode"] != "always" || s["method"] != "test" || s["reason"] != "the server is running" || s["reasonCode"] != "running" {
		t.Fatal(s)
	}
	// Startup jobs (a delayed faces resume) finish first.
	for deadline := time.Now().Add(10 * time.Second); a.maintenanceActive.Load() != 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("startup jobs never finished")
		}
	}
	historyHTTP(t, a, "POST", "/api/config", `{"download":{"preventSleep":"jobs"}}`)
	a.power.mu.Lock()
	a.power.lastBusy = time.Time{}
	a.power.mu.Unlock()
	waitPower(t, a, false)
	if _, err = a.db.Writer.Exec(`INSERT INTO tgdl_history_jobs(id,group_id,state,payload) VALUES('h1','-1001','running','{}')`); err != nil {
		t.Fatal(err)
	}
	if s := waitPower(t, a, true); s["reason"] != "backfilling chat history" {
		t.Fatal(s)
	}
	if _, err = a.db.Writer.Exec(`DELETE FROM tgdl_history_jobs`); err != nil {
		t.Fatal(err)
	}
	// Held a little longer after the work ends, then released.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		a.wakePowerKeeper()
		s := historyHTTP(t, a, "GET", "/api/power/status", "")
		if s["active"] == true && s["reason"] == "jobs finished moments ago" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(s)
		}
	}
	a.power.mu.Lock()
	a.power.lastBusy = time.Now().Add(-powerAfterJobs - time.Second)
	a.power.mu.Unlock()
	waitPower(t, a, false)
	if holds.Load() != 2 || releases.Load() != 2 {
		t.Fatalf("holds=%d releases=%d", holds.Load(), releases.Load())
	}
	token, _ := a.sessions.Create(context.Background(), "admin")
	if rec := requestPurge(a, token, "POST", "/api/config", `{"download":{"preventSleep":"sometimes"}}`); rec.Code != 400 {
		t.Fatalf("bad mode accepted: %d", rec.Code)
	}
}

func TestKeepAwakeReportsUnsupportedSystems(t *testing.T) {
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	a.power.mu.Lock()
	a.power.acquire = func(string) (*power.Hold, error) { return nil, power.ErrUnsupported }
	a.power.mu.Unlock()
	historyHTTP(t, a, "POST", "/api/config", `{"download":{"preventSleep":"always"}}`)
	deadline := time.Now().Add(5 * time.Second)
	for {
		a.wakePowerKeeper()
		s := historyHTTP(t, a, "GET", "/api/power/status", "")
		if msg, _ := s["error"].(string); msg != "" {
			if s["active"] != false || msg == power.ErrUnsupported.Error() {
				t.Fatal(s)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(s)
		}
		time.Sleep(5 * time.Millisecond)
	}
	a.Close()
}
