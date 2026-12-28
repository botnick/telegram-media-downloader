package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
)

// Automations: what happens by itself with files that match, at once or some
// days after they were downloaded. Each automation handles a file once
// (tgdl_automation_files). What a file says is part of the match, so one
// whose speech or picture text is read later is found when that is there.

const (
	automationsMost  = 50
	automationWords  = 30
	automationChunk  = 200
	automationDays   = 3650
	automationsEvery = 10 * time.Minute
)

// automationQuiet lets files that arrive together be told together.
var automationQuiet = 5 * time.Second

type automationWhen struct {
	Chats    []string `json:"chats"`
	Types    []string `json:"types"` // photo, video, audio, document
	Words    []string `json:"words"` // one of them is enough
	NotWords []string `json:"notWords"`
	MinSize  int64    `json:"minSize"`
	MaxSize  int64    `json:"maxSize"`
	People   []string `json:"people"` // names; one of them is enough
	Shows    string   `json:"shows"`  // what the picture shows, in words
	Alike    string   `json:"alike"`  // how sure: less, more, or as usual

	Kinds []string `json:"kinds,omitempty"` // Types while stored, see spec
}

type automationDo struct {
	Album   int64  `json:"album"`
	Pin     bool   `json:"pin"`
	Forward string `json:"forward"`
	Tell    bool   `json:"tell"`
	Trash   bool   `json:"trash"`
}

type automation struct {
	ID       int64          `json:"id"`
	Name     string         `json:"name"`
	Enabled  bool           `json:"enabled"`
	When     automationWhen `json:"when"`
	Do       automationDo   `json:"do"`
	Days     int            `json:"days"`     // to wait after the download
	Existing bool           `json:"existing"` // also what was here before it

	since int64   // files up to this id came before it
	who   []int64 // the people of these names now (look)
	shown []int64 // the files that show it (look)
}

type automationService struct {
	app  *App
	mu   sync.Mutex // one part of the work, or one change of the settings
	wake chan struct{}

	sights automationSights
}

func newAutomationService(a *App) *automationService {
	return &automationService{app: a, wake: make(chan struct{}, 1)}
}

