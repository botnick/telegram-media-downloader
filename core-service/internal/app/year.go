package app

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/auth"
)

// A year of the library (#/year/2026): how much there is of it, when it was
// posted and in which chats. Like the timeline it goes by the date of the
// post, and it is about the files that are still here.

const (
	yearChats = 8
	yearBest  = 12
	yearSlot  = 900 // no time zone starts its days between quarters of an hour
)

type yearSum struct {
	Files int64 `json:"files"`
	Size  int64 `json:"size"`
}

func (s *yearSum) add(files, size int64) { s.Files += files; s.Size += size }

// yearBounds is the start of a year and of the next, in seconds.
func yearBounds(year int, zone *time.Location) (from, to int64) {
	return time.Date(year, 1, 1, 0, 0, 0, 0, zone).Unix(), time.Date(year+1, 1, 1, 0, 0, 0, 0, zone).Unix()
}

// yearsWithFiles counts the files of every year there is, newest first.
func (a *App) yearsWithFiles(ctx context.Context, zone *time.Location) ([]map[string]any, error) {
	theirs, args := onlyTheirs(ctx, "d.group_id")
	years := []map[string]any{}
	for year := time.Now().In(zone).Year(); year >= memoriesFirst; year-- {
		from, to := yearBounds(year, zone)
		var n int64
		err := a.db.Reader.QueryRowContext(ctx, `SELECT COUNT(*) FROM downloads d WHERE `+postedOrder+`>=? AND `+postedOrder+`<?`+theirs, append([]any{from, to}, args...)...).Scan(&n)
		if err != nil {
			return nil, err
		}
		if n > 0 {
			years = append(years, map[string]any{"year": year, "files": n})
		}
	}
	return years, nil
}

// yearOfFiles sums up one year by month, day and kind.
func (a *App) yearOfFiles(ctx context.Context, year int, zone *time.Location) (total yearSum, months [12]yearSum, kinds map[string]*yearSum, busiest map[string]any, err error) {
	from, to := yearBounds(year, zone)
	theirs, args := onlyTheirs(ctx, "d.group_id")
	kinds = map[string]*yearSum{}
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT `+postedOrder+`/`+strconv.Itoa(yearSlot)+` AS slot,COALESCE(d.file_type,''),COUNT(*),COALESCE(SUM(d.file_size),0)
		FROM downloads d WHERE `+postedOrder+`>=? AND `+postedOrder+`<?`+theirs+` GROUP BY 1,2`, append([]any{from, to}, args...)...)
	if err != nil {
		return
	}
	defer rows.Close()
	days := map[int]int64{}
	for rows.Next() {
		var slot, files, size int64
		var kind string
		if err = rows.Scan(&slot, &kind, &files, &size); err != nil {
			return
		}
		at := time.Unix(slot*yearSlot, 0).In(zone)
		total.add(files, size)
		months[at.Month()-1].add(files, size)
		days[at.YearDay()] += files
		if kinds[kind] == nil {
			kinds[kind] = &yearSum{}
		}
		kinds[kind].add(files, size)
	}
	if err = rows.Err(); err != nil {
		return
	}
	best := 0
	for day, files := range days { // the earlier one when two are equal
		if best == 0 || files > days[best] || files == days[best] && day < best {
			best = day
		}
	}
	if best > 0 {
		start := time.Date(year, 1, best, 0, 0, 0, 0, zone)
		busiest = map[string]any{"from": start.Unix(), "to": start.AddDate(0, 0, 1).Unix(), "files": days[best]}
	}
	return
}

// yearChatsOf lists the chats with the most files of a time.
func (a *App) yearChatsOf(ctx context.Context, from, to int64, without []string) ([]map[string]any, int, error) {
	config, err := a.config.Load(ctx)
	if err != nil {
		return nil, 0, err
	}
	groups := configuredGroups(config)
	raw, _ := json.Marshal(without)
	theirs, args := onlyTheirs(ctx, "d.group_id")
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT CAST(d.group_id AS TEXT),COALESCE(MAX(d.group_name),''),COUNT(*),COALESCE(SUM(d.file_size),0)
		FROM downloads d WHERE `+postedOrder+`>=? AND `+postedOrder+`<? AND CAST(d.group_id AS TEXT) NOT IN (SELECT value FROM json_each(?))`+theirs+`
		GROUP BY d.group_id ORDER BY 3 DESC,4 DESC,1`, append([]any{from, to, string(raw)}, args...)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out, all := []map[string]any{}, 0
	for rows.Next() {
		var id, name string
		var sum yearSum
		if err := rows.Scan(&id, &name, &sum.Files, &sum.Size); err != nil {
			return nil, 0, err
		}
		if all++; all <= yearChats {
			out = append(out, map[string]any{"id": id, "name": stringOr(groups[id]["name"], name), "files": sum.Files, "size": sum.Size})
		}
	}
	return out, all, rows.Err()
}

