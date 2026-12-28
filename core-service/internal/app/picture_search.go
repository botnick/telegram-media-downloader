package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/botnick/telegram-media-downloader/core-service/internal/frames"
	"github.com/botnick/telegram-media-downloader/core-service/internal/seekbar"
	"github.com/botnick/telegram-media-downloader/core-service/internal/sight"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
)

// Search by what a picture shows: a worker has the built-in engine look at
// photos and at the scenes of videos and keeps what it saw as vectors
// (tgdl_sights). A search turns its words into such a vector, too, and takes
// the closest files.

// pictureViewer is *sight.Engine.
type pictureViewer interface {
	pictureEngine
	Picture(img image.Image) ([]float32, error)
	Words(text string) ([]float32, error)
	Video(ctx context.Context, ffmpeg, path string, seconds float64, progress func(second float64)) ([]sight.Moment, error)
}

// newPictureViewer is replaced in tests.
var newPictureViewer = func(dir string) pictureViewer { return sight.New(dir) }

type pictureSearchService struct {
	*pictureWorker
	viewer pictureViewer

	asking sync.Mutex // guards the last question, which its next page asks again
	words  string
	vector []float32
}

func newPictureSearchService(a *App) *pictureSearchService {
	viewer := newPictureViewer(filepath.Join(a.dataDir, "picture-search"))
	s := &pictureSearchService{pictureWorker: newPictureWorker(a, viewer), viewer: viewer}
	s.key, s.table, s.event, s.title = "picture_search", "tgdl_sights", "picture_search", "Search by picture"
	s.packs = []string{sight.Standard}
	s.files, s.work, s.status, s.answer = sight.Files, s.look, s.view, s.writeStatus
	s.fail = func(ctx context.Context, id int64, model, problem string) error {
		return s.store(ctx, id, speechFailed, model, nil, problem)
	}
	return s
}

func registerPictureSearchRoutes(mux *http.ServeMux, a *App) {
	s := a.pictureSearch
	mux.Handle("GET /api/picture-search", a.requireAdmin(http.HandlerFunc(s.handleGet)))
	mux.Handle("PUT /api/picture-search", a.requireAdmin(http.HandlerFunc(s.handleSave)))
	mux.Handle("DELETE /api/picture-search", a.requireAdmin(http.HandlerFunc(s.handleRemove)))
	mux.Handle("POST /api/picture-search/existing", a.requireAdmin(http.HandlerFunc(s.handleExisting)))
}

func (s *pictureSearchService) view(ctx context.Context) (map[string]any, error) {
	view, err := s.progressView(ctx)
	if err == nil {
		view["ready"] = s.ready()
	}
	return view, err
}

