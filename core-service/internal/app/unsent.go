package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
	"github.com/gotd/td/tg"
)

// Unsent messages: what somebody took back. While this is on, every message
// that arrives is remembered for some hours, small files included. The ones
// deleted on Telegram in that time are kept, all others are forgotten. It works
// for every chat of the accounts, added to the dashboard or not.
//
// Telegram does not say who deleted a message, only that it is gone. The
// account's own messages, messages that delete themselves (a timer) and
// view-once media are never remembered.

const (
	unsentKey      = "unsent"
	unsentDefault  = 48      // hours
	unsentMaxHours = 30 * 24 // Telegram lets people delete at any time
	unsentFileMax  = 20 << 20
	unsentRoom     = 2 << 30 // files waiting to be forgotten may use this much
	unsentWaiting  = 2000    // files to fetch
	unsentQuiet    = 2 * time.Second
	unsentSweep    = 5 * time.Minute
	unsentText     = 4096
)

// unsentPatience gives the download queue time to take a file first.
var unsentPatience = 5 * time.Second

type unsentSettings struct {
	Enabled  bool `json:"enabled"`
	Hours    int  `json:"hours"`
	Private  bool `json:"private"`
	Groups   bool `json:"groups"`
	Channels bool `json:"channels"`
	Files    bool `json:"files"`
}

func (s unsentSettings) problem() string {
	if s.Hours < 1 || s.Hours > unsentMaxHours {
		return fmt.Sprintf("hours must be 1 to %d", unsentMaxHours)
	}
	return ""
}

type unsentService struct {
	app      *App
	mu       sync.Mutex
	settings unsentSettings
	fetch    chan unsentFile
	kept     chan struct{}
	wake     chan struct{}
	used     int64             // bytes of files that may still be forgotten
	names    map[string]string // of people and chats, by ID
	listed   time.Time         // when the chat list was last read for names
}

type unsentFile struct {
	id      int64
	account string
	media   telegram.Attachment
	at      time.Time
}

func newUnsentService(a *App) *unsentService {
	s := &unsentService{app: a, settings: unsentSettings{Hours: unsentDefault, Private: true, Groups: true, Files: true},
		fetch: make(chan unsentFile, unsentWaiting), kept: make(chan struct{}, 1), wake: make(chan struct{}, 1), names: map[string]string{}}
	var raw string
	if a.db.Reader.QueryRow(`SELECT value FROM kv WHERE key=?`, unsentKey).Scan(&raw) == nil {
		saved := s.settings
		if json.Unmarshal([]byte(raw), &saved) == nil && saved.problem() == "" {
			s.settings = saved
		}
	}
	return s
}

func (s *unsentService) current() unsentSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings
}

