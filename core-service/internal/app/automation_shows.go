package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"

	"github.com/botnick/telegram-media-downloader/core-service/internal/sight"
)

// What an automation says about the picture itself: who is in it, and what it
// shows. How close every file is to a description is worked out once and kept
// while the automation is there, as it runs over all of them again and again.

type closeness struct {
	at    int64 // when the file was looked at
	score float32
}

type shownScores struct {
	query *sight.Query
	files map[int64]closeness
}

type automationSights struct {
	mu    sync.Mutex
	saved map[string]*shownScores // what the automations describe
	tried string                  // what a form asked about last
	try   *shownScores
}

var errNoPictureSearch = errors.New("search by picture is not ready")

const sightChunk = 500

// scores brings how close the files are to the words up to date. The caller
// holds mu.
func (s *automationService) scores(ctx context.Context, words string) (*shownScores, error) {
	v := &s.sights
	known := v.saved[words]
	if known == nil && v.tried == words {
		known = v.try
	}
	if known == nil {
		vector := s.app.pictureSearch.about(words)
		if vector == nil {
			return nil, errNoPictureSearch
		}
		known = &shownScores{query: sight.NewQuery(vector), files: map[int64]closeness{}}
		v.tried, v.try = words, known
	}
	rows, err := s.app.db.Reader.QueryContext(ctx, `SELECT download_id,updated_at FROM tgdl_sights WHERE status=?`, speechDone)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var fresh []int64
	for rows.Next() {
		var id, at int64
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		if one, ok := known.files[id]; !ok || one.at != at {
			fresh = append(fresh, id)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	for part := range slices.Chunk(fresh, sightChunk) {
		if err := s.score(ctx, known, part); err != nil {
			return nil, err
		}
	}
	return known, nil
}

func (s *automationService) score(ctx context.Context, known *shownScores, ids []int64) error {
	list, _ := json.Marshal(ids)
	rows, err := s.app.db.Reader.QueryContext(ctx, `SELECT download_id,updated_at,moments FROM tgdl_sights WHERE +status=? AND download_id IN (SELECT value FROM json_each(?))`, speechDone, string(list))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var one closeness
		var raw []byte
		if err := rows.Scan(&id, &one.at, &raw); err != nil {
			return err
		}
		one.score, _ = known.query.Best(raw)
		known.files[id] = one
	}
	return rows.Err()
}

// look finds who and what the automation is about, for matches.
func (s *automationService) look(ctx context.Context, r *automation) error {
	return errors.Join(s.lookForPeople(ctx, r), s.lookAtPictures(ctx, r))
}

func (s *automationService) lookForPeople(ctx context.Context, r *automation) error {
	r.who = nil
	if len(r.When.People) == 0 {
		return nil
	}
	all, err := namedPeople(ctx, s.app.db.Reader)
	if err != nil {
		return err
	}
	r.who = peopleCalled(all, r.When.People...)
	return nil
}

func (s *automationService) lookAtPictures(ctx context.Context, r *automation) error {
	r.shown = nil
	if r.When.Shows == "" {
		return nil
	}
	s.sights.mu.Lock()
	defer s.sights.mu.Unlock()
	known, err := s.scores(ctx, r.When.Shows)
	if errors.Is(err, errNoPictureSearch) {
		return nil // the settings page says so
	}
	if err != nil {
		return err
	}
	least := sight.Shows(r.When.Alike)
	for id, one := range known.files {
		if one.score >= least {
			r.shown = append(r.shown, id)
		}
	}
	return nil
}

// keepSights forgets descriptions no automation has any more.
func (s *automationService) keepSights(ctx context.Context) error {
	rows, err := s.app.db.Reader.QueryContext(ctx, `SELECT DISTINCT json_extract(spec,'$.when.shows') FROM tgdl_automations WHERE enabled=1 AND COALESCE(json_extract(spec,'$.when.shows'),'')<>''`)
	if err != nil {
		return err
	}
	defer rows.Close()
	v := &s.sights
	v.mu.Lock()
	defer v.mu.Unlock()
	saved := map[string]*shownScores{}
	for rows.Next() {
		var words string
		if err := rows.Scan(&words); err != nil {
			return err
		}
		if known := v.saved[words]; known != nil {
			saved[words] = known
		} else if v.tried == words {
			saved[words] = v.try
		} else if vector := s.app.pictureSearch.about(words); vector != nil {
			saved[words] = &shownScores{query: sight.NewQuery(vector), files: map[int64]closeness{}}
		}
	}
	v.saved, v.tried, v.try = saved, "", nil
	return rows.Err()
}

// renamed keeps automations and saved searches about somebody who got another
// name, unless there is still somebody with the old one, or was somebody with
// the new one: they would be about more people than was asked for.
func (s *automationService) renamed(ctx context.Context, before, after string) error {
	defer poke(s.wake)
	if len(foldName(before)) == 0 || len(foldName(after)) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := namedPeople(ctx, s.app.db.Reader)
	if err != nil || len(peopleCalled(all, before)) > 0 || len(peopleCalled(all, after)) != 1 {
		return err
	}
	if err := s.app.renamedInAlbums(ctx, before, after); err != nil {
		return err
	}
	rows, err := s.app.db.Reader.QueryContext(ctx, `SELECT `+automationColumns+` FROM tgdl_automations ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var changed []*automation
	for rows.Next() {
		r, err := scanAutomation(rows)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(r.When.People, func(n string) bool { return slices.Equal(foldName(n), foldName(before)) })
		if i < 0 {
			continue
		}
		r.When.People[i] = after
		changed = append(changed, r)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, r := range changed {
		spec, err := r.spec()
		if err != nil {
			return err
		}
		if _, err := s.app.db.Writer.ExecContext(ctx, `UPDATE tgdl_automations SET spec=? WHERE id=?`, spec, r.ID); err != nil {
			return err
		}
	}
	return nil
}
