package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func signedLaunch(token string, user int64, at time.Time) string {
	who := fmt.Sprintf(`{"id":%d,"first_name":"Ann"}`, user)
	sign := func(key []byte, text string) []byte {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(text))
		return mac.Sum(nil)
	}
	hash := sign(sign([]byte("WebAppData"), token), fmt.Sprintf("auth_date=%d\nsignature=abc\nuser=%s", at.Unix(), who))
	return url.Values{"auth_date": {fmt.Sprint(at.Unix())}, "signature": {"abc"}, "user": {who}, "hash": {hex.EncodeToString(hash)}}.Encode()
}

func TestTelegramApp(t *testing.T) {
	ctx := context.Background()
	a, session := archiveTestApp(t, false)
	if err := a.config.SetAdminPassword(ctx, "right password"); err != nil {
		t.Fatal(err)
	}
	// The app also sets the button by itself in the background.
	var button atomic.Value
	var refuse atomic.Bool
	button.Store("")
	shown := func(text string) bool { return strings.Contains(button.Load().(string), text) }
	bot := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if refuse.Load() {
			w.WriteHeader(400)
			fmt.Fprint(w, `{"ok":false,"error_code":400,"description":"Bad Request: BUTTON_URL_INVALID"}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/setChatMenuButton") {
			raw, _ := io.ReadAll(r.Body)
			button.Store(string(raw))
		}
		fmt.Fprint(w, `{"ok":true,"result":true}`)
	}))
	defer bot.Close()
	const owner = 4242
	s := a.alerts
	s.base = bot.URL
	sealed, err := s.sealToken(ctx, testBotToken)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.state.Token, s.state.ChatID, s.state.BotUsername = sealed, owner, "ann_bot"
	s.mu.Unlock()

	call := func(cookie, method, path string, body any, want int) (map[string]any, string) {
		t.Helper()
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
		r.Host = "media.example.com"
		r.Header.Set("Origin", "https://media.example.com")
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: a.sessions.CookieName(), Value: cookie})
		}
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		made := ""
		for _, c := range w.Result().Cookies() {
			made = c.Value
		}
		return out, made
	}
	open := func(token string, user int64, at time.Time, want int, code string) string {
		t.Helper()
		out, made := call("", "POST", "/api/login/telegram", map[string]any{"data": signedLaunch(token, user, at)}, want)
		if code != "" && out["code"] != code || (made != "") != (want == 200) {
			t.Fatal(out, made)
		}
		return made
	}
	on := map[string]any{"on": true, "password": "right password"}
	now := time.Now()

	open(testBotToken, owner, now, 403, "APP_OFF")
	call("", "PUT", "/api/alerts/app", on, 401)
	call(session, "PUT", "/api/alerts/app", map[string]any{"on": true}, 403)
	call(session, "PUT", "/api/alerts/app", on, 409) // no address yet
	call(session, "PUT", "/api/alerts", map[string]any{"address": "http://10.0.0.2:3000"}, 200)
	call(session, "PUT", "/api/alerts/app", on, 409)
	call(session, "PUT", "/api/alerts", map[string]any{"address": "https://media.example.com/"}, 200)
	refuse.Store(true)
	call(session, "PUT", "/api/alerts/app", on, 422)
	open(testBotToken, owner, now, 403, "APP_OFF")
	refuse.Store(false)
	if out, _ := call(session, "PUT", "/api/alerts/app", on, 200); out["app"] != true {
		t.Fatal(out)
	}
	if !shown(`"url":"https://media.example.com/login.html?app=1"`) || !shown(`"chat_id":4242`) {
		t.Fatal(button.Load())
	}

	open(testBotToken, owner+1, now, 401, "APP_STRANGER")
	open(testBotToken[:len(testBotToken)-1]+"_", owner, now, 401, "APP_STRANGER")
	open(testBotToken, owner, now.Add(-time.Hour), 401, "APP_LATE")
	made := open(testBotToken, owner, now.Add(-time.Minute), 200, "")
	call(made, "GET", "/api/alerts", nil, 200)

	// The button follows the language, and goes with the address.
	call(session, "PUT", "/api/alerts", map[string]any{"lang": "th"}, 200)
	if err := s.syncApp(ctx); err != nil || !shown("คลัง") {
		t.Fatal(err, button.Load())
	}
	call(session, "PUT", "/api/alerts", map[string]any{"address": ""}, 200)
	if err := s.syncApp(ctx); err != nil || !shown(`"default"`) {
		t.Fatal(err, button.Load())
	}
	open(testBotToken, owner, now, 403, "APP_OFF")

	// Whoever may change the address must not send the owner's button to
	// another page: a new address is switched on with the password.
	call(session, "PUT", "/api/alerts", map[string]any{"address": "https://media.example.com"}, 200)
	open(testBotToken, owner, now, 403, "APP_OFF")

	// Somebody who had to reset the password starts with nothing else open.
	call(session, "PUT", "/api/alerts/app", on, 200)
	open(testBotToken, owner, now, 200, "")
	a.resetTokens["reset"] = now.Add(time.Minute)
	_, session = call("", "POST", "/api/auth/reset/confirm", map[string]any{"token": "reset", "newPassword": "new password"}, 200)
	open(testBotToken, owner, now, 403, "APP_OFF")

	on["password"] = "new password"
	call(session, "PUT", "/api/alerts/app", on, 200)
	call(session, "DELETE", "/api/alerts", nil, 200)
	s.mu.Lock()
	app := s.state.App
	s.mu.Unlock()
	if !shown(`"default"`) || app {
		t.Fatal("the button stayed", button.Load())
	}
}