func (s *unsentService) save(ctx context.Context, settings unsentSettings) error {
	raw, _ := json.Marshal(settings)
	if _, err := s.app.db.Writer.ExecContext(ctx, `INSERT INTO kv(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, unsentKey, string(raw), time.Now().UnixMilli()); err != nil {
		return err
	}
	s.mu.Lock()
	s.settings = settings
	s.mu.Unlock()
	poke(s.wake)
	return nil
}

func poke(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

func (s *unsentService) folder() string { return filepath.Join(s.app.dataDir, "unsent") }

// chatKind is private, groups or channels.
func chatKind(peer tg.PeerClass, updates tg.UpdatesClass) string {
	switch p := peer.(type) {
	case *tg.PeerUser:
		return "private"
	case *tg.PeerChannel:
		var chats []tg.ChatClass
		switch u := updates.(type) {
		case *tg.Updates:
			chats = u.Chats
		case *tg.UpdatesCombined:
			chats = u.Chats
		}
		for _, raw := range chats {
			if c, ok := raw.(*tg.Channel); ok && c.ID == p.ChannelID && c.Broadcast {
				return "channels"
			}
		}
	}
	return "groups"
}

// remember keeps a message that just arrived, or its new words after an edit.
func (s *unsentService) remember(ctx context.Context, account string, raw tg.MessageClass, updates tg.UpdatesClass) {
	settings := s.current()
	message, ok := raw.(*tg.Message)
	if !settings.Enabled || !ok || message.Out || message.TTLPeriod != 0 {
		return
	}
	kind := chatKind(message.PeerID, updates)
	if kind == "private" && !settings.Private || kind == "groups" && !settings.Groups || kind == "channels" && !settings.Channels {
		return
	}
	// An edit of an old message is not a new one.
	if time.Since(time.Unix(int64(message.Date), 0)) > time.Duration(settings.Hours)*time.Hour {
		return
	}
	if oneLook(message) {
		return
	}
	names := archiveNamesFromUpdates(updates)
	s.learn(names)
	row, ok := archiveRow(account, message, names)
	if !ok || row.text == "" && row.mediaKind == "" {
		return
	}
	_, chat := names.peer(message.PeerID)
	if row.senderName == "" {
		row.senderName = s.nameOf(row.senderID)
	}
	if chat == "" {
		chat = s.nameOf(row.groupID)
	}
	if row.channelID != 0 {
		account = "" // a channel's numbers are the same for every account
	}
	var id int64
	var fresh bool
	media, mediaErr := telegram.MessageAttachment(message)
	err := s.app.db.Writer.QueryRowContext(ctx, `INSERT INTO tgdl_unsent(account_id,group_id,channel_id,message_id,kind,chat_name,sender_id,sender_name,date,kept_at,text,entities,media_kind,media_name,mime,size,seconds)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(account_id,group_id,message_id) DO UPDATE SET
			before=CASE WHEN text<>excluded.text AND text<>'' THEN COALESCE(before,text) ELSE before END,
			text=excluded.text, entities=excluded.entities,
			chat_name=COALESCE(excluded.chat_name,chat_name), sender_name=COALESCE(excluded.sender_name,sender_name)
		RETURNING id, file IS NULL`,
		account, row.groupID, row.channelID, row.messageID, kind, nullText(chat), nullText(row.senderID), nullText(row.senderName), row.date, time.Now().UnixMilli(),
		truncateRunes(row.text, unsentText), nullText(row.entities), nullText(row.mediaKind), nullText(row.mediaName), nullText(media.Facts.Mime), media.Identity.Size, media.Facts.DurationMs/1000).Scan(&id, &fresh)
	if err != nil {
		if ctx.Err() == nil {
			s.app.logf("unsent messages: %v", err)
		}
		return
	}
	if mediaErr != nil || !fresh || !settings.Files || media.Identity.Size > unsentFileMax {
		return
	}
	select {
	case s.fetch <- unsentFile{id: id, account: row.accountID, media: media, at: time.Now()}:
	default: // too many at once: the words are there
	}
}

// learn remembers names: Telegram often sends a message without them when it
// told them before.
func (s *unsentService) learn(names archiveNames) {
	if len(names.users)+len(names.chats) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.names) > 20000 {
		clear(s.names)
	}
	for id, name := range names.users {
		s.names[strconv.FormatInt(id, 10)] = name
	}
	for id, name := range names.chats {
		s.names[strconv.FormatInt(-id, 10)] = name
		s.names[strconv.FormatInt(-1000000000000-id, 10)] = name
	}
}

func (s *unsentService) nameOf(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.names[id]
}

// fillNames looks up who and where for messages that came without names,
// from the chat list at most once an hour.
func (s *unsentService) fillNames(ctx context.Context) {
	missing := func() (ids []string) {
		rows, err := s.app.db.Reader.QueryContext(ctx, `SELECT group_id FROM tgdl_unsent WHERE deleted_at IS NOT NULL AND chat_name IS NULL UNION SELECT sender_id FROM tgdl_unsent WHERE deleted_at IS NOT NULL AND sender_name IS NULL AND sender_id IS NOT NULL`)
		if err != nil {
			return nil
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		return ids
	}
	fill := func(ids []string) (left int) {
		for _, id := range ids {
			name := s.nameOf(id)
			if name == "" {
				left++
				continue
			}
			_, _ = s.app.db.Writer.ExecContext(ctx, `UPDATE tgdl_unsent SET chat_name=CASE WHEN group_id=?1 THEN COALESCE(chat_name,?2) ELSE chat_name END, sender_name=CASE WHEN sender_id=?1 THEN COALESCE(sender_name,?2) ELSE sender_name END
				WHERE deleted_at IS NOT NULL AND (group_id=?1 AND chat_name IS NULL OR sender_id=?1 AND sender_name IS NULL)`, id, name)
		}
		return left
	}
	if fill(missing()) == 0 || time.Since(s.listed) < time.Hour {
		return
	}
	s.listed = time.Now()
	limited, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	dialogs, _, err := s.app.browseDialogs(limited)
	if err != nil {
		return
	}
	s.mu.Lock()
	for _, d := range dialogs {
		if d.Name != "" {
			s.names[d.ID] = d.Name
		}
	}
	s.mu.Unlock()
	fill(missing())
}

// oneLook: the sender lets people see this once, or for some seconds.
func oneLook(m *tg.Message) bool {
	switch media := m.Media.(type) {
	case *tg.MessageMediaPhoto:
		return media.TTLSeconds != 0
	case *tg.MessageMediaDocument:
		return media.TTLSeconds != 0
	}
	return false
}

// deleted keeps the messages Telegram says are gone.
func (s *unsentService) deleted(ctx context.Context, account string, channel int64, ids []int) {
	raw, err := json.Marshal(ids)
	if err != nil || len(ids) == 0 {
		return
	}
	if channel != 0 {
		account = ""
	}
	result, err := s.app.db.Writer.ExecContext(ctx, `UPDATE tgdl_unsent SET deleted_at=? WHERE deleted_at IS NULL AND account_id=? AND channel_id=? AND message_id IN (SELECT value FROM json_each(?))`,
		time.Now().UnixMilli(), account, channel, string(raw))
	if err != nil {
		if ctx.Err() == nil {
			s.app.logf("unsent messages: %v", err)
		}
		return
	}
	if n, _ := result.RowsAffected(); n > 0 {
		poke(s.kept)
	}
}

func (s *unsentService) run(ctx context.Context) {
	s.tidy(ctx)
	var group sync.WaitGroup
	defer group.Wait()
	group.Go(func() { s.fetchFiles(ctx) })
	timer := time.NewTimer(unsentSweep)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.kept:
			// Several are often taken back together.
			select {
			case <-ctx.Done():
				return
			case <-time.After(unsentQuiet):
			}
			s.fillNames(ctx)
			s.app.hub.Broadcast(ws.Event{Type: "unsent", Flat: true, Payload: map[string]any{}})
			if err := s.app.alerts.checkUnsent(ctx); err != nil && ctx.Err() == nil {
				s.app.logf("unsent messages: %v", err)
			}
			s.app.alerts.poke()
			continue
		case <-s.wake:
		case <-timer.C:
		}
		if err := s.sweep(ctx, time.Now()); err != nil && ctx.Err() == nil {
			s.app.logf("unsent messages: %v", err)
		}
		timer.Reset(unsentSweep)
	}
}

// sweep forgets what nobody took back in time; everything still waiting when
// this is switched off.
func (s *unsentService) sweep(ctx context.Context, now time.Time) error {
	settings := s.current()
	before := now.Add(-time.Duration(settings.Hours) * time.Hour).UnixMilli()
	if !settings.Enabled {
		before = now.UnixMilli() + 1
	}
	for ctx.Err() == nil {
		n, err := s.drop(ctx, `deleted_at IS NULL AND kept_at<?`, before)
		if err != nil {
			return err
		}
		if n < 500 {
			break
		}
	}
	var used int64
	if err := s.app.db.Reader.QueryRowContext(ctx, `SELECT COALESCE(SUM(size),0) FROM tgdl_unsent WHERE deleted_at IS NULL AND file IS NOT NULL`).Scan(&used); err != nil {
		return err
	}
	s.mu.Lock()
	s.used = used
	s.mu.Unlock()
	return nil
}

// drop deletes up to 500 rows with their files.
func (s *unsentService) drop(ctx context.Context, where string, args ...any) (int, error) {
	rows, err := s.app.db.Writer.QueryContext(ctx, `DELETE FROM tgdl_unsent WHERE id IN (SELECT id FROM tgdl_unsent WHERE `+where+` ORDER BY id LIMIT 500) RETURNING COALESCE(file,'')`, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	var files []string
	for rows.Next() {
		var file string
		if err := rows.Scan(&file); err != nil {
			return n, err
		}
		n++
		if file != "" {
			files = append(files, file)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return n, err
	}
	for _, file := range files {
		_ = os.Remove(filepath.Join(s.folder(), filepath.Base(file)))
	}
	return n, nil
}

// tidy removes files no message has any more (a crash between the two).
func (s *unsentService) tidy(ctx context.Context) {
	list, err := os.ReadDir(s.folder())
	if err != nil {
		return
	}
	for _, entry := range list {
		var known bool
		if s.app.db.Reader.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tgdl_unsent WHERE file=?)`, entry.Name()).Scan(&known) != nil {
			return
		}
		if !known {
			_ = os.Remove(filepath.Join(s.folder(), entry.Name()))
		}
	}
}