func (r *automation) clean() string {
	r.When.Kinds = nil
	r.Name = strings.Join(strings.Fields(r.Name), " ")
	if r.Name == "" || utf8.RuneCountInString(r.Name) > 60 {
		return "name must have 1 to 60 characters"
	}
	if r.Days < 0 || r.Days > automationDays {
		return fmt.Sprintf("days must be 0 to %d", automationDays)
	}
	for _, list := range []*[]string{&r.When.Chats, &r.When.Types, &r.When.Words, &r.When.NotWords, &r.When.People} {
		out := []string{}
		for _, v := range *list {
			if v = strings.TrimSpace(strings.ReplaceAll(v, "\x00", "")); v != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
		*list = out
	}
	if len(r.When.Words) > automationWords || len(r.When.NotWords) > automationWords || len(r.When.Chats) > 2000 || len(r.When.People) > automationWords {
		return fmt.Sprintf("at most %d words and people", automationWords)
	}
	for _, w := range slices.Concat(r.When.Words, r.When.NotWords, r.When.People) {
		if utf8.RuneCountInString(w) > 100 {
			return "a word may have 100 characters"
		}
	}
	for _, t := range r.When.Types {
		if !slices.Contains([]string{"photo", "video", "audio", "document"}, t) {
			return "types may be photo, video, audio and document"
		}
	}
	if r.When.MinSize < 0 || r.When.MaxSize < 0 || r.When.MaxSize > 0 && r.When.MinSize > r.When.MaxSize {
		return "minSize must not be larger than maxSize"
	}
	r.When.Shows = strings.Join(strings.Fields(strings.ReplaceAll(r.When.Shows, "\x00", "")), " ")
	if utf8.RuneCountInString(r.When.Shows) > 200 {
		return "shows may have 200 characters"
	}
	if !slices.Contains([]string{"", "less", "more"}, r.When.Alike) {
		return "alike may be less or more"
	}
	r.Do.Forward = strings.TrimSpace(r.Do.Forward)
	if len(r.Do.Forward) > 200 {
		return "forward is not a chat"
	}
	if r.Do.Album < 0 {
		return "album is not valid"
	}
	if r.Do == (automationDo{}) {
		return "choose at least one thing to do"
	}
	if r.Do.Trash && (r.Do.Album != 0 || r.Do.Pin || r.Do.Forward != "") {
		return "a file that goes to the trash cannot be pinned, forwarded or put into an album"
	}
	return ""
}

// automationWord finds a word, or several as written, in what a file is
// called and says.
func automationWord(word string) (string, []any) {
	like := "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(word) + "%"
	where, args := `(COALESCE(d.file_name,'') LIKE ? ESCAPE '\'`, []any{like}
	term := strings.TrimSpace(strings.ReplaceAll(word, `"`, " "))
	if utf8.RuneCountInString(term) >= 3 {
		where += ` OR d.id IN (SELECT rowid FROM tgdl_captions_fts WHERE tgdl_captions_fts MATCH ?) OR d.id IN (SELECT rowid FROM tgdl_transcripts_fts WHERE tgdl_transcripts_fts MATCH ?)`
		args = append(args, `"`+term+`"`, `"`+term+`"`)
	} else {
		where += ` OR COALESCE(d.caption,'') LIKE ? ESCAPE '\'`
		args = append(args, like)
	}
	if term != "" {
		shown, shownArgs := pictureTextMatch("d.id", term)
		where, args = where+` OR `+shown, append(args, shownArgs...)
	}
	return where + `)`, args
}

// matches is the condition for the files the automation is about, of any age,
// once look has seen to the pictures.
func (r *automation) matches() (string, []any) {
	where, args := `d.status='completed' AND d.file_path IS NOT NULL`, []any{}
	list := func(column string, values []string) {
		if len(values) > 0 {
			raw, _ := json.Marshal(values)
			where += ` AND ` + column + ` IN (SELECT value FROM json_each(?))`
			args = append(args, string(raw))
		}
	}
	list("d.group_id", r.When.Chats)
	list("d.file_type", r.When.Types)
	if r.When.MinSize > 0 {
		where, args = where+` AND d.file_size>=?`, append(args, r.When.MinSize)
	}
	if r.When.MaxSize > 0 {
		where, args = where+` AND d.file_size<=?`, append(args, r.When.MaxSize)
	}
	for i, words := range [][]string{r.When.Words, r.When.NotWords} {
		var any []string
		for _, w := range words {
			one, oneArgs := automationWord(w)
			any, args = append(any, one), append(args, oneArgs...)
		}
		if len(any) > 0 {
			where += ` AND ` + []string{"", "NOT "}[i] + `(` + strings.Join(any, " OR ") + `)`
		}
	}
	if len(r.When.People) > 0 {
		who, whoArgs := showing("d.id", r.who)
		where, args = where+` AND `+who, append(args, whoArgs...)
	}
	if r.When.Shows != "" {
		raw, _ := json.Marshal(append([]int64{}, r.shown...))
		where, args = where+` AND d.id IN (SELECT value FROM json_each(?))`, append(args, string(raw))
	}
	if r.Do.Trash {
		where += ` AND COALESCE(d.pinned,0)=0`
	}
	return where, args
}

// due narrows matches to what is to be handled now. With again, files it
// handled count too, except those it threw away and somebody brought back.
func (r *automation) due(again bool) (string, []any) {
	where, args := r.matches()
	where += ` AND d.id>? AND NOT EXISTS(SELECT 1 FROM tgdl_automation_files f WHERE f.automation_id=? AND f.download_id=d.id AND (f.trashed=1 OR ?=0))`
	args = append(args, r.since, r.ID, boolInt(again))
	if r.Days > 0 {
		where, args = where+` AND d.created_at<=datetime('now',?)`, append(args, fmt.Sprintf("-%d days", r.Days))
	}
	return where, args
}

func scanAutomation(row interface{ Scan(...any) error }, more ...any) (*automation, error) {
	r := &automation{}
	var spec string
	if err := row.Scan(append([]any{&r.ID, &r.Name, &r.Enabled, &spec, &r.since}, more...)...); err != nil {
		return nil, err
	}
	id, name, enabled := r.ID, r.Name, r.Enabled
	if err := json.Unmarshal([]byte(spec), r); err != nil {
		return nil, fmt.Errorf("read automation %d: %w", id, err)
	}
	r.ID, r.Name, r.Enabled = id, name, enabled
	if slices.Equal(r.When.Types, []string{typesNewer}) {
		r.When.Types = append([]string{}, r.When.Kinds...)
	}
	r.When.Kinds = nil
	return r, nil
}

// typesNewer stands for the types of an automation that says more than versions
// before 3.71 understand. They would pass over the rest and take every file;
// this way they find none.
const typesNewer = "3.71"

// spec is the automation as it is stored.
func (r *automation) spec() (string, error) {
	out := *r
	if len(out.When.People) > 0 || out.When.Shows != "" {
		out.When.Kinds, out.When.Types = out.When.Types, []string{typesNewer}
	}
	raw, err := json.Marshal(out)
	return string(raw), err
}

const automationColumns = `id,name,enabled,spec,since`

func (s *automationService) find(ctx context.Context, id int64) (*automation, error) {
	return scanAutomation(s.app.db.Reader.QueryRowContext(ctx, `SELECT `+automationColumns+` FROM tgdl_automations WHERE id=?`, id))
}

// prepare decides which files a new or changed automation starts with, and
// whether it goes over those it handled again.
func (s *automationService) prepare(ctx context.Context, r *automation) (again bool, err error) {
	var old *automation
	if r.ID != 0 {
		if old, err = s.find(ctx, r.ID); err != nil {
			return false, err
		}
	}
	switch {
	case r.Existing:
		r.since = 0
		again = old != nil && old.Do != r.Do
	case old != nil && !old.Existing:
		r.since = old.since
	default:
		err = s.app.db.Reader.QueryRowContext(ctx, `SELECT COALESCE(MAX(id),0) FROM downloads`).Scan(&r.since)
	}
	return again, err
}

func (s *automationService) save(ctx context.Context, r *automation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	again, err := s.prepare(ctx, r)
	if err != nil {
		return err
	}
	spec, err := r.spec()
	if err != nil {
		return err
	}
	db := s.app.db.Writer
	if r.ID == 0 {
		result, err := db.ExecContext(ctx, `INSERT INTO tgdl_automations(name,enabled,spec,since,created_at) SELECT ?,?,?,?,? WHERE (SELECT COUNT(*) FROM tgdl_automations)<?`, r.Name, r.Enabled, spec, r.since, time.Now().UnixMilli(), automationsMost)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n == 0 {
			return errAutomationsFull
		}
		r.ID, _ = result.LastInsertId()
	} else {
		if again {
			if _, err := db.ExecContext(ctx, `DELETE FROM tgdl_automation_files WHERE automation_id=? AND trashed=0`, r.ID); err != nil {
				return err
			}
		}
		if _, err := db.ExecContext(ctx, `UPDATE tgdl_automations SET name=?,enabled=?,spec=?,since=?,problem='' WHERE id=?`, r.Name, r.Enabled, spec, r.since, r.ID); err != nil {
			return err
		}
	}
	poke(s.wake)
	return nil
}

var errAutomationsFull = errors.New("too many automations")

func (s *automationService) run(ctx context.Context) {
	ticker := time.NewTicker(automationsEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.wake:
			select {
			case <-ctx.Done():
				return
			case <-time.After(automationQuiet):
			}
		}
		s.work(ctx)
	}
}

