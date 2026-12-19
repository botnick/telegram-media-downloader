package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRateLimiterExpiresEntriesAndReportsRemaining(t *testing.T) {
	l := newRateLimiter(2, time.Minute)
	now := time.Unix(100, 0)
	if ok, remaining, _ := l.allow("ip", now); !ok || remaining != 1 {
		t.Fatalf("first result = %v %d", ok, remaining)
	}
	if ok, remaining, _ := l.allow("ip", now.Add(time.Second)); !ok || remaining != 0 {
		t.Fatalf("second result = %v %d", ok, remaining)
	}
	if ok, _, retry := l.allow("ip", now.Add(2*time.Second)); ok || retry <= 0 {
		t.Fatalf("third result = %v retry=%s", ok, retry)
	}
	if ok, remaining, _ := l.allow("ip", now.Add(time.Minute+time.Second)); !ok || remaining != 1 {
		t.Fatalf("expired result = %v %d", ok, remaining)
	}
}

func TestRateLimiterCapacityNeverResetsLiveQuotas(t *testing.T) {
	l := newRateLimiter(1, time.Minute)
	now := time.Unix(100, 0)
	for i := 0; i < 10000; i++ {
		if ok, _, _ := l.allow(fmt.Sprint(i), now); !ok {
			t.Fatal("capacity", i)
		}
	}
	if ok, _, _ := l.allow("new", now); ok {
		t.Fatal("capacity failed open")
	}
	if ok, _, _ := l.allow("0", now); ok {
		t.Fatal("old client evicted")
	}
	if ok, _, _ := l.allow("new", now.Add(time.Minute)); !ok {
		t.Fatal("capacity not reclaimed")
	}
	if len(l.clients) != 1 || len(l.expires) != 1 {
		t.Fatal("expired state retained")
	}
	l.configure(2, time.Second)
	if len(l.clients) != 0 || len(l.expires) != 0 {
		t.Fatal("window change left stale expirations")
	}
}

func TestFailedLoginLimitCountsOnlyWrongPasswordsFromAnyAddress(t *testing.T) {
	l := newRateLimiter(2, time.Minute)
	served := 0
	h := l.failedLoginMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served++
		if r.Header.Get("X-Password") != "right" {
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	try := func(i int, password string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/login", nil)
		req.RemoteAddr = fmt.Sprintf("203.0.113.%d:4000", i+1)
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("198.51.100.%d", i+1))
		req.Header.Set("X-Password", password)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	// Successful logins never use the budget.
	for i := 0; i < 5; i++ {
		if code := try(i, "right"); code != http.StatusOK {
			t.Fatalf("login %d: %d", i, code)
		}
	}
	if try(10, "wrong") != http.StatusUnauthorized || try(11, "wrong") != http.StatusUnauthorized {
		t.Fatal("first wrong passwords should reach the handler")
	}
	before := served
	if code := try(12, "wrong"); code != http.StatusTooManyRequests || served != before {
		t.Fatalf("third wrong password from a new address: code=%d served=%d", code, served-before)
	}
}

// Requests that arrive together must not all pass the check before any of
// them has failed (the password check is slow and serialised).
func TestFailedLoginLimitHoldsUnderConcurrentGuesses(t *testing.T) {
	l := newRateLimiter(3, time.Minute)
	release := make(chan struct{})
	var served atomic.Int64
	h := l.failedLoginMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		<-release
		w.WriteHeader(http.StatusUnauthorized)
	}))
	var wg sync.WaitGroup
	codes := make(chan int, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/login", nil))
			codes <- rec.Code
		}()
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(codes) < 17 {
		time.Sleep(time.Millisecond)
	}
	close(release)
	wg.Wait()
	close(codes)
	limited := 0
	for code := range codes {
		if code == http.StatusTooManyRequests {
			limited++
		}
	}
	if served.Load() != 3 || limited != 17 {
		t.Fatalf("served=%d limited=%d", served.Load(), limited)
	}
}
