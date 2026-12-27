package app

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // Windows and slim images have no time zone files

	"github.com/botnick/telegram-media-downloader/core-service/internal/backup"
	"github.com/botnick/telegram-media-downloader/core-service/internal/botapi"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
)

// Telegram alerts: problems that need the operator, and a daily summary,
// sent by the operator's own bot. Conditions are polled once a minute and
// each is reported once when it starts and once when it is over. What was
// reported, and messages not delivered yet, survive a restart.

const (
	alertsKey          = "telegram_alerts"
	alertEvery         = time.Minute
	alertLoginEvery    = 15 * time.Minute
	alertMonitorAfter  = 10 * time.Minute
	alertBackupEvery   = 6 * time.Hour
	alertKeepFor       = 24 * time.Hour
	alertDailyLate     = 2 * time.Hour
	alertOutboxMax     = 50
	alertLinkFor       = 15 * time.Minute
	alertDiskDefaultGB = 5.0
)

var alertEvents = []string{"disk", "account", "monitor", "backup", "daily", "gone", "unsent", "automation"}

type alertMessage struct {
	Text     string `json:"text"`
	Created  int64  `json:"created"`
	Next     int64  `json:"next"`
	Attempts int    `json:"attempts"`
}

type alertState struct {
	Token       string           `json:"token"` // sealed, base64
	BotUsername string           `json:"botUsername"`
	ChatID      int64            `json:"chatId"`
	ChatName    string           `json:"chatName"`
	Enabled     bool             `json:"enabled"`
	Events      map[string]bool  `json:"events"`
	DiskGB      float64          `json:"diskGB"`
	DailyTime   string           `json:"dailyTime"`
	Timezone    string           `json:"timezone"`
	Lang        string           `json:"lang"`
	Active      map[string]int64 `json:"active"`      // reported and not over yet: since when
	BackupSeen  map[string]int64 `json:"backupSeen"`  // destination: failures up to here are reported
	BackupSince int64            `json:"backupSince"` // failures from before linking are old news
	Outbox      []alertMessage   `json:"outbox"`
	LastDaily   string           `json:"lastDaily"`
	UnsentSeen  int64            `json:"unsentSeen"`
	GoneSeen    int64            `json:"goneSeen"` // deleted posts up to here are reported
	LastSentAt  int64            `json:"lastSentAt"`
	LastError   string           `json:"lastError"`

	Save      bool                  `json:"save"`      // download what the owner sends to the bot
	SaveSince int64                 `json:"saveSince"` // unix seconds; older messages are not for that
	SaveError string                `json:"saveError"`
	Digests   map[string]chatDigest `json:"digests,omitempty"` // chats summed up once a day (digest.go)
	Address   string                `json:"address"`           // of the dashboard, for buttons that open it
	App       bool                  `json:"app"`               // it opens inside Telegram (telegram_app.go)
	AppSet    string                `json:"appSet,omitempty"`  // the bot's button as Telegram has it
}

func (s *alertState) linked() bool { return s.Token != "" && s.ChatID != 0 }

func (s *alertState) wants(event string) bool {
	return s.linked() && s.Enabled && s.Events[event]
}

type alertService struct {
	app *App

	mu      sync.Mutex // guards everything below
	state   alertState
	pending *alertLink

	sendMu    sync.Mutex // one delivery at a time
	wake      chan struct{}
	base      string // Bot API address, replaced in tests
	now       func() time.Time
	linkedAt  time.Time
	loginAt   time.Time
	signedOut map[string]bool
	downSince time.Time
	saveWake  chan struct{}      // the settings of saving changed
	stopPoll  context.CancelFunc // ends the wait for messages
	saveCheck time.Duration      // between looks at files on their way
	asked     chan struct{}      // room for answers with files being sent
	answers   sync.WaitGroup     // those on their way
	menuFor   string             // token, chat and language the bot's menu was set for

	// The engine's side, replaced in tests.
	engineStatus func(context.Context) (map[string]any, error)
	checkLogins  func(context.Context) map[string]bool
	savedIDs     func() (map[string]bool, error)
}

