package app

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
)

func registerAutomationRoutes(mux *http.ServeMux, a *App) {
	s := a.automations
	mux.Handle("GET /api/automations", a.requireAdmin(http.HandlerFunc(s.handleList)))
	mux.Handle("POST /api/automations", a.requireAdmin(http.HandlerFunc(s.handleSave)))
	mux.Handle("POST /api/automations/preview", a.requireAdmin(http.HandlerFunc(s.handlePreview)))
	mux.Handle("PUT /api/automations/{id}", a.requireAdmin(http.HandlerFunc(s.handleSave)))
	mux.Handle("DELETE /api/automations/{id}", a.requireAdmin(http.HandlerFunc(s.handleRemove)))
}

func automationError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		writeJSONError(w, http.StatusNotFound, "Automation not found")
	case errors.Is(err, errAutomationsFull):
		writeJSON(w, http.StatusConflict, map[string]any{"error": "There are 50 automations already", "code": "TOO_MANY"})
	default:
		writeJSONError(w, http.StatusInternalServerError, "database automations query failed")
	}
}

func (s *automationService) handleList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.app.db.Reader.QueryContext(r.Context(), `SELECT `+automationColumns+`,handled,last_at,problem FROM tgdl_automations ORDER BY id`)
	if err != nil {
		automationError(w, err)
		return
	}
	defer rows.Close()
	type item struct {
		*automation
		Handled int64  `json:"handled"`
		LastAt  int64  `json:"lastAt"`
		Problem string `json:"problem"` // album, trash, account, people or pictures
	}
	list := []*item{}
	for rows.Next() {
		it := &item{}
		if it.automation, err = scanAutomation(rows, &it.Handled, &it.LastAt, &it.Problem); err != nil {
			automationError(w, err)
			return
		}
		list = append(list, it)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		automationError(w, err)
		return
	}
	days := s.app.trashDays(r.Context())
	people, err := namedPeople(r.Context(), s.app.db.Reader)
	if err != nil {
		automationError(w, err)
		return
	}
	names := []string{}
	for _, p := range people {
		if !slices.ContainsFunc(names, func(n string) bool { return slices.Equal(foldName(n), p.words) }) {
			names = append(names, p.name)
		}
	}
	pictures := s.app.pictureSearch.ready()
	for _, it := range list {
		if len(it.When.People) > 0 && len(peopleCalled(people, it.When.People...)) == 0 {
			it.Problem = "people"
		}
		if it.When.Shows != "" && !pictures {
			it.Problem = "pictures"
		}
		if it.Do.Trash && days == 0 {
			it.Problem = "trash"
		}
		if it.Do.Album != 0 {
			if _, search, err := s.app.album(r.Context(), it.Do.Album); errors.Is(err, errNoAlbum) || search != nil {
				it.Problem = "album"
			}
		}
	}
	s.app.alerts.mu.Lock()
	heard := s.app.alerts.wantsLocked("automation")
	s.app.alerts.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"automations": list, "heard": heard, "trashDays": days, "people": names, "pictures": pictures})
}

// read takes an automation from the body, for {id} the one to replace.
func (s *automationService) read(w http.ResponseWriter, r *http.Request) (*automation, bool) {
	rule := &automation{Enabled: true}
	if decodeBody(w, r, rule) != nil {
		return nil, false
	}
	if r.PathValue("id") != "" {
		id, ok := watchID(w, r)
		if !ok {
			return nil, false
		}
		rule.ID = id
	}
	if problem := rule.clean(); problem != "" {
		writeJSONError(w, http.StatusBadRequest, problem)
		return nil, false
	}
	if rule.Do.Album != 0 {
		_, search, err := s.app.album(r.Context(), rule.Do.Album)
		if err != nil {
			albumError(w, err)
			return nil, false
		}
		if search != nil {
			writeJSONError(w, http.StatusBadRequest, "A saved search picks its files by itself")
			return nil, false
		}
	}
	return rule, true
}

func (s *automationService) handleSave(w http.ResponseWriter, r *http.Request) {
	rule, ok := s.read(w, r)
	if !ok {
		return
	}
	if r.PathValue("id") == "" {
		rule.ID = 0
	}
	if rule.Enabled && rule.Do.Trash && s.app.trashDays(r.Context()) == 0 {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "The trash is switched off", "code": "TRASH_OFF"})
		return
	}
	if err := s.save(r.Context(), rule); err != nil {
		automationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "id": rule.ID})
}

// handlePreview says what an automation is about before it is saved: all
// files that match, and how many of them it would handle right away.
func (s *automationService) handlePreview(w http.ResponseWriter, r *http.Request) {
	rule, ok := s.read(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	again, err := s.prepare(ctx, rule)
	if err == nil {
		err = s.look(ctx, rule)
	}
	if err != nil {
		automationError(w, err)
		return
	}
	var total, bytes, now int64
	where, args := rule.matches()
	if err := s.app.db.Reader.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(d.file_size),0) FROM downloads d WHERE `+where, args...).Scan(&total, &bytes); err != nil {
		automationError(w, err)
		return
	}
	rows, err := s.app.db.Reader.QueryContext(ctx, `SELECT d.id,COALESCE(d.file_name,''),COALESCE(d.file_type,'') FROM downloads d WHERE `+where+` ORDER BY d.id DESC LIMIT 12`, args...)
	if err != nil {
		automationError(w, err)
		return
	}
	defer rows.Close()
	files := []map[string]any{}
	for rows.Next() {
		var id int64
		var name, kind string
		if err := rows.Scan(&id, &name, &kind); err != nil {
			automationError(w, err)
			return
		}
		files = append(files, map[string]any{"id": id, "name": name, "type": kind})
	}
	if err := rows.Err(); err != nil {
		automationError(w, err)
		return
	}
	where, args = rule.due(again)
	if err := s.app.db.Reader.QueryRowContext(ctx, `SELECT COUNT(*) FROM downloads d WHERE `+where, args...).Scan(&now); err != nil {
		automationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"total": total, "bytes": bytes, "now": now, "files": files})
}

func (s *automationService) handleRemove(w http.ResponseWriter, r *http.Request) {
	id, ok := watchID(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	result, err := s.app.db.Writer.ExecContext(r.Context(), `DELETE FROM tgdl_automations WHERE id=?`, id)
	if err == nil {
		if n, _ := result.RowsAffected(); n == 0 {
			err = sql.ErrNoRows
		}
	}
	if err != nil {
		automationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}