func (s *unsentService) fetchFiles(ctx context.Context) {
	for {
		var file unsentFile
		select {
		case <-ctx.Done():
			return
		case file = <-s.fetch:
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(file.at.Add(unsentPatience))):
		}
		if !s.current().Enabled {
			continue
		}
		if err := s.fetchFile(ctx, file); err != nil && ctx.Err() == nil {
			s.app.logf("unsent messages: file of message %d: %v", file.media.MessageID, err)
		}
	}
}

func (s *unsentService) fetchFile(ctx context.Context, file unsentFile) error {
	// The library has it, or is about to.
	var ours bool
	if err := s.app.db.Reader.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM downloads WHERE group_id=?1 AND message_id=?2) OR EXISTS(SELECT 1 FROM tgdl_work WHERE group_id=?1 AND message_id=?2 AND status IN ('pending','processing'))`,
		file.media.GroupID, file.media.MessageID).Scan(&ours); err != nil || ours {
		return err
	}
	s.mu.Lock()
	full := s.used+file.media.Identity.Size > unsentRoom
	s.mu.Unlock()
	if full {
		return nil
	}
	session, err := s.app.monitor.OpenHistory(ctx, file.account)
	if err != nil {
		return err
	}
	defer session.Close()
	if err := os.MkdirAll(s.folder(), 0o700); err != nil {
		return err
	}
	name := strconv.FormatInt(file.id, 10) + safeExtension(file.media.Name)
	path := filepath.Join(s.folder(), name)
	out, err := os.OpenFile(path+".part", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	err = errors.Join(session.Fetch(ctx, file.media, &cappedWriter{out, unsentFileMax}), out.Close())
	if err == nil {
		err = os.Rename(path+".part", path)
	}
	if err != nil {
		_ = os.Remove(path + ".part")
		return err
	}
	result, err := s.app.db.Writer.ExecContext(ctx, `UPDATE tgdl_unsent SET file=? WHERE id=?`, name, file.id)
	if n := int64(0); err == nil {
		if n, err = result.RowsAffected(); err == nil && n == 1 {
			s.mu.Lock()
			s.used += file.media.Identity.Size
			s.mu.Unlock()
			return nil
		}
	}
	_ = os.Remove(path) // forgotten meanwhile
	return err
}

type cappedWriter struct {
	w    io.Writer
	left int64
}

func (c *cappedWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > c.left {
		return 0, errors.New("the file is larger than Telegram said")
	}
	c.left -= int64(len(p))
	return c.w.Write(p)
}

func safeExtension(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if len(ext) < 2 || len(ext) > 9 || strings.ContainsFunc(ext[1:], func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') }) {
		return ".bin"
	}
	return ext
}

// checkUnsent tells who took back what, through the bot and webhooks.
func (s *alertService) checkUnsent(ctx context.Context) error {
	s.mu.Lock()
	wants, since := s.wantsLocked("unsent"), s.state.UnsentSeen
	s.mu.Unlock()
	now := s.now().UnixMilli()
	if !wants || since == 0 {
		// From the moment it is switched on.
		s.mu.Lock()
		defer s.mu.Unlock()
		if !wants && since == 0 {
			return nil
		}
		s.state.UnsentSeen = 0
		if wants {
			s.state.UnsentSeen = now
		}
		return s.saveLocked(ctx)
	}
	rows, err := s.app.db.Reader.QueryContext(ctx, `SELECT kind,COALESCE(chat_name,group_id),COALESCE(sender_name,''),text,COALESCE(media_kind,''),deleted_at FROM tgdl_unsent WHERE deleted_at>? ORDER BY deleted_at,id`, since)
	if err != nil {
		return err
	}
	defer rows.Close()
	type unsent struct{ kind, chat, sender, text, media string }
	var list []unsent
	last := since
	count := 0
	for rows.Next() {
		var u unsent
		var at int64
		if err := rows.Scan(&u.kind, &u.chat, &u.sender, &u.text, &u.media, &at); err != nil {
			return err
		}
		last = max(last, at)
		if count++; len(list) < 10 {
			list = append(list, u)
		}
	}
	if err := rows.Err(); err != nil || count == 0 {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.UnsentSeen = last
	s.tellLocked(ctx, "unsent", "unsent", false, func(lang string) string {
		var lines []string
		for _, u := range list {
			who := u.sender
			if who == "" {
				who = u.chat
			} else if u.kind != "private" && u.chat != "" && u.chat != u.sender {
				who += " · " + truncateRunes(u.chat, 40)
			}
			what := truncateRunes(u.text, 300)
			if u.media != "" {
				what = strings.TrimSpace("[" + alertText(lang, "unsent_file") + "] " + what)
			}
			lines = append(lines, "🗑 "+truncateRunes(who, 80)+"\n"+what)
		}
		if count > len(list) {
			lines = append(lines, alertText(lang, "unsent_more", "count", strconv.Itoa(count-len(list))))
		}
		return alertText(lang, "unsent") + "\n\n" + strings.Join(lines, "\n\n")
	})
	return s.saveLocked(ctx)
}