// alertLink is a bot that was accepted but has no chat yet. It lives in
// memory only: the bot linked before keeps working until the new one is.
type alertLink struct {
	token, username, code string
	expires               time.Time
}

func newAlertService(a *App) *alertService {
	return &alertService{
		app: a, wake: make(chan struct{}, 1), saveWake: make(chan struct{}, 1), saveCheck: 3 * time.Second, asked: make(chan struct{}, 2), base: botAPIBase(), now: time.Now, signedOut: map[string]bool{}, state: defaultAlertState(),
		engineStatus: func(ctx context.Context) (map[string]any, error) { return a.monitor.Status(ctx) },
		checkLogins:  func(ctx context.Context) map[string]bool { return a.monitor.CheckLogins(ctx) },
		savedIDs: func() (map[string]bool, error) {
			saved, err := telegram.SavedSessions(a.dataDir)
			ids := map[string]bool{}
			for _, session := range saved {
				ids[session.ID] = true
			}
			return ids, err
		},
	}
}

// botAPIBase is api.telegram.org, or a self-hosted Bot API server where that
// address is blocked.
func botAPIBase() string {
	if base := strings.TrimRight(strings.TrimSpace(os.Getenv("TGDL_BOT_API_URL")), "/"); base != "" {
		return base
	}
	return botapi.DefaultBase
}

func defaultAlertState() alertState {
	events := map[string]bool{}
	for _, name := range alertEvents {
		events[name] = name != "gone" && name != "unsent" // interesting, not a problem
	}
	return alertState{Enabled: true, Events: events, DiskGB: alertDiskDefaultGB, DailyTime: "09:00", Timezone: "UTC", Lang: "en", Active: map[string]int64{}, BackupSeen: map[string]int64{}}
}

func (s *alertService) load(ctx context.Context) error {
	var raw string
	err := s.app.db.Reader.QueryRowContext(ctx, `SELECT value FROM kv WHERE key=?`, alertsKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	state := defaultAlertState()
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return fmt.Errorf("read alert settings: %w", err)
	}
	if state.Active == nil {
		state.Active = map[string]int64{}
	}
	if state.BackupSeen == nil {
		state.BackupSeen = map[string]int64{}
	}
	s.mu.Lock()
	s.state = state
	s.mu.Unlock()
	return nil
}