// work runs every automation over what is due. Those that throw files away
// come last, so that the others have seen the files.
func (s *automationService) work(ctx context.Context) {
	ids, err := func() (ids []int64, err error) {
		rows, err := s.app.db.Reader.QueryContext(ctx, `SELECT id FROM tgdl_automations WHERE enabled=1 ORDER BY COALESCE(json_extract(spec,'$.do.trash'),0), id`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
		return ids, rows.Err()
	}()
	if err != nil {
		s.logf(ctx, "%v", err)
		return
	}
	if err := s.keepSights(ctx); err != nil {
		s.logf(ctx, "%v", err)
	}
	for _, id := range ids {
		if err := s.workOne(ctx, id); err != nil {
			s.logf(ctx, "%v", err)
		}
	}
}

func (s *automationService) logf(ctx context.Context, format string, args ...any) {
	if ctx.Err() == nil {
		s.app.logf("automations: "+format, args...)
	}
}

type automationRun struct {
	rule    *automation
	count   int
	names   []string
	trashed int
	looked  *automation // what the pictures were looked at for
}

func (s *automationService) workOne(ctx context.Context, id int64) error {
	var done automationRun
	var failed error
	for ctx.Err() == nil {
		more, err := s.part(ctx, id, &done)
		if err != nil || !more {
			failed = err
			break
		}
	}
	if done.count == 0 {
		return failed
	}
	if done.trashed > 0 {
		s.app.hub.Broadcast(ws.Event{Type: "bulk_delete", Flat: true, Payload: map[string]any{"count": done.trashed}})
		s.app.trashChanged()
	}
	if done.trashed > 0 || done.rule.Do.Pin {
		s.app.broadcastStatsUpdate(ctx)
	}
	s.app.hub.Broadcast(ws.Event{Type: "automations", Flat: true, Payload: map[string]any{}, Roles: []string{"admin"}})
	if done.rule.Do.Tell {
		failed = errors.Join(failed, s.app.alerts.tellAutomation(ctx, done))
	}
	return failed
}

// part handles up to automationChunk files and says whether to go on. The
// settings are read each time, so switching it off stops it.
func (s *automationService) part(ctx context.Context, id int64, done *automationRun) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.app
	r, err := s.find(ctx, id)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !r.Enabled {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	batch := ""
	if r.Do.Trash {
		a.mediaMu.RLock()
		defer a.mediaMu.RUnlock()
		if a.mediaWritable(ctx) != nil {
			return false, nil // later
		}
		// Nothing is ever deleted for good by itself.
		if batch = a.newTrashBatch(ctx); batch == "" {
			return false, nil
		}
	}
	if r.Do.Album != 0 {
		if _, search, err := a.album(ctx, r.Do.Album); errors.Is(err, errNoAlbum) || err == nil && search != nil {
			return false, nil // the settings page says so
		} else if err != nil {
			return false, err
		}
	}
	if err := s.lookForPeople(ctx, r); err != nil {
		return false, err
	}
	// The pictures are gone over once for all parts.
	if l := done.looked; l != nil && l.When.Shows == r.When.Shows && l.When.Alike == r.When.Alike {
		r.shown = l.shown
	} else if err := s.lookAtPictures(ctx, r); err != nil {
		return false, err
	}
	done.looked = r
	where, args := r.due(false)
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT d.id,COALESCE(d.file_name,'') FROM downloads d WHERE `+where+` ORDER BY d.id LIMIT ?`, append(args, automationChunk)...)
	if err != nil {
		return false, err
	}
	var ids []int64
	var names []string
	for rows.Next() {
		var id int64
		var name string
		if err = rows.Scan(&id, &name); err != nil {
			break
		}
		ids, names = append(ids, id), append(names, name)
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil || len(ids) == 0 {
		return false, err
	}
	full := len(ids) == automationChunk
	skipped := map[int64]bool{}
	if r.Do.Forward != "" {
		// Queued first: a file queued twice is noticed, a forgotten one is not.
		n, problem, err := s.forward(ctx, r, ids, skipped)
		if err != nil {
			return false, err
		}
		if _, err := a.db.Writer.ExecContext(ctx, `UPDATE tgdl_automations SET problem=? WHERE id=? AND problem<>?`, problem, r.ID, problem); err != nil {
			return false, err
		}
		if n < len(ids) {
			ids, names, full = ids[:n], names[:n], false
		}
		if n == 0 {
			return false, nil
		}
	}
	list, _ := json.Marshal(ids)
	tx, err := a.db.Writer.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	now := time.Now().UnixMilli()
	if r.Do.Album != 0 {
		if _, err := addToAlbum(ctx, tx, r.Do.Album, string(list), now); err != nil {
			return false, err
		}
	}
	if r.Do.Pin {
		if _, err := tx.ExecContext(ctx, `UPDATE downloads SET pinned=1 WHERE id IN (SELECT value FROM json_each(?))`, string(list)); err != nil {
			return false, err
		}
	}
	// Before the trash takes the rows: this one goes along and comes back with
	// a restored file, which is then left alone.
	result, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO tgdl_automation_files(automation_id,download_id,trashed) SELECT ?,id,? FROM downloads WHERE id IN (SELECT value FROM json_each(?)) AND (?=0 OR COALESCE(pinned,0)=0)`, r.ID, boolInt(r.Do.Trash), string(list), boolInt(r.Do.Trash))
	if err != nil {
		return false, err
	}
	handled, _ := result.RowsAffected()
	if r.Do.Album == 0 && !r.Do.Pin && len(skipped) > 0 {
		handled -= int64(len(skipped))
		kept := names[:0]
		for i, name := range names {
			if !skipped[ids[i]] {
				kept = append(kept, name)
			}
		}
		names = kept
	}
	if r.Do.Trash {
		gone, err := a.trashRows(ctx, tx, batch, `id IN (SELECT value FROM json_each(?)) AND COALESCE(pinned,0)=0`, string(list))
		if err != nil {
			return false, err
		}
		done.trashed += len(gone)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tgdl_automations SET handled=handled+?,last_at=? WHERE id=?`, handled, now, r.ID); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if r.Do.Trash {
		if err := a.moveToTrash(ctx); err != nil {
			s.logf(ctx, "trash: %v", err)
		}
	}
	done.rule, done.count = r, done.count+int(handled)
	if room := 5 - len(done.names); room > 0 {
		done.names = append(done.names, names[:min(room, len(names))]...)
	}
	return full, nil
}

// forward queues the files and returns how many of them are done with; the
// rest waits for room in the queue, or for an account to send with. Files
// that cannot be forwarded are done with too, and noted in skipped.
func (s *automationService) forward(ctx context.Context, r *automation, ids []int64, skipped map[int64]bool) (int, string, error) {
	a := s.app
	cfg, err := a.config.Load(ctx)
	if err != nil {
		return 0, "", err
	}
	targets, err := s.targets(ctx, cfg)
	if err != nil {
		return 0, "", err
	}
	var waiting int
	if err := a.db.Reader.QueryRowContext(ctx, `SELECT COUNT(*) FROM tgdl_forward_queue WHERE status IN ('pending','processing')`).Scan(&waiting); err != nil {
		return 0, "", err
	}
	room := a.forwarderConfig(ctx).queueSize - waiting
	a.manualForwardMu.Lock()
	defer a.manualForwardMu.Unlock()
	for i, id := range ids {
		file, err := a.forwardSource(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return i, "", err
		}
		// A file from a chat that automations forward to would go round and round.
		if file.messageID <= 0 || targets(file.groupID, file.groupName) {
			skipped[id] = true
			continue
		}
		if room <= 0 {
			return i, "", nil
		}
		queued, err := a.forwardFile(ctx, cfg, file, r.Do.Forward, "")
		if errors.Is(err, errNoForwardAccount) {
			return i, "account", nil
		}
		if err != nil {
			return i, "", err
		}
		if queued {
			room--
		}
	}
	return len(ids), "", nil
}

// targets tells whether a chat is one that automations forward to.
func (s *automationService) targets(ctx context.Context, cfg map[string]any) (func(id, name string) bool, error) {
	rows, err := s.app.db.Reader.QueryContext(ctx, `SELECT DISTINCT json_extract(spec,'$.do.forward') FROM tgdl_automations WHERE enabled=1 AND json_extract(spec,'$.do.forward')<>''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys, storage := map[string]bool{}, false
	for rows.Next() {
		var to string
		if err := rows.Scan(&to); err != nil {
			return nil, err
		}
		switch to {
		case "storage":
			storage = true
		case "me", "saved":
			// Saved Messages are the chat with the account itself.
			accounts, _ := cfg["accounts"].([]any)
			for _, raw := range accounts {
				account, _ := raw.(map[string]any)
				metadata, _ := account["metadata"].(map[string]any)
				for _, id := range []any{account["id"], account["userId"], metadata["userId"]} {
					keys["dest:"+toString(id)] = true
				}
			}
		default:
			keys[destinationKey(to)] = true
		}
	}
	usernames := map[string]string{}
	for _, group := range configuredGroupList(cfg) {
		if name := toString(group["username"]); name != "" {
			usernames[toString(group["id"])] = destinationKey(name)
		}
	}
	return func(id, name string) bool {
		return keys[destinationKey(id)] || keys[usernames[id]] || storage && name == telegram.StorageChannelTitle
	}, rows.Err()
}

// tellAutomation gives word of what an automation did to the bot and the
// webhooks that take it.
func (s *alertService) tellAutomation(ctx context.Context, done automationRun) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tellLocked(ctx, "automation", "automation", false, func(lang string) string {
		lines := []string{alertText(lang, "automation", "name", done.rule.Name, "count", strconv.Itoa(done.count))}
		for _, name := range done.names {
			if name != "" {
				lines = append(lines, "• "+truncateRunes(name, 80))
			}
		}
		if done.count > len(done.names) {
			lines = append(lines, "…")
		}
		return strings.Join(lines, "\n")
	})
	return s.saveLocked(ctx)
}