func (s *pictureSearchService) writeStatus(w http.ResponseWriter, _ *http.Request, _ int64) {
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (s *pictureSearchService) look(ctx context.Context, state pictureState, file *pictureJob) error {
	if file.hash != "" {
		var raw []byte
		err := s.app.db.Reader.QueryRowContext(ctx, `SELECT t.moments FROM downloads d JOIN tgdl_sights t ON t.download_id=d.id
			WHERE d.file_hash=? AND d.id<>? AND t.status=? AND t.model=? LIMIT 1`, file.hash, file.id, speechDone, state.model()).Scan(&raw)
		if err == nil {
			return s.store(ctx, file.id, speechDone, state.model(), raw, "")
		}
	}
	path, err := s.app.speech.source(ctx, &file.speechFile)
	if err != nil {
		return err
	}
	if s.app.speech.busy() {
		s.local.Use(1)
	} else {
		s.local.Use(0)
	}
	var seen []sight.Moment
	if file.kind == "video" || file.kind == "gif" {
		ffmpeg := s.ffmpeg()
		if ffmpeg == "" {
			return errors.New("ffmpeg is not installed on the server")
		}
		length, err := seekbar.ProbeDuration(ctx, path)
		if err != nil {
			length = 0 // unknown; ffmpeg decides whether the file is readable
		}
		seen, err = s.viewer.Video(ctx, ffmpeg, path, length, func(second float64) {
			if length > 0 {
				s.progress(file.id, min(99, int(second*100/length)))
			}
		})
		if err != nil && !errors.Is(err, frames.ErrNoPicture) {
			return err
		}
	} else {
		img, err := openPicture(ctx, path, s.ffmpeg())
		if err != nil {
			return err
		}
		vector, err := s.viewer.Picture(img)
		if err != nil {
			return err
		}
		seen = []sight.Moment{{Vector: vector}}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return s.store(ctx, file.id, speechDone, state.model(), sight.Pack(seen), "")
}

func (s *pictureSearchService) store(ctx context.Context, id int64, status, model string, moments []byte, problem string) error {
	_, err := s.app.db.Writer.ExecContext(ctx, `INSERT INTO tgdl_sights(download_id,status,moments,model,error,updated_at) SELECT id,?,?,?,?,? FROM downloads WHERE id=?
		ON CONFLICT(download_id) DO UPDATE SET status=excluded.status,moments=excluded.moments,model=excluded.model,error=excluded.error,updated_at=excluded.updated_at`,
		status, moments, model, truncateRunes(problem, 500), time.Now().UnixMilli(), id)
	if err == nil {
		s.app.hub.Broadcast(ws.Event{Type: "picture_search", Flat: true, Payload: map[string]any{"downloadId": id, "status": status}, Roles: []string{"admin"}})
		poke(s.app.automations.wake)
	}
	return err
}

// ready says whether a search can look at pictures now.
func (s *pictureSearchService) ready() bool {
	s.mu.Lock()
	pack := s.state.Pack
	s.mu.Unlock()
	return pack != "" && len(s.local.Missing(s.files(pack))) == 0
}

// about is what the words of a search describe; nil when that cannot be told.
func (s *pictureSearchService) about(words string) []float32 {
	if !s.ready() {
		return nil
	}
	s.asking.Lock()
	defer s.asking.Unlock()
	if s.words != words {
		vector, err := s.viewer.Words(words)
		if err != nil {
			s.logf("%v", err)
			return nil
		}
		s.words, s.vector = words, vector
	}
	return s.vector
}

var errNotLookedAt = errors.New("this file was not looked at yet")

// shownBy is what a file of the library shows. One that was not looked at yet
// is looked at now, unless it is a video, which takes too long to wait for.
func (s *pictureSearchService) shownBy(ctx context.Context, id int64) ([][]float32, error) {
	read := func() (all [][]float32, err error) {
		var raw []byte
		if err = s.app.db.Reader.QueryRowContext(ctx, `SELECT moments FROM tgdl_sights WHERE download_id=? AND status=?`, id, speechDone).Scan(&raw); err != nil {
			return nil, err
		}
		for _, m := range sight.Unpack(raw) {
			all = append(all, m.Vector)
		}
		return all, nil
	}
	found, err := read()
	if !errors.Is(err, sql.ErrNoRows) {
		return found, err
	}
	if !s.ready() {
		return nil, errNotLookedAt
	}
	job := &pictureJob{speechFile: speechFile{asked: true}}
	err = s.app.db.Reader.QueryRowContext(ctx, `SELECT `+pictureColumns+` FROM downloads d WHERE d.id=? AND d.file_type IN ('photo','sticker')`, id).
		Scan(&job.id, &job.name, &job.hash, &job.path, &job.archive, &job.kind)
	if err != nil {
		return nil, errNotLookedAt
	}
	s.mu.Lock()
	state := s.state
	s.mu.Unlock()
	if err := s.look(ctx, state, job); err != nil {
		return nil, fmt.Errorf("%w: %w", errNotLookedAt, err)
	}
	return read()
}

// A sighting is a file that shows what was asked for.
type sighting struct {
	id    int64
	at    int64 // when, in a video (ms)
	score float32
}

const mostSightings = 200

// Two pictures of the same kind of thing are at least this close, and not much
// less than the closest one.
const (
	pictureLeast = 0.65
	pictureBelow = 0.2
)

// sightings finds the files closest to any of the vectors, best first, among
// those that fit where. words: the vector is of a sentence.
func (a *App) sightings(ctx context.Context, tx *sql.Tx, vectors [][]float32, words bool, where string, args []any) ([]sighting, error) {
	rows, err := tx.QueryContext(ctx, `SELECT t.download_id,t.moments FROM tgdl_sights t JOIN downloads d ON d.id=t.download_id WHERE t.status='done' AND `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	queries := make([]*sight.Query, len(vectors))
	for i, v := range vectors {
		queries[i] = sight.NewQuery(v)
	}
	least, below := float32(pictureLeast), float32(pictureBelow)
	if words {
		least, below = sight.WordsAmong, sight.WordsBelow
	}
	var found []sighting
	var raw sql.RawBytes
	for rows.Next() {
		one := sighting{score: -1}
		if err := rows.Scan(&one.id, &raw); err != nil {
			return nil, err
		}
		for _, q := range queries {
			if score, at := q.Best(raw); score > one.score {
				one.score, one.at = score, at
			}
		}
		if one.score >= least {
			found = append(found, one)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(found, func(a, b sighting) int {
		if a.score != b.score {
			if a.score > b.score {
				return -1
			}
			return 1
		}
		return int(b.id - a.id)
	})
	if len(found) > 0 {
		least = max(least, found[0].score-below)
		found = found[:slices.IndexFunc(append(found, sighting{score: -1}), func(s sighting) bool { return s.score < least })]
	}
	return found[:min(len(found), mostSightings)], nil
}

func sightingIDs(all []sighting) string {
	ids := make([]int64, len(all))
	for i, s := range all {
		ids[i] = s.id
	}
	raw, _ := json.Marshal(ids)
	return string(raw)
}

// withoutWords drops the sightings a search found by its words already.
func withoutWords(ctx context.Context, tx *sql.Tx, all []sighting, where string, args []any) ([]sighting, error) {
	rows, err := tx.QueryContext(ctx, `SELECT d.id FROM downloads d WHERE d.id IN (SELECT value FROM json_each(?)) AND `+where, append([]any{sightingIDs(all)}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	known := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		known[id] = true
	}
	return slices.DeleteFunc(all, func(s sighting) bool { return known[s.id] }), rows.Err()
}

// lesserWords looks at what a search found by its words, before pictures join
// in. Files that only have parts of the words in the middle of others are no
// match for several words: "a cat" is not about education. Those that have them
// in a long text, on a screenshot or in what is said, come after the pictures
// that clearly show it. Languages without spaces are left out of this.
func lesserWords(ctx context.Context, tx *sql.Tx, search string, people []namedPerson, where string, args []any) (none, late []int64, err error) {
	all := searchTerms(strings.ToLower(search))
	var terms []string
	for _, term := range all {
		if len(peopleLike(people, term)) == 0 && !strings.ContainsFunc(term, func(r rune) bool { return !unicode.In(r, unicode.Latin, unicode.Cyrillic, unicode.Greek) }) {
			terms = append(terms, term)
		}
	}
	if len(terms) == 0 {
		return nil, nil, nil
	}
	const most = 3000
	rows, err := tx.QueryContext(ctx, `SELECT d.id,COALESCE(d.file_name,''),COALESCE(d.group_name,'')||' '||COALESCE(d.caption,''),
		COALESCE((SELECT text FROM tgdl_picture_texts WHERE download_id=d.id),'')||' '||COALESCE((SELECT text FROM tgdl_transcripts WHERE download_id=d.id),'')
		FROM downloads d WHERE `+where+` ORDER BY d.id DESC LIMIT ?`, append(slices.Clone(args), most)...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name, said, shown string
		if err := rows.Scan(&id, &name, &said, &shown); err != nil {
			return nil, nil, err
		}
		name, said = strings.ToLower(name), strings.ToLower(name+" "+said)
		lacks := func(text string) bool {
			return slices.ContainsFunc(terms, func(term string) bool { return !beginsWord(text, term) })
		}
		switch {
		case !lacks(said) || len(all) == 1 && strings.Contains(name, terms[0]):
		case len(all) == 1 || !lacks(said+" "+strings.ToLower(shown)):
			late = append(late, id)
		default:
			none = append(none, id)
		}
	}
	return none, late, rows.Err()
}

// afterPictures puts files between the pictures that clearly show what is
// searched for and the rest.
func afterPictures(seen []sighting, late []int64) []sighting {
	have := map[int64]bool{}
	for _, s := range seen {
		have[s.id] = true
	}
	at := slices.IndexFunc(seen, func(s sighting) bool { return s.score < sight.Shows("") })
	if at < 0 {
		at = len(seen)
	}
	var more []sighting
	for _, id := range late {
		if !have[id] {
			more = append(more, sighting{id: id})
		}
	}
	return slices.Insert(seen, at, more...)
}

// beginsWord tells whether a word of the text starts with the term.
func beginsWord(text, term string) bool {
	for at := 0; ; {
		i := strings.Index(text[at:], term)
		if i < 0 {
			return false
		}
		at += i
		if before, _ := utf8.DecodeLastRuneInString(text[:at]); at == 0 || !unicode.IsLetter(before) {
			return true
		}
		at += len(term)
	}
}