func (s *alertService) saveLocked(ctx context.Context) error {
	raw, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	_, err = s.app.db.Writer.ExecContext(ctx, `INSERT INTO kv(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, alertsKey, string(raw), s.now().UnixMilli())
	return err
}

func (s *alertService) logf(format string, args ...any) {
	if s.app.output != nil {
		fmt.Fprintf(s.app.output, "Alerts: "+format+"\n", args...)
	}
}

func (s *alertService) run(ctx context.Context) {
	ticker := time.NewTicker(alertEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.check(ctx)
		case <-s.wake:
		}
		if err := s.syncApp(ctx); err != nil && ctx.Err() == nil {
			s.logf("the bot's button was not set: %v", err)
		}
		s.deliver(ctx)
	}
}

func (s *alertService) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// check looks at every condition once and queues what changed.
func (s *alertService) check(ctx context.Context) {
	s.mu.Lock()
	ready := s.state.linked() && s.state.Enabled
	s.mu.Unlock()
	if !ready && !s.app.hooks.wants("problem") && !s.app.hooks.wants("daily") && !s.app.hooks.wants("gone") && !s.app.hooks.wants("unsent") {
		return
	}
	attempt, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	for name, fn := range map[string]func(context.Context) error{
		"disk": s.checkDisk, "engine": s.checkEngine, "backup": s.checkBackups, "daily": s.checkDaily, "gone": s.checkGone, "unsent": s.checkUnsent,
	} {
		if err := fn(attempt); err != nil && ctx.Err() == nil {
			s.logf("%s check failed: %v", name, err)
		}
	}
}

// raise reports a condition the first time; repeats are silent until clear.
func (s *alertService) raise(ctx context.Context, event, key, template string, args ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, already := s.state.Active[key]; already || !s.wantsLocked(event) {
		return nil
	}
	s.state.Active[key] = s.now().UnixMilli()
	s.tellLocked(ctx, event, template, false, func(lang string) string { return alertText(lang, template, args...) })
	return s.saveLocked(ctx)
}

// clear ends a reported condition. An empty template ends it silently.
func (s *alertService) clear(ctx context.Context, event, key, template string, args ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, active := s.state.Active[key]; !active {
		return nil
	}
	delete(s.state.Active, key)
	if template != "" {
		s.tellLocked(ctx, event, template, true, func(lang string) string { return alertText(lang, template, args...) })
	}
	return s.saveLocked(ctx)
}

// wantsLocked: the bot or a webhook takes this alert.
func (s *alertService) wantsLocked(event string) bool {
	return s.state.wants(event) || s.app.hooks.wants(event)
}

// tellLocked gives an alert to the bot and the webhooks that take it.
func (s *alertService) tellLocked(ctx context.Context, event, name string, over bool, text func(lang string) string) {
	if s.state.wants(event) {
		s.queueLocked(text(s.state.Lang))
	}
	if err := s.app.hooks.tell(ctx, event, name, over, text); err != nil {
		s.logf("webhooks: %v", err)
	}
}

// hookAdded prepares for a webhook that takes alerts: without a bot nobody
// has set the time zone yet, and what happened before is old news.
func (s *alertService) hookAdded(ctx context.Context, zone string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.linked() {
		return
	}
	if (alertSettings{Timezone: &zone}).problem() == "" {
		s.state.Timezone = zone
	}
	if !s.app.hooks.wants("daily") {
		s.restartDailyLocked()
	}
	if !s.app.hooks.wants("problem") {
		s.state.BackupSince = s.now().UnixMilli()
	}
	if err := s.saveLocked(ctx); err != nil {
		s.logf("save failed: %v", err)
	}
}

func (s *alertService) isActive(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.state.Active[key]
	return ok
}

func (s *alertService) queueLocked(text string) {
	now := s.now().UnixMilli()
	s.state.Outbox = append(s.state.Outbox, alertMessage{Text: truncateRunes(text, 3500), Created: now, Next: now})
	if extra := len(s.state.Outbox) - alertOutboxMax; extra > 0 {
		s.state.Outbox = slices.Delete(s.state.Outbox, 0, extra)
	}
	s.poke()
}

func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}

// ---- conditions ---------------------------------------------------------

func (s *alertService) checkDisk(ctx context.Context) error {
	s.mu.Lock()
	limitGB := s.state.DiskGB
	s.mu.Unlock()
	size := func(n uint64) string { return formatBytes(int64(min(n, 1<<62))) }
	status := s.app.monitor.DiskStatus()
	if status.Paused {
		// Only a running queue measures again by itself.
		if engine, err := s.engineStatus(ctx); err == nil && (engine["state"] == "stopped" || engine["state"] == "error") {
			status = s.app.monitor.RecheckDisk(false)
		}
	}
	free, err := freeSpaceFor(s.app.downloadsDir)
	if err != nil {
		return err
	}
	if status.Paused {
		return s.raise(ctx, "disk", "disk_paused", "disk_paused", "free", size(free), "need", size(status.ResumeBytes))
	}
	limit := uint64(limitGB * (1 << 30))
	low := limit > 0 && free < limit
	if s.isActive("disk_paused") {
		if low {
			// Running again but still low: one message covers both.
			if err := s.raise(ctx, "disk", "disk_low", "disk_low", "free", size(free), "limit", size(limit)); err != nil {
				return err
			}
			return s.clear(ctx, "disk", "disk_paused", "")
		}
		if err := s.clear(ctx, "disk", "disk_low", ""); err != nil {
			return err
		}
		return s.clear(ctx, "disk", "disk_paused", "disk_ok", "free", size(free))
	}
	if low {
		return s.raise(ctx, "disk", "disk_low", "disk_low", "free", size(free), "limit", size(limit))
	}
	// A tenth above the limit before it counts as over, so free space that
	// hovers around the limit is not reported again and again.
	if float64(free) >= float64(limit)*1.1 {
		return s.clear(ctx, "disk", "disk_low", "disk_ok", "free", size(free))
	}
	return nil
}

// freeSpaceFor measures the volume of a folder that may not exist yet.
func freeSpaceFor(path string) (uint64, error) {
	path = filepath.Clean(path)
	for {
		if _, err := os.Stat(path); err == nil {
			return diskFreeBytes(path)
		}
		parent := filepath.Dir(path)
		if parent == path {
			return 0, errors.New("the downloads folder is not reachable")
		}
		path = parent
	}
}

func (s *alertService) checkEngine(ctx context.Context) error {
	status, err := s.engineStatus(ctx)
	if err != nil {
		return err
	}
	config, err := s.app.config.Load(ctx)
	if err != nil {
		return err
	}
	names := map[string]string{}
	accounts, _ := config["accounts"].([]any)
	for _, raw := range accounts {
		if account, ok := raw.(map[string]any); ok {
			names[toString(account["id"])] = toString(account["name"])
		}
	}
	state, cause := toString(status["state"]), toString(status["error"])
	monitor, _ := config["monitor"].(map[string]any)
	if state == "error" && telegram.IsSignedOutText(cause) {
		if id := accountInError(cause); id != "" {
			s.signedOut[id] = true
		}
	} else if s.loginAt.IsZero() || s.now().Sub(s.loginAt) >= alertLoginEvery || len(s.signedOut) > 0 || s.accountReported() {
		answers := s.checkLogins(ctx)
		if len(answers) > 0 {
			s.loginAt = s.now()
		}
		for id, signedIn := range answers {
			if signedIn {
				delete(s.signedOut, id)
				if err := s.clear(ctx, "account", "account:"+id, "account_ok", "name", accountName(names, id)); err != nil {
					return err
				}
			} else {
				s.signedOut[id] = true
			}
		}
	}
	// An account removed from the app has nothing left to sign in to.
	if present, err := s.savedIDs(); err == nil {
		for id := range s.signedOut {
			if !present[id] {
				delete(s.signedOut, id)
			}
		}
		for _, key := range s.reported("account:") {
			if present[strings.TrimPrefix(key, "account:")] {
				continue
			}
			// It stopped every account, so the good news is that the rest
			// (or its replacement) runs again.
			template := "monitor_ok"
			if monitor["autoStart"] != true {
				template = ""
			} else if state != "running" {
				continue
			}
			if err := s.clear(ctx, "account", key, template); err != nil {
				return err
			}
		}
	}
	for id := range s.signedOut {
		if err := s.raise(ctx, "account", "account:"+id, "account", "name", accountName(names, id)); err != nil {
			return err
		}
	}

	switch {
	case state == "running":
		s.downSince = time.Time{}
		return s.clear(ctx, "monitor", "monitor", "monitor_ok")
	case monitor["autoStart"] != true:
		s.downSince = time.Time{} // switched off on purpose
		return s.clear(ctx, "monitor", "monitor", "")
	case state != "error" && state != "stopped":
		return nil // starting: neither up nor down
	case s.downSince.IsZero():
		s.downSince = s.now()
	case len(s.signedOut) > 0 && s.accountReported(): // the account alert says it already
	case s.now().Sub(s.downSince) >= alertMonitorAfter:
		return s.raise(ctx, "monitor", "monitor", "monitor", "minutes", strconv.Itoa(int(alertMonitorAfter/time.Minute)), "error", truncateRunes(cause, 300))
	}
	return nil
}

func (s *alertService) reported(prefix string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var keys []string
	for key := range s.state.Active {
		if strings.HasPrefix(key, prefix) {
			keys = append(keys, key)
		}
	}
	return keys
}

func (s *alertService) accountReported() bool { return len(s.reported("account:")) > 0 }

func accountName(names map[string]string, id string) string {
	if names[id] != "" {
		return names[id]
	}
	return id
}

// accountInError reads the ID out of the engine's "account <id>: …" errors.
func accountInError(message string) string {
	rest, ok := strings.CutPrefix(message, "account ")
	if !ok {
		return ""
	}
	id, _, ok := strings.Cut(rest, ":")
	id, _, _ = strings.Cut(id, " ") // "account <id> observation: …"
	if !ok {
		return ""
	}
	return id
}

// checkBackups reports files whose backup was given up, grouped by
// destination and at most every six hours for each.
func (s *alertService) checkBackups(ctx context.Context) error {
	s.mu.Lock()
	wants, since := s.wantsLocked("backup"), s.state.BackupSince
	seen := map[string]int64{}
	for id, at := range s.state.BackupSeen {
		seen[id] = at
	}
	s.mu.Unlock()
	if !wants {
		return nil
	}
	rows, err := s.app.db.Reader.QueryContext(ctx, `SELECT id,name FROM backup_destinations WHERE enabled=1 ORDER BY id`)
	if err != nil {
		return err
	}
	type destination struct{ id, name string }
	var destinations []destination
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return err
		}
		destinations = append(destinations, destination{strconv.FormatInt(id, 10), name})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	now := s.now()
	for _, d := range destinations {
		from := max(seen[d.id], since)
		if seen[d.id] > 0 && now.Sub(time.UnixMilli(seen[d.id])) < alertBackupEvery {
			continue
		}
		var count int64
		var message sql.NullString
		err := s.app.db.Reader.QueryRowContext(ctx, `SELECT COUNT(*),(SELECT error FROM backup_jobs WHERE destination_id=?1 AND status='failed' AND finished_at>?2 ORDER BY finished_at DESC LIMIT 1)
			FROM backup_jobs WHERE destination_id=?1 AND status='failed' AND finished_at>?2`, d.id, from).Scan(&count, &message)
		if err != nil {
			return err
		}
		if count == 0 {
			continue
		}
		s.mu.Lock()
		s.state.BackupSeen[d.id] = now.UnixMilli()
		s.tellLocked(ctx, "backup", "backup", false, func(lang string) string {
			return alertText(lang, "backup", "count", strconv.FormatInt(count, 10), "name", d.name, "error", truncateRunes(message.String, 300))
		})
		err = s.saveLocked(ctx)
		s.mu.Unlock()
		if err != nil {
			return err
		}
	}
	return nil
}

// lastDue is the latest moment the summary time was reached, and the date it
// belongs to. Shortly after midnight that is yesterday's late-evening time.
func lastDue(now time.Time, at string) (time.Time, string) {
	clock, _ := time.Parse("15:04", at) // checked when it was saved
	for back := 0; ; back++ {
		date := time.Date(now.Year(), now.Month(), now.Day()-back, 0, 0, 0, 0, time.UTC)
		due := time.Date(date.Year(), date.Month(), date.Day(), clock.Hour(), clock.Minute(), 0, 0, now.Location())
		if !due.After(now) {
			return due, date.Format(time.DateOnly)
		}
	}
}

// restartDailyLocked makes the next time the summary time comes round the
// next summary: after connecting, and when the time was changed.
func (s *alertService) restartDailyLocked() {
	location, err := time.LoadLocation(s.state.Timezone)
	if err != nil {
		location = time.UTC
	}
	_, s.state.LastDaily = lastDue(s.now().In(location), s.state.DailyTime)
	for chat, digest := range s.state.Digests {
		digest.Day = s.state.LastDaily
		s.state.Digests[chat] = digest
	}
}

func (s *alertService) checkDaily(ctx context.Context) error {
	s.mu.Lock()
	wants, at, zone, last := s.wantsLocked("daily"), s.state.DailyTime, s.state.Timezone, s.state.LastDaily
	s.mu.Unlock()
	if !wants {
		return nil
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		location = time.UTC
	}
	now := s.now().In(location)
	due, day := lastDue(now, at)
	if now.Sub(due) >= alertDailyLate || last >= day {
		return nil
	}
	texts := map[string]string{}
	for lang := range alertTexts {
		if texts[lang], err = s.dailyText(ctx, lang, now); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.LastDaily = day
	s.tellLocked(ctx, "daily", "daily", false, func(lang string) string { return texts[lang] })
	return s.saveLocked(ctx)
}

func (s *alertService) dailyText(ctx context.Context, lang string, now time.Time) (string, error) {
	from := now.Add(-24 * time.Hour).UnixMilli()
	// Attempts from before 3.26.0 only know when they started.
	const finishedAt = `CASE WHEN downloaded_at>0 THEN downloaded_at ELSE created_at END`
	db := s.app.db.Reader
	var files, bytes, failed, waiting, backups int64
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(file_size),0) FROM tgdl_processing_attempts WHERE `+finishedAt+`>=? AND outcome='downloaded'`, from).Scan(&files, &bytes); err != nil {
		return "", err
	}
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(SUM(status='failed' AND updated_at>=?),0),COALESCE(SUM(status='pending'),0) FROM tgdl_work`, from).Scan(&failed, &waiting); err != nil {
		return "", err
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM backup_jobs WHERE status='failed' AND finished_at>=?`, from).Scan(&backups); err != nil {
		return "", err
	}
	n := func(v int64) string { return strconv.FormatInt(v, 10) }
	lines := []string{alertText(lang, "daily", "date", now.Format(time.DateOnly)), ""}
	if files == 0 {
		lines = append(lines, alertText(lang, "daily_none"))
	} else {
		lines = append(lines, alertText(lang, "daily_files", "count", n(files), "size", formatBytes(bytes)))
		rows, err := db.QueryContext(ctx, `SELECT MAX(group_name),COUNT(*) AS n FROM tgdl_processing_attempts WHERE `+finishedAt+`>=? AND outcome='downloaded' GROUP BY group_id ORDER BY n DESC,group_id LIMIT 5`, from)
		if err != nil {
			return "", err
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			var count int64
			if err := rows.Scan(&name, &count); err != nil {
				return "", err
			}
			lines = append(lines, alertText(lang, "daily_chat", "name", truncateRunes(name, 60), "count", n(count)))
		}
		if err := rows.Err(); err != nil {
			return "", err
		}
		lines = append(lines, "")
	}
	for _, item := range []struct {
		key   string
		count int64
	}{{"daily_failed", failed}, {"daily_backup", backups}, {"daily_waiting", waiting}} {
		if item.count > 0 {
			lines = append(lines, alertText(lang, item.key, "count", n(item.count)))
		}
	}
	if free, err := freeSpaceFor(s.app.downloadsDir); err == nil {
		lines = append(lines, alertText(lang, "daily_free", "free", formatBytes(int64(min(free, 1<<62)))))
	}
	if count, years, err := s.app.memoriesCount(ctx, now); err != nil {
		return "", err
	} else if count > 0 {
		lines = append(lines, alertText(lang, "daily_memories", "count", n(count), "years", n(years)))
	}
	return strings.Join(lines, "\n"), nil
}

