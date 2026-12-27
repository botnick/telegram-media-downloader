package app

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/backup"
	"github.com/botnick/telegram-media-downloader/core-service/internal/version"
)

// Hooks tell other programs about new files and problems: a Discord channel,
// an ntfy topic, a Jellyfin library, or anything that takes JSON (Home
// Assistant, n8n, a script). Each target remembers the last file it was told
// about, so nothing is lost or told twice across a restart or an outage.

const (
	hooksKey      = "webhooks"
	hooksMax      = 20
	hookEvery     = 5 * time.Second
	hookQuiet     = 8 * time.Second // files that arrive together are told together
	hookLongest   = time.Minute     // but never wait longer than this
	hookScanQuiet = 30 * time.Second
	hookScanMost  = 10 * time.Minute
	hookPage      = 100 // files in one JSON message
	hookPictures  = 4
	hookTimeout   = 30 * time.Second
)

var (
	hookKinds  = []string{"discord", "ntfy", "jellyfin", "json"}
	hookEvents = []string{"files", "problems", "daily", "gone", "unsent", "automation"}
)

type hookMessage struct {
	Event   string `json:"event"`
	Text    string `json:"text"`
	Over    bool   `json:"over,omitempty"`
	Created int64  `json:"created"`
}

type hookTarget struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Kind     string          `json:"kind"`
	Secret   string          `json:"secret"` // sealed hookAddress
	Host     string          `json:"host"`   // what the dashboard shows of the address
	HasKey   bool            `json:"hasKey"`
	Enabled  bool            `json:"enabled"`
	Events   map[string]bool `json:"events"`
	Chats    []string        `json:"chats"` // new files of these chats only; empty = all
	Pictures bool            `json:"pictures"`
	Lang     string          `json:"lang"`

	Cursor   int64         `json:"cursor"` // the last file it was told about
	Outbox   []hookMessage `json:"outbox"`
	Next     int64         `json:"next"`
	Attempts int           `json:"attempts"`
	LastSent int64         `json:"lastSent"`
	LastErr  string        `json:"lastError"`

	seen           int64 // newest file of the current burst
	first, changed time.Time
}

type hookAddress struct {
	URL   string `json:"url"`
	Token string `json:"token"` // access token, API key or signing key
}

func (t *hookTarget) wants(event string) bool { return t.Enabled && t.Events[event] }

type hookService struct {
	app *App

	// The alerts call in here while they hold their own lock, so nothing here
	// may call them while mu is held.
	mu      sync.Mutex
	targets []*hookTarget

	wake   chan struct{}
	now    func() time.Time
	client *http.Client
}

