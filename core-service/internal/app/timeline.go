package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/auth"
)

// The library by the time of the posts: how much there is of every month, and
// what this day brought in earlier years. A file whose post date is not known
// yet counts by when it was downloaded.

const (
	memoriesKey    = "on_this_day"
	memoriesFirst  = 2013 // Telegram's first year
	memoriesFiles  = 12
	memoriesQuotes = 3
)

type monthCount struct {
	Month string `json:"month"` // 2024-03
	Count int64  `json:"count"`
}

func registerTimelineRoutes(mux *http.ServeMux, a *App) {
	mux.Handle("GET /api/timeline", a.requireSession(http.HandlerFunc(a.handleTimeline)))
	mux.Handle("GET /api/year", a.requireSession(http.HandlerFunc(a.handleYear)))
	mux.Handle("GET /api/on-this-day", a.requireSession(http.HandlerFunc(a.handleOnThisDay)))
	mux.Handle("GET /api/on-this-day/settings", a.requireAdmin(http.HandlerFunc(a.handleMemoriesSettings)))
	mux.Handle("PUT /api/on-this-day/settings", a.requireAdmin(http.HandlerFunc(a.handleMemoriesSettingsSave)))
}

// readerZone is the time zone of the browser that asks, UTC when it is silent.
func readerZone(w http.ResponseWriter, r *http.Request) (*time.Location, bool) {
	name := r.URL.Query().Get("zone")
	zone, err := time.LoadLocation(name)
	if err != nil || name == "Local" {
		writeJSONError(w, http.StatusBadRequest, "Unknown time zone")
		return nil, false
	}
	return zone, true
}

// GET /api/timeline takes what narrows the library (groupId, q, type, pinned,
// album, tag, gone, include) and counts the files of every month.
func (a *App) handleTimeline(w http.ResponseWriter, r *http.Request) {
	zone, ok := readerZone(w, r)
	if !ok {
		return
	}
	v := r.URL.Query()
	months := []monthCount{}
	_, ahead := time.Now().In(zone).Zone()
	_, _, err := a.queryGalleryFiles(r, galleryQuery{perGroup: v.Get("groupId") != "", groupID: v.Get("groupId"), search: strings.TrimSpace(v.Get("q")), newest: true,
		typeName: v.Get("type"), pinnedOnly: truthy(v.Get("pinned")), months: &months, ahead: ahead})
	if errors.Is(err, errNoAlbum) {
		albumError(w, err)
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database timeline query failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"months": months})
}