// ---- delivery -----------------------------------------------------------

func (s *alertService) client(ctx context.Context, token string) (botapi.Client, error) {
	return s.clientFor(ctx, token, 25*time.Second)
}

func (s *alertService) clientFor(ctx context.Context, token string, timeout time.Duration) (botapi.Client, error) {
	config, err := s.app.config.Load(ctx)
	if err != nil {
		return botapi.Client{}, err
	}
	proxy, err := telegram.ParseProxy(config["proxy"])
	if err != nil {
		return botapi.Client{}, err
	}
	client, err := telegram.ProxyHTTPClient(proxy, timeout)
	if err != nil {
		return botapi.Client{}, err
	}
	return botapi.Client{HTTP: client, Base: s.base, Token: token}, nil
}

func (s *alertService) sealToken(ctx context.Context, token string) (string, error) {
	secret, err := s.app.shareSecret(ctx)
	if err != nil {
		return "", err
	}
	blob, err := backup.SealSecret(map[string]any{"token": token}, secret)
	return base64.StdEncoding.EncodeToString(blob), err
}

func (s *alertService) openToken(ctx context.Context, sealed string) (string, error) {
	secret, err := s.app.shareSecret(ctx)
	if err != nil {
		return "", err
	}
	blob, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return "", err
	}
	value, err := backup.OpenSecret(blob, secret)
	if err != nil {
		return "", err
	}
	token, _ := value["token"].(string)
	return token, nil
}