func newHookService(a *App) *hookService {
	return &hookService{app: a, wake: make(chan struct{}, 1), now: time.Now, client: &http.Client{
		Timeout: hookTimeout,
		// A redirect would carry the message, and its secrets, elsewhere.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (s *hookService) load(ctx context.Context) error {
	var raw string
	err := s.app.db.Reader.QueryRowContext(ctx, `SELECT value FROM kv WHERE key=?`, hooksKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var targets []*hookTarget
	if err := json.Unmarshal([]byte(raw), &targets); err != nil {
		return fmt.Errorf("read webhooks: %w", err)
	}
	for _, t := range targets {
		// Saved before there were automations, which ask for it one by one.
		if _, set := t.Events["automation"]; !set && t.Events != nil {
			t.Events["automation"] = t.Kind != "jellyfin"
		}
	}
	s.mu.Lock()
	s.targets = targets
	s.mu.Unlock()
	return nil
}

func (s *hookService) saveLocked(ctx context.Context) error {
	raw, err := json.Marshal(s.targets)
	if err != nil {
		return err
	}
	_, err = s.app.db.Writer.ExecContext(ctx, `INSERT INTO kv(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, hooksKey, string(raw), s.now().UnixMilli())
	return err
}

func (s *hookService) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func hookEventOf(alert string) string {
	if alert == "daily" || alert == "gone" || alert == "unsent" || alert == "automation" {
		return alert
	}
	return "problems"
}

// wants says whether any target takes an alert (disk, account, daily, …).
func (s *hookService) wants(alert string) bool {
	event := hookEventOf(alert)
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.targets, func(t *hookTarget) bool { return t.wants(event) })
}

// tell queues an alert; text gives it in a language.
func (s *hookService) tell(ctx context.Context, alert, name string, over bool, text func(lang string) string) error {
	event := hookEventOf(alert)
	s.mu.Lock()
	defer s.mu.Unlock()
	told := false
	for _, t := range s.targets {
		if !t.wants(event) || t.Kind == "jellyfin" {
			continue
		}
		t.Outbox = append(t.Outbox, hookMessage{Event: name, Text: truncateRunes(text(t.Lang), 3500), Over: over, Created: s.now().UnixMilli()})
		if extra := len(t.Outbox) - alertOutboxMax; extra > 0 {
			t.Outbox = slices.Delete(t.Outbox, 0, extra)
		}
		told = true
	}
	if !told {
		return nil
	}
	s.poke()
	return s.saveLocked(ctx)
}

func (s *hookService) run(ctx context.Context) {
	ticker := time.NewTicker(hookEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.wake:
		}
		s.mu.Lock()
		var ids []string
		for _, t := range s.targets {
			if t.Enabled {
				ids = append(ids, t.ID)
			}
		}
		s.mu.Unlock()
		// One slow or dead target does not hold up the others.
		var group sync.WaitGroup
		for _, id := range ids {
			group.Go(func() { s.deliver(ctx, id) })
		}
		group.Wait()
	}
}

func (s *hookService) find(id string) *hookTarget {
	for _, t := range s.targets {
		if t.ID == id {
			return t
		}
	}
	return nil
}

type hookFile struct {
	ID       int64      `json:"id"`
	Name     string     `json:"name"`
	Type     string     `json:"type"`
	Size     int64      `json:"size"`
	Path     string     `json:"path,omitempty"` // inside the downloads folder
	Caption  string     `json:"caption,omitempty"`
	Message  int64      `json:"messageId"`
	PostedAt *time.Time `json:"postedAt,omitempty"`
	Chat     struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"chat"`
	stored string
}

type hookNews struct {
	files []hookFile // the first hookPage
	count int64
	size  int64
	last  int64 // the cursor once these are told
	chats []hookChat
}

type hookChat struct {
	name  string
	count int64
}

// news reads what a target was not told yet. Entries made by a scan of the
// folder have no post and are not news.
func (s *hookService) news(ctx context.Context, t hookTarget) (hookNews, error) {
	var n hookNews
	chats, _ := json.Marshal(t.Chats)
	where := `id>? AND id<=? AND message_id>0 AND (?='null' OR ?='[]' OR group_id IN (SELECT value FROM json_each(?)))`
	db := s.app.db.Reader
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0) FROM downloads`).Scan(&n.last); err != nil || n.last <= t.Cursor {
		return n, err
	}
	limit := string(chats)
	args := []any{t.Cursor, n.last, limit, limit, limit}
	if t.Kind == "json" {
		// Every file is listed, so a long list goes out in pages.
		var end sql.NullInt64
		if err := db.QueryRowContext(ctx, `SELECT MAX(id) FROM (SELECT id FROM downloads WHERE `+where+` ORDER BY id LIMIT `+strconv.Itoa(hookPage+1)+`)`, args...).Scan(&end); err != nil {
			return n, err
		}
		var count int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT 1 FROM downloads WHERE `+where+` LIMIT `+strconv.Itoa(hookPage+1)+`)`, args...).Scan(&count); err != nil {
			return n, err
		}
		if count > hookPage {
			n.last = end.Int64 - 1
			args[1] = n.last
		}
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(file_size),0) FROM downloads WHERE `+where, args...).Scan(&n.count, &n.size); err != nil || n.count == 0 {
		return n, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id,COALESCE(file_name,''),COALESCE(file_type,''),COALESCE(file_size,0),COALESCE(file_path,''),COALESCE(caption,''),message_id,COALESCE(posted_at,0),group_id,COALESCE(NULLIF(group_name,''),group_id)
		FROM downloads WHERE `+where+` ORDER BY id LIMIT `+strconv.Itoa(hookPage), args...)
	if err != nil {
		return n, err
	}
	defer rows.Close()
	for rows.Next() {
		var f hookFile
		var posted int64
		if err := rows.Scan(&f.ID, &f.Name, &f.Type, &f.Size, &f.stored, &f.Caption, &f.Message, &posted, &f.Chat.ID, &f.Chat.Name); err != nil {
			return n, err
		}
		f.Path = strings.ReplaceAll(f.stored, "\\", "/")
		if posted > 0 {
			at := time.Unix(posted, 0).UTC()
			f.PostedAt = &at
		}
		n.files = append(n.files, f)
	}
	if err := rows.Err(); err != nil {
		return n, err
	}
	groups, err := db.QueryContext(ctx, `SELECT COALESCE(NULLIF(MAX(group_name),''),group_id),COUNT(*) AS n FROM downloads WHERE `+where+` GROUP BY group_id ORDER BY n DESC,group_id LIMIT 6`, args...)
	if err != nil {
		return n, err
	}
	defer groups.Close()
	for groups.Next() {
		var c hookChat
		if err := groups.Scan(&c.name, &c.count); err != nil {
			return n, err
		}
		n.chats = append(n.chats, c)
	}
	return n, groups.Err()
}