// GET /api/year?year=2026&zone=Asia/Bangkok. Without a year: the latest one
// that is over and has files, else the latest with files.
func (a *App) handleYear(w http.ResponseWriter, r *http.Request) {
	zone, ok := readerZone(w, r)
	if !ok {
		return
	}
	ctx, now := r.Context(), time.Now().In(zone).Year()
	fail := func(err error) bool {
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "database year query failed")
		}
		return err != nil
	}
	year := 0
	if raw := r.URL.Query().Get("year"); raw != "" {
		var err error
		if year, err = strconv.Atoi(raw); err != nil || year < memoriesFirst || year > now {
			writeJSONError(w, http.StatusBadRequest, "year must be one from 2013 to this one")
			return
		}
	}
	years, err := a.yearsWithFiles(ctx, zone)
	if fail(err) {
		return
	}
	if year == 0 {
		year = now
		if i := slices.IndexFunc(years, func(y map[string]any) bool { return y["year"].(int) < now }); i >= 0 {
			year = years[i]["year"].(int)
		}
	}
	from, to := yearBounds(year, zone)
	total, sums, byKind, busiest, err := a.yearOfFiles(ctx, year, zone)
	if fail(err) {
		return
	}
	months := []map[string]any{}
	for i, sum := range sums {
		start := time.Date(year, time.Month(i+1), 1, 0, 0, 0, 0, zone)
		months = append(months, map[string]any{"from": start.Unix(), "to": start.AddDate(0, 1, 0).Unix(), "files": sum.Files, "size": sum.Size})
	}
	kinds, other := []map[string]any{}, yearSum{}
	for kind, sum := range byKind {
		if !slices.Contains([]string{"photo", "video", "audio", "document"}, kind) {
			other.add(sum.Files, sum.Size)
			delete(byKind, kind)
		}
	}
	for _, kind := range []string{"photo", "video", "audio", "document"} {
		if sum := byKind[kind]; sum != nil {
			kinds = append(kinds, map[string]any{"type": galleryFolder(kind), "files": sum.Files, "size": sum.Size})
		}
	}
	if other.Files > 0 {
		kinds = append(kinds, map[string]any{"type": "other", "files": other.Files, "size": other.Size})
	}
	settings := a.memoriesSettings(ctx)
	chats, chatsAll, err := a.yearChatsOf(ctx, from, to, settings.Without)
	if fail(err) {
		return
	}
	files, _, err := a.queryGalleryFiles(r, galleryQuery{memories: true, unsafe: a.nsfwSettings(ctx).Threshold, without: settings.Without, sort: "liked", limit: yearBest, from: from, to: to})
	if fail(err) {
		return
	}
	liked := []map[string]any{}
	for _, f := range files {
		if f["reactions"] != nil {
			liked = append(liked, f)
		}
	}
	out := map[string]any{"year": year, "from": from, "to": to, "years": years, "files": total.Files, "size": total.Size, "months": months, "kinds": kinds,
		"chats": chats, "chatsTotal": chatsAll, "busiest": busiest, "liked": liked}
	if session, _ := auth.SessionFromContext(ctx); session.Role == "admin" {
		written, err := a.writtenBetween(ctx, from, to, settings.Without)
		if fail(err) {
			return
		}
		out["written"] = written
	}
	writeJSON(w, http.StatusOK, out)
}