// send delivers one text to the linked chat now.
func (s *alertService) send(ctx context.Context, text string) error {
	return s.sendWith(ctx, func(client botapi.Client, chat int64) error { return client.Send(ctx, chat, text) })
}

func (s *alertService) sendWith(ctx context.Context, send func(botapi.Client, int64) error) error {
	s.mu.Lock()
	sealed, chat := s.state.Token, s.state.ChatID
	s.mu.Unlock()
	if sealed == "" || chat == 0 {
		return errors.New("no bot is connected")
	}
	token, err := s.openToken(ctx, sealed)
	if err != nil {
		return err
	}
	client, err := s.client(ctx, token)
	if err != nil {
		return err
	}
	err = send(client, chat)
	var answer *botapi.Error
	if errors.As(err, &answer) && answer.MigrateTo != 0 {
		// The group became a supergroup and has a new ID.
		s.mu.Lock()
		if s.state.ChatID == chat {
			s.state.ChatID = answer.MigrateTo
			_ = s.saveLocked(ctx)
		}
		s.mu.Unlock()
		err = send(client, answer.MigrateTo)
	}
	return err
}

// deliver sends the outbox in order and stops at the first failure.
func (s *alertService) deliver(ctx context.Context) {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	for ctx.Err() == nil {
		now := s.now()
		s.mu.Lock()
		kept := s.state.Outbox[:0]
		for _, message := range s.state.Outbox {
			if now.Sub(time.UnixMilli(message.Created)) < alertKeepFor {
				kept = append(kept, message)
			}
		}
		s.state.Outbox = kept
		if !s.state.linked() || len(kept) == 0 || kept[0].Next > now.UnixMilli() {
			s.mu.Unlock()
			return
		}
		message, token := kept[0], s.state.Token
		s.mu.Unlock()

		err := s.send(ctx, message.Text)
		if ctx.Err() != nil {
			return
		}
		s.mu.Lock()
		// Unlinked, relinked or trimmed meanwhile: that outbox is gone.
		if s.state.Token != token || len(s.state.Outbox) == 0 || s.state.Outbox[0].Text != message.Text || s.state.Outbox[0].Created != message.Created {
			s.mu.Unlock()
			continue
		}
		if err == nil {
			s.state.Outbox = slices.Delete(s.state.Outbox, 0, 1)
			s.state.LastSentAt, s.state.LastError = s.now().UnixMilli(), ""
		} else {
			first := &s.state.Outbox[0]
			first.Attempts++
			delay := min(time.Minute<<min(first.Attempts-1, 6), time.Hour)
			var answer *botapi.Error
			if errors.As(err, &answer) && answer.RetryAfter > delay {
				delay = answer.RetryAfter
			}
			first.Next = s.now().Add(delay).UnixMilli()
			if s.state.LastError != err.Error() {
				s.logf("message not delivered: %v", err)
			}
			s.state.LastError = err.Error()
		}
		saveErr := s.saveLocked(ctx)
		s.mu.Unlock()
		if err != nil {
			return
		}
		if saveErr != nil {
			s.logf("save failed: %v", saveErr)
			return
		}
	}
}
