package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestMinFreeGBConfigIsValidatedAndAppliedWithoutRestart(t *testing.T) {
	var free atomic.Uint64
	free.Store(1 << 40)
	old := diskFreeBytes
	diskFreeBytes = func(string) (uint64, error) { return free.Load(), nil }
	t.Cleanup(func() { diskFreeBytes = old })

	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	token, err := a.sessions.Create(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	do := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		r.AddCookie(&http.Cookie{Name: a.sessions.CookieName(), Value: token})
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		return w
	}
	// Default: 1 GiB when the key is missing.
	if got := a.monitor.DiskStatus().MinFreeBytes; got != 1<<30 {
		t.Fatalf("default threshold = %d", got)
	}
	for _, tc := range []struct {
		value string
		want  int
	}{
		{"-1", 400}, {`"5"`, 400}, {"true", 400}, {"null", 400}, {"1048577", 400},
		{"0", 200}, {"0.5", 200}, {"20", 200},
	} {
		w := do("POST", "/api/config", fmt.Sprintf(`{"download":{"minFreeGB":%s}}`, tc.value))
		if w.Code != tc.want {
			t.Fatalf("minFreeGB=%s: code=%d want=%d body=%s", tc.value, w.Code, tc.want, w.Body.String())
		}
	}
	// The last save (20 GiB) is live already.
	st := a.monitor.DiskStatus()
	if st.MinFreeBytes != 20<<30 || !st.Enabled {
		t.Fatalf("threshold not applied: %+v", st)
	}

	// Below the threshold: "Check again" reports the pause, "Resume anyway"
	// lifts it.
	free.Store(1 << 30)
	w := do("POST", "/api/queue/disk/recheck", "")
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 {
		t.Fatalf("recheck: %d %s", w.Code, w.Body.String())
	}
	if got["paused"] != true || got["reason"] != "low_disk" {
		t.Fatalf("recheck = %v", got)
	}
	w = do("POST", "/api/queue/disk/recheck", `{"force":true}`)
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got["paused"] != false || got["override"] != true {
		t.Fatalf("force recheck = %d %v", w.Code, got)
	}
	if w = do("GET", "/api/queue/disk", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"minFreeBytes"`) {
		t.Fatalf("disk status: %d %s", w.Code, w.Body.String())
	}
}

func TestQueueFinishedEndpointValidatesParameters(t *testing.T) {
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	token, err := a.sessions.Create(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]int{
		"/api/queue/finished":                           200,
		"/api/queue/finished?status=cancelled&limit=10": 200,
		"/api/queue/finished?status=nope":               400,
		"/api/queue/finished?offset=-1":                 400,
		"/api/queue/finished?limit=0":                   400,
		"/api/queue/finished?limit=501":                 400,
	} {
		r := httptest.NewRequest("GET", path, nil)
		r.AddCookie(&http.Cookie{Name: a.sessions.CookieName(), Value: token})
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d want %d (%s)", path, w.Code, want, w.Body.String())
		}
		if want == 200 && !strings.Contains(w.Body.String(), `"total":0`) {
			t.Fatalf("%s: %s", path, w.Body.String())
		}
	}
}
