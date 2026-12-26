package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/download"
)

const testBotToken = "123456789:AAtest_token_AAtest_token_AAtest_token"

// fakeBot is Telegram's Bot API for the tests.
type fakeBot struct {
	mu      sync.Mutex
	starts  []string
	sent    []string
	chats   []int64
	answer  string // a non-empty body answers sendMessage instead
	updates string // likewise for getUpdates
	*httptest.Server
}

func newFakeBot(t *testing.T) *fakeBot {
	bot := &fakeBot{}
	bot.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bot.mu.Lock()
		defer bot.mu.Unlock()
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		method, ok := strings.CutPrefix(r.URL.Path, "/bot"+testBotToken+"/")
		if !ok {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"ok":false,"error_code":401,"description":"Unauthorized"}`)
			return
		}
		switch method {
		case "getMe":
			fmt.Fprint(w, `{"ok":true,"result":{"id":123456789,"first_name":"Alerts","username":"my_alerts_bot"}}`)
		case "getUpdates":
			if bot.updates != "" {
				fmt.Fprint(w, bot.updates)
				return
			}
			var updates []map[string]any
			for i, text := range bot.starts {
				updates = append(updates, map[string]any{"update_id": i, "message": map[string]any{"text": text, "chat": map[string]any{"id": 500 + i, "type": "private", "first_name": fmt.Sprintf("Person %d", i)}}})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": updates})
		case "sendMessage":
			if bot.answer != "" {
				fmt.Fprint(w, bot.answer)
				return
			}
			bot.sent = append(bot.sent, body["text"].(string))
			bot.chats = append(bot.chats, int64(body["chat_id"].(float64)))
			fmt.Fprint(w, `{"ok":true,"result":{}}`)
		}
	}))
	t.Cleanup(bot.Close)
	return bot
}

func (b *fakeBot) take() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.sent
	b.sent = nil
	return out
}

type alertHarness struct {
	*testing.T
	a     *App
	s     *alertService
	bot   *fakeBot
	admin string
	clock time.Time
	free  uint64
}

func newAlertHarness(t *testing.T) *alertHarness {
	t.Helper()
	h := &alertHarness{T: t, bot: newFakeBot(t), clock: time.Date(2026, 12, 26, 5, 0, 0, 0, time.UTC), free: 100 << 30}
	previous := diskFreeBytes
	diskFreeBytes = func(string) (uint64, error) { return h.free, nil }
	t.Cleanup(func() { diskFreeBytes = previous })
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	// The background loop would compete with the steps of the test.
	h.a, h.s = a, newAlertService(a)
	h.s.base, h.s.now = h.bot.URL, func() time.Time { return h.clock }
	h.s.savedIDs = func() (map[string]bool, error) { return map[string]bool{"main": true}, nil }
	h.engine("stopped", "")
	if h.admin, err = a.sessions.Create(context.Background(), "admin"); err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *alertHarness) engine(state, cause string) {
	h.s.engineStatus = func(context.Context) (map[string]any, error) {
		status := map[string]any{"state": state, "error": nil}
		if cause != "" {
			status["error"] = cause
		}
		return status, nil
	}
}

func (h *alertHarness) call(handler http.HandlerFunc, body string) (int, map[string]any) {
	h.Helper()
	rr := httptest.NewRecorder()
	handler(rr, httptest.NewRequest(http.MethodPost, "/api/alerts", strings.NewReader(body)))
	var out map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		h.Fatal(err)
	}
	if strings.Contains(rr.Body.String(), testBotToken) {
		h.Fatalf("the bot token leaked: %s", rr.Body)
	}
	return rr.Code, out
}

func (h *alertHarness) link() {
	h.Helper()
	code, out := h.call(h.s.handleBot, `{"token":"`+testBotToken+`"}`)
	if code != 200 {
		h.Fatalf("bot = %d %v", code, out)
	}
	_, start, _ := strings.Cut(out["link"].(string), "?start=")
	h.bot.mu.Lock()
	h.bot.starts = append(h.bot.starts, "/start "+start)
	h.bot.mu.Unlock()
	if code, out = h.call(h.s.handleLink, `{"lang":"en","timezone":"Asia/Bangkok","events":{"daily":false}}`); code != 200 || out["linked"] != true {
		h.Fatalf("link = %d %v", code, out)
	}
	h.tick()
	h.expect("Connected")
}

func (h *alertHarness) tick() {
	h.s.check(context.Background())
	h.s.deliver(context.Background())
}

func (h *alertHarness) expect(parts ...string) {
	h.Helper()
	got := h.bot.take()
	if len(got) != len(parts) {
		h.Fatalf("messages = %q, want %q", got, parts)
	}
	for i, part := range parts {
		if !strings.Contains(got[i], part) {
			h.Fatalf("message %d = %q, want %q", i, got[i], part)
		}
	}
}

func (h *alertHarness) autoStart(on bool) {
	h.Helper()
	if err := h.a.setAutoStart(context.Background(), on); err != nil {
		h.Fatal(err)
	}
}

func TestAlertsLinkOnlyTheChatWithTheCode(t *testing.T) {
	h := newAlertHarness(t)
	if code, out := h.call(h.s.handleBot, `{"token":"nonsense"}`); code != 400 || out["code"] != "BAD_TOKEN" {
		t.Fatalf("bad token = %d %v", code, out)
	}
	if code, out := h.call(h.s.handleBot, `{"token":"987654321:BBtest_token_BBtest_token_BBtest_token"}`); code != 422 || out["code"] != "BAD_TOKEN" {
		t.Fatalf("refused token = %d %v", code, out)
	}
	if code, out := h.call(h.s.handleLink, `{}`); code != 409 || out["code"] != "LINK_EXPIRED" {
		t.Fatalf("link without a bot = %d %v", code, out)
	}
	if code, _ := h.call(h.s.handleBot, `{"token":" `+testBotToken+` "}`); code != 200 {
		t.Fatalf("bot = %d", code)
	}
	h.bot.starts = []string{"/start", "/start 000000", "hello"}
	if _, out := h.call(h.s.handleLink, `{}`); out["linked"] != false {
		t.Fatalf("a stranger was linked: %v", out)
	}
	h.link()
	if h.bot.chats[0] != 503 {
		t.Fatalf("sent to chat %d", h.bot.chats[0])
	}
	h.s.mu.Lock()
	lang, zone, name := h.s.state.Lang, h.s.state.Timezone, h.s.state.ChatName
	h.s.mu.Unlock()
	if lang != "en" || zone != "Asia/Bangkok" || name != "Person 3" {
		t.Fatalf("state = %q %q %q", lang, zone, name)
	}
	var raw string
	if err := h.a.db.Reader.QueryRow(`SELECT value FROM kv WHERE key=?`, alertsKey).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, testBotToken) {
		t.Fatal("the token is stored in plain text")
	}
	h.bot.updates = `{"ok":false,"error_code":409,"description":"Conflict"}`
	h.call(h.s.handleBot, `{"token":"`+testBotToken+`"}`)
	if code, out := h.call(h.s.handleLink, `{}`); code != 422 || out["code"] != "BOT_IN_USE" {
		t.Fatalf("webhook bot = %d %v", code, out)
	}
	// The link that failed leaves the connected bot alone.
	if code, _ := h.call(h.s.handleTest, ``); code != 200 {
		t.Fatalf("test = %d", code)
	}
	h.expect("Test message")
	h.clock = h.clock.Add(alertLinkFor + time.Second)
	if code, _ := h.call(h.s.handleLink, `{}`); code != 409 {
		t.Fatalf("expired link = %d", code)
	}
	if _, out := h.call(h.s.handleRemove, `{}`); out["linked"] != false {
		t.Fatalf("remove = %v", out)
	}
	h.free = 1
	h.tick()
	h.expect()
}

func TestAlertRoutesAreAdminOnly(t *testing.T) {
	h := newAlertHarness(t)
	guest, err := h.a.sessions.Create(context.Background(), "guest")
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"GET /api/alerts", "PUT /api/alerts", "DELETE /api/alerts", "POST /api/alerts/bot", "POST /api/alerts/link", "POST /api/alerts/test"} {
		method, path, _ := strings.Cut(route, " ")
		for token, want := range map[string]int{"": 401, guest: 403} {
			r := httptest.NewRequest(method, path, strings.NewReader(`{}`))
			if token != "" {
				r.AddCookie(&http.Cookie{Name: h.a.sessions.CookieName(), Value: token})
			}
			rr := httptest.NewRecorder()
			h.a.Handler().ServeHTTP(rr, r)
			if rr.Code != want {
				t.Errorf("%s = %d, want %d", route, rr.Code, want)
			}
		}
	}
}

func TestAlertSettingsAreChecked(t *testing.T) {
	h := newAlertHarness(t)
	for _, bad := range []string{`{"events":{"nope":true}}`, `{"diskGB":-1}`, `{"dailyTime":"9:00"}`, `{"dailyTime":"25:00"}`, `{"timezone":"Mars/Base"}`, `{"timezone":""}`, `{"lang":"xx"}`} {
		if code, _ := h.call(h.s.handleSave, bad); code != 400 {
			t.Errorf("%s = %d", bad, code)
		}
	}
	code, out := h.call(h.s.handleSave, `{"events":{"backup":false},"diskGB":12.5,"dailyTime":"21:30","timezone":"Asia/Bangkok","lang":"th"}`)
	events := out["events"].(map[string]any)
	if code != 200 || out["diskGB"] != 12.5 || out["dailyTime"] != "21:30" || events["backup"] != false || events["disk"] != true {
		t.Fatalf("saved = %d %v", code, out)
	}
	again := newAlertService(h.a)
	if err := again.load(context.Background()); err != nil {
		t.Fatal(err)
	}
	if again.state.Lang != "th" || again.state.Events["backup"] || !again.state.Events["disk"] {
		t.Fatalf("reloaded = %+v", again.state)
	}
}

func TestDiskAlertsAreSentOnceEach(t *testing.T) {
	h := newAlertHarness(t)
	h.link()
	h.free = 4 << 30
	h.tick()
	h.expect("Disk almost full: 4")
	h.tick()
	h.free = 5<<30 + 1 // back over the limit, but barely
	h.tick()
	h.free = 4 << 30
	h.tick()
	h.expect()
	h.free = 6 << 30
	h.tick()
	h.expect("Disk space is fine")

	h.free = 100 << 20 // under the 1 GB the queue needs
	h.a.applyDiskGuard(map[string]any{})
	h.a.monitor.RecheckDisk(false)
	h.tick()
	h.tick()
	h.expect("Downloads are paused")
	h.free = 3 << 30
	h.a.monitor.RecheckDisk(false)
	h.tick()
	h.tick()
	h.expect("Disk almost full")
	h.free = 100 << 30
	h.tick()
	h.expect("Disk space is fine")

	h.call(h.s.handleSave, `{"diskGB":0}`)
	h.free = 2 << 30
	h.tick()
	h.expect()
}

func TestAccountAndMonitorAlerts(t *testing.T) {
	h := newAlertHarness(t)
	ctx := context.Background()
	config, err := h.a.config.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	config["accounts"] = []any{map[string]any{"id": "main", "name": "Family phone"}}
	if err := h.a.config.Save(ctx, config); err != nil {
		t.Fatal(err)
	}
	h.link()
	h.autoStart(true)

	h.engine("error", "account main: Telegram session expired; sign in again in Accounts")
	h.tick()
	h.expect("“Family phone” was signed out")
	h.clock = h.clock.Add(time.Hour)
	h.tick()
	h.expect() // no second alert for the monitor being down
	logins := map[string]bool{"main": true}
	h.s.checkLogins = func(context.Context) map[string]bool { return logins }
	h.engine("running", "")
	h.tick()
	h.tick()
	h.expect("signed in again")

	// Signed out while running: found by the periodic check.
	logins = map[string]bool{"main": false}
	h.tick()
	h.expect()
	h.clock = h.clock.Add(alertLoginEvery)
	h.tick()
	h.expect("was signed out")
	logins = map[string]bool{} // could not ask: still signed out
	h.tick()
	h.expect()
	h.s.savedIDs = func() (map[string]bool, error) { return map[string]bool{}, nil }
	h.tick()
	h.expect("running again") // account removed and the rest runs
	if h.s.accountReported() {
		t.Fatal("a removed account is still reported")
	}

	h.engine("error", "account main: dial tcp: i/o timeout")
	h.tick()
	h.clock = h.clock.Add(9 * time.Minute)
	h.tick()
	h.expect()
	h.engine("starting", "")
	h.clock = h.clock.Add(2 * time.Minute)
	h.tick()
	h.expect()
	h.engine("error", "account main: dial tcp: i/o timeout")
	h.tick()
	h.tick()
	h.expect("i/o timeout")
	h.engine("running", "")
	h.tick()
	h.expect("running again")

	h.autoStart(false)
	h.engine("stopped", "")
	h.tick()
	h.clock = h.clock.Add(time.Hour)
	h.tick()
	h.expect() // stopped on purpose
}

func TestBackupAlertsAreGrouped(t *testing.T) {
	h := newAlertHarness(t)
	fail := func(destination, n int) {
		t.Helper()
		for range n {
			if _, err := h.a.db.Writer.Exec(`INSERT INTO backup_jobs(destination_id,status,finished_at,error) VALUES(?,'failed',?,'disk quota exceeded')`, destination, h.clock.UnixMilli()); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := h.a.db.Writer.Exec(`INSERT INTO backup_destinations(id,name,provider,config_blob,enabled,created_at) VALUES(1,'NAS','local',x'00',1,1),(2,'S3','s3',x'00',1,1)`); err != nil {
		t.Fatal(err)
	}
	fail(1, 4)
	h.clock = h.clock.Add(time.Minute)
	h.link() // failures from before are not news
	h.clock = h.clock.Add(time.Minute)
	fail(1, 3)
	fail(2, 1)
	h.tick()
	h.expect("3 file(s) could not be backed up to “NAS”.\ndisk quota exceeded", "1 file(s) could not be backed up to “S3”")
	h.clock = h.clock.Add(time.Hour)
	fail(1, 2)
	h.tick()
	h.expect()
	h.clock = h.clock.Add(alertBackupEvery)
	h.tick()
	h.tick()
	h.expect("2 file(s)")
}

func TestDailySummaryUsesTheBrowsersTimeZone(t *testing.T) {
	h := newAlertHarness(t)
	h.link()
	add := func(group string, size, age int64) {
		t.Helper()
		if _, err := h.a.db.Writer.Exec(`INSERT INTO tgdl_processing_attempts(group_id,group_name,message_id,file_name,file_size,origin,media_key,created_at,outcome) VALUES(?,?,1,'a.jpg',?,'live','k',?,'downloaded')`, group, group, size, h.clock.UnixMilli()-age); err != nil {
			t.Fatal(err)
		}
	}
	// 09:00 in Bangkok is 02:00 UTC.
	h.call(h.s.handleSave, `{"events":{"daily":true},"dailyTime":"09:00","timezone":"Asia/Bangkok"}`)
	h.clock = time.Date(2026, 12, 27, 1, 59, 0, 0, time.UTC)
	add("Nature", 1<<20, 1000)
	add("Nature", 1<<20, 1000)
	add("City", 1<<20, 1000)
	add("Old", 1<<20, 25*3600*1000)
	h.tick()
	h.expect()
	h.clock = h.clock.Add(time.Minute)
	h.tick()
	h.tick()
	got := h.bot.take()
	if len(got) != 1 || !strings.Contains(got[0], "2026-12-27") || !strings.Contains(got[0], "New files: 3 (3") || !strings.Contains(got[0], "• Nature: 2\n• City: 1") || strings.Contains(got[0], "Old") || !strings.Contains(got[0], "Free disk space: 100") {
		t.Fatalf("summary = %q", got)
	}
	h.clock = h.clock.Add(24*time.Hour + 3*time.Hour) // the server was off at 09:00
	h.tick()
	h.expect()
	h.call(h.s.handleSave, `{"dailyTime":"23:30"}`)
	h.clock = time.Date(2026, 12, 28, 17, 10, 0, 0, time.UTC) // 00:10 the next day
	h.tick()
	h.tick()
	h.expect("No new files.")
}

func TestUndeliveredAlertsAreRetriedAfterARestart(t *testing.T) {
	h := newAlertHarness(t)
	h.link()
	h.bot.answer = `{"ok":false,"error_code":429,"description":"Too Many Requests","parameters":{"retry_after":300}}`
	h.free = 1 << 30
	h.tick()
	h.expect()
	if _, out := h.call(h.s.handleGet, ``); out["waiting"] != 1.0 || !strings.Contains(out["lastError"].(string), "Too Many") {
		t.Fatalf("view = %v", out)
	}
	h.bot.answer = ""
	restarted := newAlertService(h.a)
	restarted.base, restarted.now, restarted.savedIDs = h.s.base, h.s.now, h.s.savedIDs
	if err := restarted.load(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.s = restarted
	h.engine("stopped", "")
	h.clock = h.clock.Add(4 * time.Minute)
	h.tick()
	h.expect() // Telegram asked for five minutes
	h.clock = h.clock.Add(time.Minute)
	h.tick()
	h.tick()
	h.expect("Disk almost full")
	if _, out := h.call(h.s.handleGet, ``); out["waiting"] != 0.0 || out["lastError"] != "" {
		t.Fatalf("view = %v", out)
	}

	h.bot.Close() // offline for more than a day: old news is dropped
	h.free = 100 << 30
	h.tick()
	h.clock = h.clock.Add(alertKeepFor + time.Minute)
	h.tick()
	if _, out := h.call(h.s.handleGet, ``); out["waiting"] != 0.0 || !strings.Contains(out["lastError"].(string), "cannot reach Telegram") {
		t.Fatalf("view = %v", out)
	}
	if code, out := h.call(h.s.handleTest, ``); code != 422 || out["code"] != "TELEGRAM_UNREACHABLE" {
		t.Fatalf("offline test = %d %v", code, out)
	}
}

func TestAlertsFollowAGroupThatBecameASupergroup(t *testing.T) {
	h := newAlertHarness(t)
	h.link()
	h.bot.answer = `{"ok":false,"error_code":400,"description":"upgraded","parameters":{"migrate_to_chat_id":-1001}}`
	h.call(h.s.handleTest, ``)
	h.bot.answer = ""
	if code, _ := h.call(h.s.handleTest, ``); code != 200 || h.bot.chats[len(h.bot.chats)-1] != -1001 {
		t.Fatalf("test = %d to %v", code, h.bot.chats)
	}
}

func TestAlertTextsAreComplete(t *testing.T) {
	for lang, texts := range alertTexts {
		for key, english := range alertTexts["en"] {
			text := texts[key]
			if text == "" {
				t.Errorf("%s: %s is missing", lang, key)
			}
			for _, name := range []string{"{name}", "{count}", "{free}", "{limit}", "{need}", "{minutes}", "{error}", "{date}", "{size}"} {
				if strings.Count(text, name) != strings.Count(english, name) {
					t.Errorf("%s: %s: %s differs", lang, key, name)
				}
			}
		}
		if len(texts) != len(alertTexts["en"]) {
			t.Errorf("%s has %d texts", lang, len(texts))
		}
	}
	if got := alertText("xx", "monitor", "minutes", "10", "error", ""); strings.Contains(got, "{") || strings.HasSuffix(got, "\n") {
		t.Errorf("fallback = %q", got)
	}
}

func TestLinkKeepsWhatItUnderstands(t *testing.T) {
	h := newAlertHarness(t)
	h.call(h.s.handleBot, `{"token":"`+testBotToken+`"}`)
	h.bot.starts = []string{"/start " + h.s.pending.code}
	_, out := h.call(h.s.handleLink, `{"lang":"auto","timezone":"Asia/Bangkok"}`)
	if out["linked"] != true || out["lang"] != "en" || out["timezone"] != "Asia/Bangkok" {
		t.Fatalf("link = %v", out)
	}
	// The answer was lost, or a second tab asks: still connected.
	if code, out := h.call(h.s.handleLink, `{}`); code != 200 || out["linked"] != true {
		t.Fatalf("asked again = %d %v", code, out)
	}
	h.clock = h.clock.Add(3 * time.Minute)
	if code, _ := h.call(h.s.handleLink, `{}`); code != 409 {
		t.Fatalf("much later = %d", code)
	}
}

func TestMonitorAlertWithoutTheAccountAlert(t *testing.T) {
	h := newAlertHarness(t)
	h.link()
	h.autoStart(true)
	h.call(h.s.handleSave, `{"events":{"account":false}}`)
	h.engine("error", "account main: Telegram session expired; sign in again in Accounts")
	h.tick()
	h.expect()
	h.clock = h.clock.Add(alertMonitorAfter)
	h.tick()
	h.tick()
	h.expect("Monitoring has been down")
}

func TestReplacingASignedOutAccountIsReported(t *testing.T) {
	h := newAlertHarness(t)
	h.link()
	h.autoStart(true)
	h.engine("error", "account main: Telegram session expired; sign in again in Accounts")
	h.tick()
	h.expect("was signed out")
	h.s.savedIDs = func() (map[string]bool, error) { return map[string]bool{}, nil }
	h.engine("stopped", "")
	h.tick()
	h.expect()
	h.s.savedIDs = func() (map[string]bool, error) { return map[string]bool{"main_1": true}, nil }
	h.engine("running", "")
	h.tick()
	h.tick()
	h.expect("running again")
}

func TestDiskPauseEndsWhileMonitoringIsStopped(t *testing.T) {
	h := newAlertHarness(t)
	h.link()
	h.free = 100 << 20
	h.a.applyDiskGuard(map[string]any{})
	h.tick()
	h.expect("Downloads are paused")
	h.free = 100 << 30
	h.tick()
	h.tick()
	h.expect("Disk space is fine")
}

func TestChangingTheDiskLimitIsNotAnAllClear(t *testing.T) {
	h := newAlertHarness(t)
	h.link()
	h.free = 2 << 30
	h.tick()
	h.expect("Disk almost full")
	h.call(h.s.handleSave, `{"diskGB":1}`)
	h.tick()
	h.call(h.s.handleSave, `{"diskGB":0}`)
	h.tick()
	h.expect()
	h.call(h.s.handleSave, `{"diskGB":3}`)
	h.tick()
	h.expect("alert set at 3")
}

func TestSwitchingAlertsOffDropsWhatWaits(t *testing.T) {
	h := newAlertHarness(t)
	h.link()
	h.bot.answer = `{"ok":false,"error_code":500,"description":"x"}`
	h.free = 1 << 30
	h.tick()
	h.bot.answer = ""
	h.call(h.s.handleSave, `{"enabled":false}`)
	h.clock = h.clock.Add(time.Hour)
	h.tick()
	h.expect()
}

func TestDailySummaryCountsSlowDownloadsOnce(t *testing.T) {
	h := newAlertHarness(t)
	ctx := context.Background()
	h.link()
	h.call(h.s.handleSave, `{"events":{"daily":true},"dailyTime":"09:00","timezone":"UTC"}`)
	real := time.Now().UTC()
	h.clock = time.Date(real.Year(), real.Month(), real.Day()+1, 9, 0, 0, 0, time.UTC)
	id, err := h.a.startProcessingAttempt(ctx, download.Item{GroupID: "g", GroupName: "Big", MessageID: 1, Name: "big.mkv"}, "live")
	if err != nil {
		t.Fatal(err)
	}
	h.tick()
	h.expect("No new files")
	// Started long before the window, saved inside it, forward still waiting.
	if _, err := h.a.db.Writer.Exec(`UPDATE tgdl_processing_attempts SET created_at=1 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if err := h.a.finishProcessingAttempt(ctx, id, "downloaded", "", "", "pending"); err != nil {
		t.Fatal(err)
	}
	var saved int64
	if err := h.a.db.Reader.QueryRow(`SELECT downloaded_at FROM tgdl_processing_attempts WHERE id=?`, id).Scan(&saved); err != nil || saved < real.UnixMilli() {
		t.Fatalf("downloaded_at = %d %v", saved, err)
	}
	if _, err := h.a.db.Writer.Exec(`UPDATE tgdl_processing_attempts SET downloaded_at=? WHERE id=?`, h.clock.Add(time.Hour).UnixMilli(), id); err != nil {
		t.Fatal(err)
	}
	// The forward finishing later does not make it a new file again.
	if err := h.a.finishProcessingAttempt(ctx, id, "downloaded", "", "", "forwarded"); err != nil {
		t.Fatal(err)
	}
	h.clock = h.clock.Add(24 * time.Hour)
	h.tick()
	h.expect("• Big: 1")
	h.clock = h.clock.Add(24 * time.Hour)
	h.tick()
	h.expect("No new files")
}

func TestDailySummaryTimeChanges(t *testing.T) {
	h := newAlertHarness(t) // 05:00 UTC
	h.link()
	h.call(h.s.handleSave, `{"events":{"daily":true},"dailyTime":"04:00","timezone":"UTC"}`)
	h.tick()
	h.expect() // the next 04:00 is the first
	h.clock = h.clock.Add(23 * time.Hour)
	h.tick()
	h.expect("Last 24 hours")
	h.call(h.s.handleSave, `{"dailyTime":"18:00"}`)
	h.tick()
	h.expect()
	h.clock = h.clock.Add(14 * time.Hour)
	h.tick()
	h.tick()
	h.expect("Last 24 hours") // later the same day
	zone, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	// 00:30 does not exist on this day.
	if _, day := lastDue(time.Date(2026, 9, 6, 1, 5, 0, 0, zone), "00:30"); day != "2026-09-06" {
		t.Fatalf("day = %s", day)
	}
}
