package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/crypto/scrypt"

	"github.com/botnick/telegram-media-downloader/core-service/internal/auth"
)

func postLogin(a *App, password, forwardedFor string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]string{"password": password})
	r := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(body))
	r.RemoteAddr = "127.0.0.1:12"
	if forwardedFor != "" {
		r.Header.Set("X-Forwarded-For", forwardedFor)
	}
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	return w
}

func TestLoginUpgradesAnOldCostHashOnSuccess(t *testing.T) {
	a, err := New(context.Background(), Config{DataDir: t.TempDir(), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	salt := []byte("0123456789abcdef")
	key, err := scrypt.Key([]byte("correct horse"), salt, 1<<14, 8, 1, 64)
	if err != nil {
		t.Fatal(err)
	}
	legacy := auth.PasswordHash{Algo: "scrypt", Salt: salt, Hash: key, N: 1 << 14, R: 8, P: 1, KeyLen: 64}
	cfg, err := a.config.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ensureMap(cfg, "web")["passwordHash"] = legacy.JSON()
	if err = a.config.Save(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	needsUpgrade := func() bool {
		current, err := a.config.Load(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return auth.AdminHashNeedsUpgrade(current)
	}
	if !needsUpgrade() {
		t.Fatal("fixture should start with an old-cost hash")
	}
	if w := postLogin(a, "wrong password", "198.51.100.1"); w.Code == http.StatusOK || !needsUpgrade() {
		t.Fatalf("a wrong password must not upgrade or log in: %d", w.Code)
	}
	if w := postLogin(a, "correct horse", "198.51.100.2"); w.Code != http.StatusOK {
		t.Fatalf("login = %d %s", w.Code, w.Body.String())
	}
	if needsUpgrade() {
		t.Fatal("the hash was not upgraded after a successful login")
	}
	if w := postLogin(a, "correct horse", "198.51.100.3"); w.Code != http.StatusOK {
		t.Fatalf("login after the upgrade = %d %s", w.Code, w.Body.String())
	}
}

func TestLoginGlobalLimitStopsRotatingForwardedForAddresses(t *testing.T) {
	a, err := New(context.Background(), Config{DataDir: t.TempDir(), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	// Before setup a login answers 503, which is not a wrong password and
	// must not use the global budget.
	for i := 0; i < 3; i++ {
		if w := postLogin(a, "guess", fmt.Sprintf("192.0.2.%d", i+1)); w.Code != http.StatusServiceUnavailable {
			t.Fatalf("unconfigured login = %d", w.Code)
		}
	}
	if err = a.config.SetAdminPassword(context.Background(), "the-right-password"); err != nil {
		t.Fatal(err)
	}
	// A small cap keeps the slow password checks few; the logic is the same
	// as with the default of 100.
	const limit = 4
	a.loginGlobalRL.configure(limit, 15*time.Minute)
	// A correct password never uses the budget.
	if w := postLogin(a, "the-right-password", "192.0.2.50"); w.Code != http.StatusOK {
		t.Fatalf("right password = %d %s", w.Code, w.Body.String())
	}
	// Every attempt claims a different client address, so the per-client limit
	// never trips; the global limit still has to.
	for i := 0; i < limit; i++ {
		if w := postLogin(a, "guess", fmt.Sprintf("198.51.%d.%d", i/200, i%200+1)); w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d, want 401", i+1, w.Code)
		}
	}
	w := postLogin(a, "guess", "203.0.113.250")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("attempt %d = %d %v", limit+1, w.Code, w.Header())
	}
}

func TestLoginPerClientLimitStillAppliesFirst(t *testing.T) {
	a, err := New(context.Background(), Config{DataDir: t.TempDir(), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for i := 0; i < 10; i++ {
		if w := postLogin(a, "guess", "198.51.100.9"); w.Code == http.StatusTooManyRequests {
			t.Fatalf("attempt %d was limited too early", i+1)
		}
	}
	if w := postLogin(a, "guess", "198.51.100.9"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("attempt 11 from one client = %d", w.Code)
	}
	// Another client is not affected by that one's limit.
	if w := postLogin(a, "guess", "198.51.100.10"); w.Code == http.StatusTooManyRequests {
		t.Fatal("a different client was limited")
	}
}
