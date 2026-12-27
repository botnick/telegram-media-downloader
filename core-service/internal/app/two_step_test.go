package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/auth"
)

const twoStepPassword = "correct horse battery"

type twoStepClient struct {
	t      *testing.T
	a      *App
	cookie string
}

func (c *twoStepClient) do(method, path string, body map[string]any) (int, map[string]any) {
	c.t.Helper()
	raw, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
	if c.cookie != "" {
		r.AddCookie(&http.Cookie{Name: c.a.sessions.CookieName(), Value: c.cookie})
	}
	w := httptest.NewRecorder()
	c.a.Handler().ServeHTTP(w, r)
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == c.a.sessions.CookieName() {
			c.cookie = cookie.Value
		}
	}
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (c *twoStepClient) want(status int, code string, method, path string, body map[string]any) map[string]any {
	c.t.Helper()
	got, out := c.do(method, path, body)
	if got != status || (code != "" && out["code"] != code) {
		c.t.Fatalf("%s %s = %d %v, want %d %s", method, path, got, out, status, code)
	}
	return out
}

func newTwoStepApp(t *testing.T, output io.Writer) *App {
	t.Helper()
	a, err := New(context.Background(), Config{DataDir: t.TempDir(), Output: output})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	if err := a.config.SetAdminPassword(context.Background(), twoStepPassword); err != nil {
		t.Fatal(err)
	}
	a.loginRL.configure(1000, time.Hour)
	return a
}

// switchOn leaves two-step sign-in on and gives its secret and recovery codes.
// The code used is the previous one, so the current one is still free.
func (c *twoStepClient) switchOn() (string, []any) {
	c.t.Helper()
	c.want(200, "", "POST", "/api/login", map[string]any{"password": twoStepPassword})
	c.want(403, "BAD_PASSWORD", "POST", "/api/auth/two-step/start", map[string]any{"password": "wrong"})
	c.want(409, "NOT_STARTED", "POST", "/api/auth/two-step/confirm", map[string]any{"code": "123456"})
	secret := c.want(200, "", "POST", "/api/auth/two-step/start", map[string]any{"password": twoStepPassword})["secret"].(string)
	c.want(400, "BAD_CODE", "POST", "/api/auth/two-step/confirm", map[string]any{"code": "12"})
	for try := 0; ; try++ {
		code, err := auth.Code(secret, time.Now().Add(-30*time.Second))
		if err != nil {
			c.t.Fatal(err)
		}
		// The code can run out between here and the check.
		status, out := c.do("POST", "/api/auth/two-step/confirm", map[string]any{"code": code})
		if status == 200 {
			return secret, out["recoveryCodes"].([]any)
		}
		if out["code"] != "BAD_CODE" || try == 2 {
			c.t.Fatalf("confirm = %d %v", status, out)
		}
	}
}

func TestTwoStepSignIn(t *testing.T) {
	a := newTwoStepApp(t, io.Discard)
	other, me := &twoStepClient{t: t, a: a}, &twoStepClient{t: t, a: a}
	other.want(200, "", "POST", "/api/login", map[string]any{"password": twoStepPassword})
	secret, recovery := me.switchOn()

	// Whoever was signed in without a code is out; the one who set it up is in.
	other.want(401, "", "GET", "/api/config", nil)
	if left := me.want(200, "", "GET", "/api/auth/two-step", nil)["recoveryLeft"]; left != float64(auth.RecoveryCodeCount) {
		t.Fatalf("recovery codes left: %v", left)
	}
	if status, out := me.do("GET", "/api/config", nil); status != 200 || strings.Contains(strings.ToLower(jsonText(out)), strings.ToLower(secret)) {
		t.Fatal("the settings show the secret")
	}

	fresh := func() *twoStepClient { return &twoStepClient{t: t, a: a} }
	login := map[string]any{"password": twoStepPassword}
	c := fresh()
	c.want(403, "TWO_STEP_REQUIRED", "POST", "/api/login", login)
	if c.cookie != "" {
		t.Fatal("the password alone gave a session")
	}
	c.want(401, "BAD_CODE", "POST", "/api/login", map[string]any{"password": twoStepPassword, "code": "abcdef"})
	c.want(401, "", "POST", "/api/login", map[string]any{"password": "wrong", "code": "123456"})
	code, _ := auth.Code(secret, time.Now().Add(30*time.Second)) // free whatever the clock did meanwhile
	c.want(200, "", "POST", "/api/login", map[string]any{"password": twoStepPassword, "code": code})
	fresh().want(401, "CODE_USED", "POST", "/api/login", map[string]any{"password": twoStepPassword, "code": code})
	fresh().want(200, "", "POST", "/api/login", map[string]any{"password": twoStepPassword, "code": recovery[0]})
	fresh().want(401, "BAD_CODE", "POST", "/api/login", map[string]any{"password": twoStepPassword, "code": recovery[0]})

	renewed := me.want(200, "", "POST", "/api/auth/two-step/recovery-codes", map[string]any{"password": twoStepPassword, "code": recovery[1]})["recoveryCodes"].([]any)
	fresh().want(401, "BAD_CODE", "POST", "/api/login", map[string]any{"password": twoStepPassword, "code": recovery[2]})
	me.want(400, "BAD_CODE", "POST", "/api/auth/two-step/off", map[string]any{"password": twoStepPassword, "code": "000"})
	me.want(200, "", "POST", "/api/auth/two-step/off", map[string]any{"password": twoStepPassword, "code": renewed[0]})
	fresh().want(200, "", "POST", "/api/login", login)
}

func jsonText(v any) string { raw, _ := json.Marshal(v); return string(raw) }

func TestWrongCodesAreLimitedForAllCallersTogether(t *testing.T) {
	a := newTwoStepApp(t, io.Discard)
	me := &twoStepClient{t: t, a: a}
	_, recovery := me.switchOn()
	a.codeRL.configure(3, time.Hour)
	c := &twoStepClient{t: t, a: a}
	for i := 0; i < 3; i++ {
		c.want(401, "BAD_CODE", "POST", "/api/login", map[string]any{"password": twoStepPassword, "code": "1"})
	}
	c.want(429, "TOO_MANY_CODES", "POST", "/api/login", map[string]any{"password": twoStepPassword, "code": recovery[0]})
}

func TestResetKeepsTheSecondStepUnlessAsked(t *testing.T) {
	var log strings.Builder
	a := newTwoStepApp(t, &log)
	(&twoStepClient{t: t, a: a}).switchOn()
	for _, off := range []bool{false, true} {
		log.Reset()
		c := &twoStepClient{t: t, a: a}
		if out := c.want(200, "", "POST", "/api/auth/reset/request", nil); out["twoStep"] != true {
			t.Fatal(out)
		}
		token := strings.TrimSpace(log.String()[strings.LastIndex(log.String(), "Token: ")+7:])
		c.want(200, "", "POST", "/api/auth/reset/confirm", map[string]any{"token": token, "newPassword": twoStepPassword, "twoStepOff": off})
		want := 403
		if off {
			want = 200
		}
		(&twoStepClient{t: t, a: a}).want(want, "", "POST", "/api/login", map[string]any{"password": twoStepPassword})
	}
}
