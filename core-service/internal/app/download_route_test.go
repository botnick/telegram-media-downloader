package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
)

// #149: download.route is validated and applied on save, without a restart.
func TestDownloadRouteConfigIsValidatedAndApplied(t *testing.T) {
	if os.Getenv("TGDL_FILE_DC") != "" {
		t.Skip("TGDL_FILE_DC overrides download.route")
	}
	t.Cleanup(func() { telegram.SetDownloadRoute("") })
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	token, err := a.sessions.Create(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	do := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/config", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: a.sessions.CookieName(), Value: token})
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		return w
	}
	if got := telegram.DownloadRoute(); got != telegram.RouteAuto {
		t.Fatalf("default route = %q", got)
	}
	for _, tc := range []struct {
		value string
		want  int
	}{
		{`"bogus"`, 400}, {`"Auto"`, 400}, {`null`, 400}, {`1`, 400},
		{`"media"`, 200}, {`"regular"`, 200},
	} {
		w := do(fmt.Sprintf(`{"download":{"route":%s}}`, tc.value))
		if w.Code != tc.want {
			t.Fatalf("route=%s: code=%d want=%d body=%s", tc.value, w.Code, tc.want, w.Body.String())
		}
	}
	if got := telegram.DownloadRoute(); got != telegram.RouteRegular {
		t.Fatalf("route not applied: %q", got)
	}
	cfg, err := a.config.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if dl, _ := cfg["download"].(map[string]any); dl["route"] != "regular" {
		t.Fatalf("route not saved: %v", dl["route"])
	}
}
