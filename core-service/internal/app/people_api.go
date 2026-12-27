package app

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/auth"
)

// Settings → People: who else may look, at which chats and until when. What
// they can reach is in people_routes.go.

const (
	maxPeople      = 200
	maxPersonChats = 2000
)

func registerPeopleRoutes(mux *http.ServeMux, a *App) {
	mux.Handle("GET /api/people", a.requireAdmin(http.HandlerFunc(a.handlePeople)))
	mux.Handle("POST /api/people", a.requireAdmin(http.HandlerFunc(a.handlePersonAdd)))
	mux.Handle("PUT /api/people/{id}", a.requireAdmin(http.HandlerFunc(a.handlePersonChange)))
	mux.Handle("POST /api/people/{id}/code", a.requireAdmin(http.HandlerFunc(a.handlePersonCode)))
	mux.Handle("DELETE /api/people/{id}", a.requireAdmin(http.HandlerFunc(a.handlePersonRemove)))
}

func (a *App) startPersonSession(w http.ResponseWriter, r *http.Request, id int64) bool {
	return a.startSession(w, r, func(ttl time.Duration) (string, error) { return a.sessions.CreateForPerson(r.Context(), id, ttl) })
}

func personError(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "This person is not here (any more)", "code": "NO_PERSON"})
		return
	}
	writeJSONError(w, http.StatusInternalServerError, "Internal error")
}

func (a *App) handlePeople(w http.ResponseWriter, r *http.Request) {
	people, err := a.sessions.People(r.Context())
	if err != nil {
		personError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"people": people})
}

// readPerson takes {name, chats, download, until}.
func readPerson(w http.ResponseWriter, r *http.Request) (auth.Person, bool) {
	body, ok := readAuthBody(w, r)
	if !ok {
		return auth.Person{}, false
	}
	p := auth.Person{Chats: []string{}, Download: body["download"] != false}
	name, _ := body["name"].(string)
	p.Name = strings.Join(strings.Fields(name), " ")
	if p.Name == "" || len([]rune(p.Name)) > 60 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Provide a name of up to 60 characters", "code": "NAME"})
		return p, false
	}
	list, _ := body["chats"].([]any)
	for _, raw := range list {
		if id := strings.TrimSpace(toString(raw)); id != "" && !slices.Contains(p.Chats, id) {
			p.Chats = append(p.Chats, id)
		}
	}
	if len(p.Chats) == 0 || len(p.Chats) > maxPersonChats {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Choose at least one chat", "code": "CHATS"})
		return p, false
	}
	if raw, there := body["until"]; there && raw != nil {
		until, isNumber := raw.(float64)
		if !isNumber || until < 0 || until > 1e14 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "until must be a time in milliseconds, or 0", "code": "UNTIL"})
			return p, false
		}
		p.Until = int64(until)
	}
	return p, true
}

func (a *App) handlePersonAdd(w http.ResponseWriter, r *http.Request) {
	p, ok := readPerson(w, r)
	if !ok {
		return
	}
	people, err := a.sessions.People(r.Context())
	if err != nil {
		personError(w, err)
		return
	}
	if len(people) >= maxPeople {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "There are 200 people already. Remove one first.", "code": "TOO_MANY"})
		return
	}
	id, code, err := a.sessions.AddPerson(r.Context(), p)
	if err != nil {
		personError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "code": code})
}

func (a *App) handlePersonChange(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	p, ok := readPerson(w, r)
	if !ok {
		return
	}
	p.ID = id
	if err := a.sessions.ChangePerson(r.Context(), p); err != nil {
		personError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (a *App) handlePersonCode(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	code, err := a.sessions.NewPersonCode(r.Context(), id)
	if err != nil {
		personError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"code": code})
}

func (a *App) handlePersonRemove(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := a.sessions.RemovePerson(r.Context(), id); err != nil {
		personError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}
