package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Archiving by itself (#159): one rule for every chat, and chats with a rule
// of their own. A pass moves what is due, a few files at a time, with the
// same copy, comparison and removal as a move by hand. While a location is
// away its files wait here; they go on their way when it is back.

const (
	archiveRulesKey  = "archive_rules"
	archivePassEvery = 10 * time.Minute
	archiveLook      = 20 * time.Second // for a location that came back
	archiveBatch     = 200
	archiveTryAgain  = 6 * time.Hour // a file that could not be moved
	archiveRoom      = 256 << 20     // stays free at the location
	archiveRunsKept  = 100
)

// archiveRule says what of a chat goes where.
type archiveRule struct {
	Location string   `json:"location"` // empty: nothing by itself
	Days     int      `json:"days"`     // since the download
	Kinds    []string `json:"kinds"`    // photos, videos, audio, files; empty: all
}

type archiveRules struct {
	Default archiveRule            `json:"default"`
	Chats   map[string]archiveRule `json:"chats"`
	Hours   string                 `json:"hours"` // "01:00-06:00" on the server's clock; empty: any time
}

var archiveKinds = []string{"photos", "videos", "audio", "files"}

// archiveKindSQL is unseenBucket as SQL; older databases say images.
const archiveKindSQL = `CASE LOWER(COALESCE(d.file_type,'')) WHEN 'photo' THEN 'photos' WHEN 'image' THEN 'photos' WHEN 'images' THEN 'photos' WHEN 'sticker' THEN 'photos'
	WHEN 'video' THEN 'videos' WHEN 'videos' THEN 'videos' WHEN 'audio' THEN 'audio' WHEN 'voice' THEN 'audio' ELSE 'files' END`

type archiveProblem struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Error string `json:"error"`
	At    int64  `json:"at"`
}

type archiveKeeper struct {
	app  *App
	wake chan struct{}

	mu       sync.Mutex
	problems map[int64]archiveProblem // files to leave alone for a while
	stopped  string                   // why the last pass ended early
}

func newArchiveKeeper(a *App) *archiveKeeper {
	return &archiveKeeper{app: a, wake: make(chan struct{}, 1), problems: map[int64]archiveProblem{}}
}

func (k *archiveKeeper) load(ctx context.Context) (archiveRules, error) {
	rules := archiveRules{Chats: map[string]archiveRule{}}
	var raw string
	err := k.app.db.Reader.QueryRowContext(ctx, `SELECT value FROM kv WHERE key=?`, archiveRulesKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return rules, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(raw), &rules)
	}
	if rules.Chats == nil {
		rules.Chats = map[string]archiveRule{}
	}
	return rules, err
}