// ripe waits until a burst of files is over.
func (s *hookService) ripe(id string, newest int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.find(id)
	if t == nil {
		return false
	}
	now := s.now()
	if newest <= t.Cursor {
		t.first = time.Time{}
		return false
	}
	quiet, most := hookQuiet, hookLongest
	if t.Kind == "jellyfin" {
		quiet, most = hookScanQuiet, hookScanMost
	}
	if t.first.IsZero() {
		t.first = now
	}
	if newest != t.seen {
		t.seen, t.changed = newest, now
	}
	return now.Sub(t.changed) >= quiet || now.Sub(t.first) >= most
}

// deliver sends a target what waits for it, in order, until something fails.
func (s *hookService) deliver(ctx context.Context, id string) {
	for ctx.Err() == nil {
		now := s.now()
		s.mu.Lock()
		t := s.find(id)
		if t == nil || !t.Enabled || t.Next > now.UnixMilli() {
			s.mu.Unlock()
			return
		}
		t.Outbox = slices.DeleteFunc(t.Outbox, func(m hookMessage) bool { return now.Sub(time.UnixMilli(m.Created)) >= alertKeepFor })
		target := *t
		var message *hookMessage
		if len(t.Outbox) > 0 {
			first := t.Outbox[0]
			message = &first
		}
		s.mu.Unlock()

		var news hookNews
		if message == nil {
			var newest int64
			if err := s.app.db.Reader.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0) FROM downloads`).Scan(&newest); err != nil {
				return
			}
			if !target.Events["files"] {
				s.skipTo(ctx, id, target.Secret, newest)
				return
			}
			if !s.ripe(id, newest) {
				return
			}
			var err error
			if news, err = s.news(ctx, target); err != nil {
				if ctx.Err() == nil {
					s.app.logf("webhook %s: %v", target.Name, err)
				}
				return
			}
			if news.count == 0 {
				s.skipTo(ctx, id, target.Secret, news.last)
				return
			}
		}
		address, err := s.open(ctx, target.Secret)
		if err == nil {
			if message != nil {
				err = s.send(ctx, target, address, message.Event, message.Text, message.Over, nil)
			} else {
				err = s.send(ctx, target, address, "files", filesText(target.Lang, news, target.Kind), false, &news)
			}
		}
		if ctx.Err() != nil {
			return
		}
		s.mu.Lock()
		// Removed or pointed elsewhere meanwhile: the answer is not about it.
		if t = s.find(id); t == nil || t.Secret != target.Secret {
			s.mu.Unlock()
			return
		}
		if err == nil {
			t.LastSent, t.LastErr, t.Attempts, t.Next = s.now().UnixMilli(), "", 0, 0
			if message == nil {
				t.Cursor, t.first = max(t.Cursor, news.last), time.Time{}
			} else if len(t.Outbox) > 0 && t.Outbox[0] == *message {
				t.Outbox = slices.Delete(t.Outbox, 0, 1)
			}
		} else {
			t.Attempts++
			delay := min(time.Minute<<min(t.Attempts-1, 6), time.Hour)
			var answer *hookAnswer
			if errors.As(err, &answer) && answer.retryAfter > 0 {
				delay = min(max(answer.retryAfter, time.Second), time.Hour)
			}
			t.Next = s.now().Add(delay).UnixMilli()
			if t.LastErr != err.Error() {
				s.app.logf("webhook %s: %v", t.Name, err)
			}
			t.LastErr = err.Error()
		}
		saveErr := s.saveLocked(ctx)
		s.mu.Unlock()
		if err != nil || saveErr != nil {
			return
		}
		if message == nil && target.Kind != "json" {
			return
		}
	}
}

// skipTo moves the cursor past files that are not for this target.
func (s *hookService) skipTo(ctx context.Context, id, secret string, last int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.find(id); t != nil && t.Secret == secret && last > t.Cursor {
		t.Cursor, t.first = last, time.Time{}
		_ = s.saveLocked(ctx)
	}
}

func filesText(lang string, n hookNews, kind string) string {
	clean := func(text string) string { return strings.Join(strings.Fields(text), " ") }
	if kind == "discord" {
		clean = func(text string) string { return discordPlain(strings.Join(strings.Fields(text), " ")) }
	}
	lines := []string{alertText(lang, "daily_files", "count", strconv.FormatInt(n.count, 10), "size", formatBytes(n.size))}
	if n.count <= 5 {
		for _, f := range n.files {
			what := f.Caption
			if strings.TrimSpace(what) == "" {
				what = f.Name
			}
			lines = append(lines, alertText(lang, "daily_chat", "name", clean(truncateRunes(f.Chat.Name, 60)), "count", clean(truncateRunes(what, 120))))
		}
		return strings.Join(lines, "\n")
	}
	for i, c := range n.chats {
		if i == 5 {
			lines = append(lines, "…")
			break
		}
		lines = append(lines, alertText(lang, "daily_chat", "name", clean(truncateRunes(c.name, 60)), "count", strconv.FormatInt(c.count, 10)))
	}
	return strings.Join(lines, "\n")
}

// discordPlain keeps names and captions from turning into formatting.
func discordPlain(text string) string {
	var b strings.Builder
	for _, r := range text {
		if strings.ContainsRune("\\*_~`|>[]()#-", r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// ---- sending ------------------------------------------------------------

// hookAnswer is a refusal by the other side.
type hookAnswer struct {
	status     int
	text       string
	retryAfter time.Duration
}

func (e *hookAnswer) Error() string {
	if e.text == "" {
		return fmt.Sprintf("answered %d %s", e.status, http.StatusText(e.status))
	}
	return fmt.Sprintf("answered %d: %s", e.status, e.text)
}

// calm events are no problem: no red bar, no high priority, no "over".
func calm(event string) bool {
	return slices.Contains([]string{"files", "daily", "gone", "unsent", "automation", "test"}, event)
}

// request builds what a target takes. news is set for new files.
func (s *hookService) request(ctx context.Context, t hookTarget, a hookAddress, event, text string, over bool, news *hookNews) (*http.Request, error) {
	u, err := url.Parse(a.URL)
	if err != nil {
		return nil, errors.New("the address is not valid")
	}
	post := func(to string, body []byte) (*http.Request, error) {
		r, err := http.NewRequestWithContext(ctx, http.MethodPost, to, bytes.NewReader(body))
		if err == nil {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("User-Agent", "telegram-media-downloader/"+version.AppVersion)
		}
		return r, err
	}
	switch t.Kind {
	case "discord":
		color := 0x2aabee
		if !calm(event) {
			color = 0xe5533d
			if over {
				color = 0x4fae4e
			}
		}
		body, _ := json.Marshal(map[string]any{
			"username": "Telegram Media Downloader", "allowed_mentions": map[string]any{"parse": []string{}},
			"embeds": []any{map[string]any{"description": text, "color": color}},
		})
		query := u.Query()
		query.Set("wait", "true")
		u.RawQuery = query.Encode()
		if news == nil || !t.Pictures {
			return post(u.String(), body)
		}
		pictures := s.pictures(ctx, news.files)
		if len(pictures) == 0 {
			return post(u.String(), body)
		}
		var form bytes.Buffer
		w := multipart.NewWriter(&form)
		_ = w.WriteField("payload_json", string(body))
		for i, picture := range pictures {
			part, err := w.CreatePart(textproto.MIMEHeader{
				"Content-Disposition": {fmt.Sprintf(`form-data; name="files[%d]"; filename="%d.webp"`, i, i+1)}, "Content-Type": {"image/webp"}})
			if err == nil {
				_, _ = part.Write(picture)
			}
		}
		_ = w.Close()
		r, err := post(u.String(), form.Bytes())
		if err == nil {
			r.Header.Set("Content-Type", w.FormDataContentType())
		}
		return r, err
	case "ntfy":
		// JSON goes to the address of the server, not of the topic.
		dir, topic := path.Split(strings.TrimRight(u.Path, "/"))
		u.Path, u.RawPath = dir, ""
		message := map[string]any{"topic": topic, "title": "Telegram Media Downloader", "message": text}
		if !calm(event) && !over {
			message["priority"] = 4
		}
		body, _ := json.Marshal(message)
		r, err := post(u.String(), body)
		if err == nil && a.Token != "" {
			r.Header.Set("Authorization", "Bearer "+a.Token)
		}
		return r, err
	case "jellyfin":
		method, to := http.MethodPost, "/Library/Refresh"
		if event == "test" {
			method, to = http.MethodGet, "/System/Info" // refused without a valid key
		}
		r, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(u.String(), "/")+to, nil)
		if err == nil {
			r.Header.Set("Authorization", `MediaBrowser Token="`+a.Token+`"`)
		}
		return r, err
	}
	message := map[string]any{"event": event, "text": text, "sentAt": s.now().UTC().Format(time.RFC3339), "version": version.AppVersion}
	if news != nil {
		message["count"], message["size"], message["files"] = news.count, news.size, news.files
	} else if !calm(event) {
		message["over"] = over
	}
	body, err := json.Marshal(message)
	if err != nil {
		return nil, err
	}
	r, err := post(u.String(), body)
	if err != nil {
		return nil, err
	}
	r.Header.Set("X-Tgdl-Event", event)
	if a.Token != "" {
		mac := hmac.New(sha256.New, []byte(a.Token))
		mac.Write(body)
		r.Header.Set("X-Tgdl-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	return r, nil
}

func (s *hookService) send(ctx context.Context, t hookTarget, a hookAddress, event, text string, over bool, news *hookNews) error {
	ctx, cancel := context.WithTimeout(ctx, 2*hookTimeout)
	defer cancel()
	r, err := s.request(ctx, t, a, event, text, over, news)
	if err == nil {
		var response *http.Response
		if response, err = s.client.Do(r); err == nil {
			defer response.Body.Close()
			return hookResult(response)
		}
	}
	// The error text names the address, which holds the secret of a webhook.
	var failed *url.Error
	if errors.As(err, &failed) {
		if failed.Timeout() {
			return errors.New("no answer in time")
		}
		return failed.Err
	}
	return err
}

func hookResult(r *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
	if r.StatusCode >= 200 && r.StatusCode < 300 {
		return nil
	}
	answer := &hookAnswer{status: r.StatusCode}
	if to := r.Header.Get("Location"); to != "" && r.StatusCode < 400 {
		answer.text = "redirected; use the address it leads to"
		return answer
	}
	var body struct {
		Message    string  `json:"message"`
		Error      any     `json:"error"`
		RetryAfter float64 `json:"retry_after"`
	}
	if json.Unmarshal(raw, &body) == nil {
		if answer.text = body.Message; answer.text == "" {
			answer.text, _ = body.Error.(string)
		}
		answer.retryAfter = time.Duration(body.RetryAfter * float64(time.Second))
	}
	if seconds, err := strconv.Atoi(r.Header.Get("Retry-After")); err == nil && answer.retryAfter == 0 {
		answer.retryAfter = time.Duration(seconds) * time.Second
	}
	answer.text = truncateRunes(strings.Join(strings.Fields(answer.text), " "), 200)
	return answer
}

// pictures are the small pictures of the first photos and videos.
func (s *hookService) pictures(ctx context.Context, files []hookFile) [][]byte {
	var out [][]byte
	for _, f := range files {
		if len(out) == hookPictures {
			break
		}
		if !thumbnailKind(f.Type) || f.stored == "" {
			continue
		}
		w := httptest.NewRecorder()
		s.app.mediaMu.RLock()
		s.app.serveThumb(w, contextRequest(ctx), f.ID, s.app.downloadsDir, f.stored, f.Type)
		s.app.mediaMu.RUnlock()
		if w.Code == http.StatusOK && w.Body.Len() > 0 {
			out = append(out, w.Body.Bytes())
		}
	}
	return out
}

func (s *hookService) seal(ctx context.Context, a hookAddress) (string, error) {
	secret, err := s.app.shareSecret(ctx)
	if err != nil {
		return "", err
	}
	blob, err := backup.SealSecret(map[string]any{"url": a.URL, "token": a.Token}, secret)
	return base64.StdEncoding.EncodeToString(blob), err
}

func (s *hookService) open(ctx context.Context, sealed string) (hookAddress, error) {
	secret, err := s.app.shareSecret(ctx)
	if err != nil {
		return hookAddress{}, err
	}
	blob, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return hookAddress{}, err
	}
	value, err := backup.OpenSecret(blob, secret)
	if err != nil {
		return hookAddress{}, err
	}
	address, _ := value["url"].(string)
	token, _ := value["token"].(string)
	return hookAddress{URL: address, Token: token}, nil
}