func countMonths(ctx context.Context, tx *sql.Tx, posted, from string, args []any, ahead int) ([]monthCount, error) {
	rows, err := tx.QueryContext(ctx, `SELECT strftime('%Y-%m',`+posted+`+?,'unixepoch') AS month,COUNT(*)`+from+` GROUP BY month HAVING month IS NOT NULL ORDER BY month DESC`, append([]any{ahead}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []monthCount{}
	for rows.Next() {
		var m monthCount
		if err := rows.Scan(&m.Month, &m.Count); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

type memoriesSettings struct {
	Library bool     `json:"library"` // the row above the library
	Without []string `json:"without"` // chats that never come up
}

type memoriesStore struct {
	mu       sync.Mutex
	settings *memoriesSettings
}

func (a *App) memoriesSettings(ctx context.Context) memoriesSettings {
	a.memories.mu.Lock()
	defer a.memories.mu.Unlock()
	if a.memories.settings == nil {
		var raw string
		err := a.db.Reader.QueryRowContext(ctx, `SELECT value FROM kv WHERE key=?`, memoriesKey).Scan(&raw)
		settings := memoriesSettings{Library: true, Without: []string{}}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return settings // asked again next time
		}
		_ = json.Unmarshal([]byte(raw), &settings)
		a.memories.settings = &settings
	}
	out := *a.memories.settings
	out.Without = append([]string{}, out.Without...)
	return out
}

func (a *App) handleMemoriesSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.memoriesSettings(r.Context()))
}

func (a *App) handleMemoriesSettingsSave(w http.ResponseWriter, r *http.Request) {
	settings := a.memoriesSettings(r.Context()) // what is not sent stays
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&settings); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	slices.Sort(settings.Without)
	settings.Without = append([]string{}, slices.Compact(settings.Without)...)
	raw, _ := json.Marshal(settings)
	a.memories.mu.Lock()
	defer a.memories.mu.Unlock()
	if _, err := a.db.Writer.ExecContext(r.Context(), `INSERT INTO kv(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, memoriesKey, string(raw), time.Now().UnixMilli()); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Could not save")
		return
	}
	a.memories.settings = &settings
	writeJSON(w, http.StatusOK, settings)
}

// earlierYears calls each for this day in the years before, newest first.
// 29 February only comes up in leap years.
func earlierYears(day time.Time, each func(year int, from, to int64) error) error {
	for year := day.Year() - 1; year >= memoriesFirst; year-- {
		from := time.Date(year, day.Month(), day.Day(), 0, 0, 0, 0, day.Location())
		if from.Day() != day.Day() {
			continue
		}
		if err := each(year, from.Unix(), from.AddDate(0, 0, 1).Unix()); err != nil {
			return err
		}
	}
	return nil
}

// GET /api/on-this-day?day=2026-12-28&zone=Asia/Bangkok
func (a *App) handleOnThisDay(w http.ResponseWriter, r *http.Request) {
	zone, ok := readerZone(w, r)
	if !ok {
		return
	}
	day := time.Now().In(zone)
	if raw := r.URL.Query().Get("day"); raw != "" {
		var err error
		if day, err = time.ParseInLocation(time.DateOnly, raw, zone); err != nil {
			writeJSONError(w, http.StatusBadRequest, "day must look like 2026-12-28")
			return
		}
	}
	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || limit < 1 || limit > 50 {
		limit = memoriesFiles
	}
	settings := a.memoriesSettings(r.Context())
	session, _ := auth.SessionFromContext(r.Context())
	quotes := session.Role == "admin" && r.URL.Query().Get("messages") != "0"
	base := galleryQuery{memories: true, unsafe: a.nsfwSettings(r.Context()).Threshold, without: settings.Without, sort: "liked", limit: limit}
	years := []map[string]any{}
	err = earlierYears(day, func(year int, from, to int64) error {
		q := base
		q.from, q.to = from, to
		files, total, err := a.queryGalleryFiles(r, q)
		if err != nil {
			return err
		}
		messages, written := []map[string]any{}, int64(0)
		if quotes {
			if messages, written, err = a.quotesBetween(r.Context(), from, to, settings.Without); err != nil {
				return err
			}
		}
		if total > 0 || written > 0 {
			years = append(years, map[string]any{"year": year, "from": from, "to": to, "total": total, "files": files, "messages": messages, "written": written})
		}
		return nil
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database memories query failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"day": day.Format(time.DateOnly), "years": years, "library": settings.Library})
}

// Saved messages of a time, without captions, which come with their files. The
// chats are walked one by one, so the index by chat and date serves.
const (
	messageChats = `WITH RECURSIVE chats(id) AS (SELECT MIN(group_id) FROM tgdl_chat_messages
		UNION ALL SELECT (SELECT MIN(group_id) FROM tgdl_chat_messages WHERE group_id>chats.id) FROM chats WHERE chats.id IS NOT NULL) `
	messagesBetween = ` FROM chats CROSS JOIN tgdl_chat_messages m ON m.group_id=chats.id AND m.date>=? AND m.date<?
		WHERE chats.id NOT IN (SELECT value FROM json_each(?)) AND m.text<>'' AND m.service IS NULL AND m.media_kind IS NULL`
)

func (a *App) writtenBetween(ctx context.Context, from, to int64, without []string) (total int64, err error) {
	raw, _ := json.Marshal(without)
	err = a.db.Reader.QueryRowContext(ctx, messageChats+`SELECT COUNT(*)`+messagesBetween, from, to, string(raw)).Scan(&total)
	return total, err
}

// quotesBetween picks a few saved messages of a time, the longer ones, since
// "ok" says little.
func (a *App) quotesBetween(ctx context.Context, from, to int64, without []string) ([]map[string]any, int64, error) {
	raw, _ := json.Marshal(without)
	total, err := a.writtenBetween(ctx, from, to, without)
	if err != nil || total == 0 {
		return []map[string]any{}, 0, err
	}
	config, err := a.config.Load(ctx)
	if err != nil {
		return nil, 0, err
	}
	groups := configuredGroups(config)
	rows, err := a.db.Reader.QueryContext(ctx, messageChats+`SELECT * FROM (SELECT m.group_id,m.message_id,m.date,COALESCE(m.sender_name,m.post_author,''),substr(m.text,1,600)`+messagesBetween+`
		ORDER BY MIN(length(m.text),400) DESC,m.date LIMIT ?) ORDER BY 3,2`, from, to, string(raw), memoriesQuotes)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var group, sender, text string
		var id, date int64
		if err := rows.Scan(&group, &id, &date, &sender, &text); err != nil {
			return nil, 0, err
		}
		out = append(out, map[string]any{"groupId": group, "chat": toString(groups[group]["name"]), "messageId": id, "date": date * 1000, "sender": sender, "text": text})
	}
	return out, total, rows.Err()
}

// memoriesCount is how many files of this day in earlier years there are, and
// from how many years.
func (a *App) memoriesCount(ctx context.Context, day time.Time) (files, years int64, err error) {
	q := galleryQuery{memories: true, unsafe: a.nsfwSettings(ctx).Threshold, without: a.memoriesSettings(ctx).Without}
	err = earlierYears(day, func(_ int, from, to int64) error {
		q.from, q.to = from, to
		where, args := galleryNarrowing(q)
		var n int64
		if err := a.db.Reader.QueryRowContext(ctx, `SELECT COUNT(*) FROM downloads d WHERE `+where, args...).Scan(&n); err != nil {
			return err
		}
		if files += n; n > 0 {
			years++
		}
		return nil
	})
	return files, years, err
}