func (k *archiveKeeper) save(ctx context.Context, rules archiveRules) error {
	raw, err := json.Marshal(rules)
	if err != nil {
		return err
	}
	_, err = k.app.db.Writer.ExecContext(ctx, `INSERT INTO kv(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, archiveRulesKey, string(raw), time.Now().UnixMilli())
	return err
}

func (r archiveRules) of(groupID string) archiveRule {
	if own, ok := r.Chats[groupID]; ok {
		return own
	}
	return r.Default
}

// uses tells whether files go to a location by themselves.
func (r archiveRules) uses(location string) bool {
	if r.Default.Location == location {
		return true
	}
	for _, rule := range r.Chats {
		if rule.Location == location {
			return true
		}
	}
	return false
}

var archiveHours = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d-([01]\d|2[0-3]):[0-5]\d$`)

// open tells whether files may be moved at this time of the day.
func (r archiveRules) open(now time.Time) bool {
	if r.Hours == "" {
		return true
	}
	from, to, _ := strings.Cut(r.Hours, "-")
	at := now.Format("15:04")
	if from <= to {
		return at >= from && at < to
	}
	return at >= from || at < to
}

// archiveCondition is the SQL for the files of a rule that are here, due and
// not needed here any more. groupID "" stands for the chats without a rule.
func (r archiveRules) archiveCondition(groupID string, now time.Time) (string, []any) {
	rule := r.of(groupID)
	where := `d.file_path IS NOT NULL AND d.file_path<>'' AND d.file_path NOT LIKE '\_clusterref/%' ESCAPE '\' AND d.archive_location IS NULL`
	var args []any
	if groupID != "" {
		where += ` AND d.group_id=?`
		args = append(args, groupID)
	} else if len(r.Chats) > 0 {
		where += ` AND CAST(d.group_id AS TEXT) NOT IN (` + strings.TrimSuffix(strings.Repeat("?,", len(r.Chats)), ",") + `)`
		for _, id := range slices.Sorted(maps.Keys(r.Chats)) {
			args = append(args, id)
		}
	}
	if len(rule.Kinds) > 0 {
		where += ` AND ` + archiveKindSQL + ` IN (` + strings.TrimSuffix(strings.Repeat("?,", len(rule.Kinds)), ",") + `)`
		for _, kind := range rule.Kinds {
			args = append(args, kind)
		}
	}
	if rule.Days > 0 {
		where += ` AND CAST(strftime('%s',d.created_at) AS INTEGER)<=?`
		args = append(args, now.AddDate(0, 0, -rule.Days).Unix())
	}
	return where + ` AND NOT EXISTS (SELECT 1 FROM tgdl_archive_keep k WHERE k.download_id=d.id)`, args
}

// A file a backup has not copied yet stays until it has.
const archiveBackedUp = ` AND NOT EXISTS (SELECT 1 FROM backup_jobs j WHERE j.download_id=d.id AND j.status<>'done')
	AND NOT EXISTS (SELECT 1 FROM backup_destinations b LEFT JOIN backup_jobs j ON j.destination_id=b.id AND j.download_id=d.id
		WHERE b.enabled=1 AND b.mode='mirror' AND (j.id IS NULL OR j.status<>'done'))`

// groups are the rules to look at: "" and every chat with its own.
func (r archiveRules) groups() []string {
	return append([]string{""}, slices.Sorted(maps.Keys(r.Chats))...)
}

func (k *archiveKeeper) run(ctx context.Context) {
	ticker := time.NewTicker(archiveLook)
	defer ticker.Stop()
	online := map[string]bool{}
	var last time.Time
	more := false
	for {
		if !more {
			select {
			case <-ctx.Done():
				return
			case <-k.wake:
				last = time.Time{}
			case <-ticker.C:
			}
		}
		if ctx.Err() != nil {
			return
		}
		more = false
		rules, err := k.load(ctx)
		if err != nil {
			k.app.logf("archive: %v", err)
			continue
		}
		locations, err := k.app.archiveLocations(ctx)
		if err != nil {
			continue
		}
		for _, l := range locations {
			now := archiveLocationOnline(l)
			if now && !online[l.ID] {
				last = time.Time{}
			}
			online[l.ID] = now
		}
		if time.Since(last) < archivePassEvery || k.app.purgePending() || !rules.open(time.Now()) {
			continue
		}
		more = k.pass(ctx, rules, locations)
		if !more {
			last = time.Now()
		}
	}
}

// pass moves one batch; true when there may be more.
func (k *archiveKeeper) pass(ctx context.Context, rules archiveRules, locations []ArchiveLocation) bool {
	k.mu.Lock()
	k.stopped = ""
	for id, p := range k.problems {
		if time.Since(time.Unix(p.At, 0)) > archiveTryAgain {
			delete(k.problems, id)
		}
	}
	k.mu.Unlock()
	for _, group := range rules.groups() {
		rule := rules.of(group)
		at := slices.IndexFunc(locations, func(l ArchiveLocation) bool { return l.ID == rule.Location })
		if at < 0 || !archiveLocationOnline(locations[at]) {
			continue
		}
		files, err := k.due(ctx, rules, group)
		if err != nil {
			k.app.logf("archive: %v", err)
			return false
		}
		if len(files) == 0 {
			continue
		}
		moved, stopped := k.move(ctx, locations[at], files)
		if stopped {
			return false
		}
		if moved {
			return true
		}
	}
	return false
}

type archiveFile struct {
	id, size int64
	name     string
}

func (k *archiveKeeper) due(ctx context.Context, rules archiveRules, group string) ([]archiveFile, error) {
	where, args := rules.archiveCondition(group, time.Now())
	k.mu.Lock()
	limit := archiveBatch + len(k.problems)
	k.mu.Unlock()
	rows, err := k.app.db.Reader.QueryContext(ctx, `SELECT d.id,COALESCE(d.file_size,0),COALESCE(d.file_name,'') FROM downloads d WHERE `+where+archiveBackedUp+` ORDER BY d.id LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var files []archiveFile
	for rows.Next() {
		var f archiveFile
		if err := rows.Scan(&f.id, &f.size, &f.name); err != nil {
			return nil, err
		}
		k.mu.Lock()
		_, bad := k.problems[f.id]
		k.mu.Unlock()
		if !bad && len(files) < archiveBatch {
			files = append(files, f)
		}
	}
	return files, rows.Err()
}

// move archives files. stopped: the location is full or gone, somebody
// stopped it, or nothing works.
func (k *archiveKeeper) move(ctx context.Context, l ArchiveLocation, files []archiveFile) (moved, stopped bool) {
	done, ok := k.app.beginMaintenance()
	if !ok {
		return false, true
	}
	defer done()
	finished := make(chan struct{})
	ok = k.app.startArchiveJob("auto", l.ID, len(files), func(job context.Context, step func(error)) {
		defer close(finished)
		job, cancel := context.WithCancel(job)
		defer cancel()
		defer context.AfterFunc(ctx, cancel)()
		fail := func(err error) {
			stopped = true
			k.mu.Lock()
			k.stopped = err.Error()
			k.mu.Unlock()
			k.app.failArchiveJob(err)
		}
		root, err := os.OpenRoot(l.Path)
		if err != nil {
			fail(err)
			return
		}
		defer root.Close()
		inRow := 0
		for _, f := range files {
			if job.Err() != nil {
				stopped = true
				return
			}
			if !archiveLocationOnline(l) {
				fail(errArchiveLocationOffline)
				return
			}
			if free, err := freeSpaceFor(l.Path); err == nil && free < uint64(max(0, f.size))+archiveRoom {
				fail(errArchiveLocationFull)
				return
			}
			err := k.app.archiveOne(job, l, root, f.id)
			if job.Err() != nil {
				stopped = true
				return
			}
			step(err)
			if err == nil {
				moved, inRow = true, 0
				continue
			}
			k.mu.Lock()
			k.problems[f.id] = archiveProblem{ID: f.id, Name: f.name, Error: err.Error(), At: time.Now().Unix()}
			k.mu.Unlock()
			var skip errArchiveSkip
			if !errors.As(err, &skip) {
				if inRow++; inRow >= 5 {
					fail(err)
					return
				}
			}
		}
	})
	if !ok {
		return false, true // a job by hand is at work
	}
	<-finished
	k.app.archiveJobs.wait()
	return moved, stopped
}

// ---- What the dashboard shows and changes --------------------------------

type archiveAmount struct {
	Files int64 `json:"files"`
	Bytes int64 `json:"bytes"`
}

func (k *archiveKeeper) amount(ctx context.Context, where string, args ...any) (n archiveAmount, err error) {
	err = k.app.db.Reader.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(d.file_size),0) FROM downloads d WHERE `+where, args...).Scan(&n.Files, &n.Bytes)
	return n, err
}

func (k *archiveKeeper) handleGet(w http.ResponseWriter, r *http.Request) {
	view, err := k.view(r.Context(), strings.TrimSpace(r.URL.Query().Get("chat")))
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "the archive rules are not available")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (k *archiveKeeper) view(ctx context.Context, chat string) (map[string]any, error) {
	rules, err := k.load(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	if chat != "" {
		own, has := rules.Chats[chat]
		view := map[string]any{"default": rules.Default, "rule": nil}
		if has {
			view["rule"] = own
		}
		if view["here"], err = k.amount(ctx, `d.group_id=? AND d.file_path IS NOT NULL AND d.file_path<>'' AND d.archive_location IS NULL`, chat); err != nil {
			return nil, err
		}
		if view["archived"], err = k.amount(ctx, `d.group_id=? AND d.archive_location IS NOT NULL`, chat); err != nil {
			return nil, err
		}
		if !has {
			// The condition of one chat without giving it a rule.
			rules.Chats = map[string]archiveRule{chat: rules.Default}
		}
		waiting := archiveAmount{}
		if rules.of(chat).Location != "" {
			where, args := rules.archiveCondition(chat, now)
			if waiting, err = k.amount(ctx, where, args...); err != nil {
				return nil, err
			}
		}
		view["waiting"] = waiting
		return view, nil
	}

	waiting := map[string]*archiveAmount{}
	for _, group := range rules.groups() {
		location := rules.of(group).Location
		if location == "" {
			continue
		}
		where, args := rules.archiveCondition(group, now)
		n, err := k.amount(ctx, where, args...)
		if err != nil {
			return nil, err
		}
		if waiting[location] == nil {
			waiting[location] = &archiveAmount{}
		}
		waiting[location].Files += n.Files
		waiting[location].Bytes += n.Bytes
	}
	type chatView struct {
		ID    string       `json:"id"`
		Name  string       `json:"name"`
		Files int64        `json:"files"` // here
		Bytes int64        `json:"bytes"`
		Rule  *archiveRule `json:"rule"`
	}
	rows, err := k.app.db.Reader.QueryContext(ctx, `SELECT CAST(d.group_id AS TEXT),COALESCE(MAX(d.group_name),''),
		COALESCE(SUM(d.file_path IS NOT NULL AND d.file_path<>''),0),COALESCE(SUM(CASE WHEN d.file_path IS NOT NULL AND d.file_path<>'' THEN d.file_size END),0)
		FROM downloads d WHERE d.group_id IS NOT NULL GROUP BY d.group_id ORDER BY 4 DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	chats, known := []chatView{}, map[string]bool{}
	for rows.Next() {
		var c chatView
		if err := rows.Scan(&c.ID, &c.Name, &c.Files, &c.Bytes); err != nil {
			return nil, err
		}
		known[c.ID] = true
		chats = append(chats, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for id := range rules.Chats {
		if !known[id] {
			chats = append(chats, chatView{ID: id})
		}
	}
	for i := range chats {
		if own, ok := rules.Chats[chats[i].ID]; ok {
			chats[i].Rule = &own
		}
	}
	runs, err := k.runs(ctx, 20)
	if err != nil {
		return nil, err
	}
	k.mu.Lock()
	problems := slices.Collect(maps.Values(k.problems))
	stopped := k.stopped
	k.mu.Unlock()
	slices.SortFunc(problems, func(a, b archiveProblem) int { return int(b.At - a.At) })
	return map[string]any{
		"default": rules.Default, "hours": rules.Hours, "open": rules.open(now), "waiting": waiting, "chats": chats, "runs": runs,
		"problems": append([]archiveProblem{}, problems[:min(20, len(problems))]...), "problemCount": len(problems), "stopped": stopped,
	}, nil
}

func (k *archiveKeeper) check(ctx context.Context, rule *archiveRule) error {
	rule.Location = strings.TrimSpace(rule.Location)
	if rule.Location != "" {
		if _, err := k.app.archiveLocation(ctx, rule.Location); err != nil {
			return err
		}
	}
	if rule.Days < 0 || rule.Days > 3650 {
		return errors.New("days must be from 0 to 3650")
	}
	for _, kind := range rule.Kinds {
		if !slices.Contains(archiveKinds, kind) {
			return errors.New("kinds are photos, videos, audio and files")
		}
	}
	slices.Sort(rule.Kinds)
	rule.Kinds = slices.Compact(rule.Kinds)
	if len(rule.Kinds) == len(archiveKinds) || rule.Kinds == nil {
		rule.Kinds = []string{}
	}
	return nil
}

// handleSave changes what is in the body: the default, the hours, and the
// rule of chats (null: they follow the default).
func (k *archiveKeeper) handleSave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Default *archiveRule    `json:"default"`
		Hours   *string         `json:"hours"`
		Chats   []string        `json:"chats"`
		Rule    json.RawMessage `json:"rule"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		return
	}
	var rule *archiveRule
	if len(body.Chats) > 0 {
		if len(body.Rule) == 0 || json.Unmarshal(body.Rule, &rule) != nil {
			writeJSONError(w, http.StatusBadRequest, "rule is missing")
			return
		}
	}
	for _, one := range []*archiveRule{body.Default, rule} {
		if one == nil {
			continue
		}
		if err := k.check(r.Context(), one); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if body.Hours != nil && *body.Hours != "" && (!archiveHours.MatchString(*body.Hours) || (*body.Hours)[:5] == (*body.Hours)[6:]) {
		writeJSONError(w, http.StatusBadRequest, "hours look like 01:00-06:00")
		return
	}
	k.app.archiveRulesMu.Lock()
	rules, err := k.load(r.Context())
	if err == nil {
		if body.Default != nil {
			rules.Default = *body.Default
		}
		if body.Hours != nil {
			rules.Hours = *body.Hours
		}
		for _, id := range body.Chats {
			if id = strings.TrimSpace(id); id == "" || len(id) > 128 {
				continue
			}
			if rule == nil {
				delete(rules.Chats, id)
			} else {
				rules.Chats[id] = *rule
			}
		}
		err = k.save(r.Context(), rules)
	}
	k.app.archiveRulesMu.Unlock()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "the archive rules could not be saved")
		return
	}
	// What is on its way now may not be wanted any more.
	k.app.archiveJobs.mu.Lock()
	if s := &k.app.archiveJobs; s.status.Running && s.status.Kind == "auto" {
		s.stop()
	}
	k.app.archiveJobs.mu.Unlock()
	poke(k.wake)
	k.handleGet(w, r)
}

// handleRetry tries the files that could not be moved again.
func (k *archiveKeeper) handleRetry(w http.ResponseWriter, _ *http.Request) {
	k.mu.Lock()
	clear(k.problems)
	k.stopped = ""
	k.mu.Unlock()
	poke(k.wake)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---- What was done --------------------------------------------------------

type archiveRun struct {
	Kind     string `json:"kind"`
	Location string `json:"location"`
	Started  int64  `json:"startedAt"`
	Finished int64  `json:"finishedAt"`
	Files    int    `json:"files"`
	Bytes    int64  `json:"bytes"`
	Skipped  int    `json:"skipped"`
	Failed   int    `json:"failed"`
	Error    string `json:"error,omitempty"`
}

// noteArchiveRun keeps a finished job. Batches moved by themselves within an
// hour are one entry.
func (a *App) noteArchiveRun(ctx context.Context, s archiveJobStatus, bytes int64) error {
	if s.Done+s.Failed == 0 && s.Error == "" {
		return nil
	}
	problem := s.Error
	if problem == "" && s.Failed > 0 && len(s.Errors) > 0 {
		problem = s.Errors[0]
	}
	if s.Kind == "auto" {
		res, err := a.db.Writer.ExecContext(ctx, `UPDATE tgdl_archive_runs SET finished_at=?,files=files+?,bytes=bytes+?,skipped=skipped+?,failed=failed+?,error=COALESCE(NULLIF(?,''),error)
			WHERE id=(SELECT MAX(id) FROM tgdl_archive_runs) AND kind='auto' AND location=? AND finished_at>?`,
			s.FinishedAt, s.Done, bytes, s.Skipped, s.Failed, problem, s.LocationID, s.StartedAt-3600)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			return nil
		}
	}
	_, err := a.db.Writer.ExecContext(ctx, `INSERT INTO tgdl_archive_runs(kind,location,started_at,finished_at,files,bytes,skipped,failed,error) VALUES(?,?,?,?,?,?,?,?,?)`,
		s.Kind, s.LocationID, s.StartedAt, s.FinishedAt, s.Done, bytes, s.Skipped, s.Failed, problem)
	if err == nil {
		_, err = a.db.Writer.ExecContext(ctx, `DELETE FROM tgdl_archive_runs WHERE id<=(SELECT MAX(id) FROM tgdl_archive_runs)-?`, archiveRunsKept)
	}
	if err != nil {
		return fmt.Errorf("note the run: %w", err)
	}
	return nil
}

func (k *archiveKeeper) runs(ctx context.Context, limit int) ([]archiveRun, error) {
	rows, err := k.app.db.Reader.QueryContext(ctx, `SELECT kind,location,started_at,finished_at,files,bytes,skipped,failed,error FROM tgdl_archive_runs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []archiveRun{}
	for rows.Next() {
		var r archiveRun
		if err := rows.Scan(&r.Kind, &r.Location, &r.Started, &r.Finished, &r.Files, &r.Bytes, &r.Skipped, &r.Failed, &r.Error); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
