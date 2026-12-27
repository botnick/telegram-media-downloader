package app

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

func registerHookRoutes(mux *http.ServeMux, a *App) {
	s := a.hooks
	mux.Handle("GET /api/webhooks", a.requireAdmin(http.HandlerFunc(s.handleList)))
	mux.Handle("POST /api/webhooks", a.requireAdmin(http.HandlerFunc(s.handleSave)))
	mux.Handle("PUT /api/webhooks/{id}", a.requireAdmin(http.HandlerFunc(s.handleSave)))
	mux.Handle("DELETE /api/webhooks/{id}", a.requireAdmin(http.HandlerFunc(s.handleRemove)))
	mux.Handle("POST /api/webhooks/test", a.requireAdmin(http.HandlerFunc(s.handleTest)))
}

// view is what the dashboard sees; addresses and keys never leave the server.
func (t *hookTarget) view() map[string]any {
	return map[string]any{"id": t.ID, "name": t.Name, "kind": t.Kind, "host": t.Host, "hasKey": t.HasKey, "enabled": t.Enabled, "events": t.Events,
		"chats": t.Chats, "pictures": t.Pictures, "lastSentAt": t.LastSent, "lastError": t.LastErr, "waiting": len(t.Outbox)}
}

func (s *hookService) handleList(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []map[string]any{}
	for _, t := range s.targets {
		out = append(out, t.view())
	}
	writeJSON(w, http.StatusOK, map[string]any{"webhooks": out})
}

type hookBody struct {
	ID       string          `json:"id"` // for a test of a saved one
	Name     *string         `json:"name"`
	Kind     string          `json:"kind"`
	URL      string          `json:"url"`   // empty keeps the saved one
	Token    *string         `json:"token"` // null keeps the saved one
	Enabled  *bool           `json:"enabled"`
	Events   map[string]bool `json:"events"`
	Chats    *[]string       `json:"chats"`
	Pictures *bool           `json:"pictures"`
	Lang     string          `json:"lang"`
	Timezone string          `json:"timezone"`
}

// checkHookURL returns the address as it is stored and the part to show.
func checkHookURL(kind, raw string) (address, host, problem string) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" {
		return "", "", "BAD_URL"
	}
	u.Fragment = ""
	name := strings.ToLower(u.Hostname())
	switch kind {
	case "discord":
		known := name == "discord.com" || name == "discordapp.com" || strings.HasSuffix(name, ".discord.com") || strings.HasSuffix(name, ".discordapp.com")
		if !known || u.Scheme != "https" || !strings.HasPrefix(u.Path, "/api/") || !strings.Contains(u.Path, "/webhooks/") {
			return "", "", "NOT_DISCORD"
		}
	case "ntfy":
		if topic := strings.Trim(u.Path, "/"); topic == "" {
			return "", "", "NO_TOPIC"
		}
	}
	return u.String(), u.Host, ""
}

// resolve turns a request into a target and its address.
func (s *hookService) resolve(w http.ResponseWriter, r *http.Request, body hookBody, id string) (hookTarget, hookAddress, bool) {
	fail := func(status int, code, text string) (hookTarget, hookAddress, bool) {
		writeJSON(w, status, map[string]any{"error": text, "code": code})
		return hookTarget{}, hookAddress{}, false
	}
	t := hookTarget{Kind: body.Kind, Enabled: true, Lang: "en", Events: map[string]bool{"files": true, "problems": body.Kind != "jellyfin", "daily": false, "gone": false, "unsent": false, "automation": body.Kind != "jellyfin"}, Chats: []string{}}
	var address hookAddress
	if id != "" {
		s.mu.Lock()
		saved := s.find(id)
		if saved != nil {
			t = *saved
			t.Events = map[string]bool{}
			for name, on := range saved.Events {
				t.Events[name] = on
			}
		}
		s.mu.Unlock()
		if saved == nil {
			return fail(http.StatusNotFound, "GONE", "No such webhook")
		}
		var err error
		if address, err = s.open(r.Context(), t.Secret); err != nil && body.URL == "" {
			return fail(http.StatusUnprocessableEntity, "BAD_URL", "The saved address cannot be read; enter it again")
		}
	} else if !slices.Contains(hookKinds, body.Kind) {
		return fail(http.StatusBadRequest, "BAD_KIND", "kind must be discord, ntfy, jellyfin or json")
	}
	if strings.TrimSpace(body.URL) != "" || id == "" {
		clean, host, problem := checkHookURL(t.Kind, body.URL)
		if problem != "" {
			return fail(http.StatusBadRequest, problem, "The address is not valid for this kind")
		}
		if previous, err := url.Parse(address.URL); id != "" && body.Token == nil && (err != nil || previous.Host != host) {
			address.Token = "" // a key belongs to the server it was made for
		}
		address.URL, t.Host = clean, host
	}
	if body.Token != nil {
		address.Token = strings.TrimSpace(*body.Token)
	}
	if strings.ContainsAny(address.Token, "\"\r\n") || len(address.Token) > 500 {
		return fail(http.StatusBadRequest, "BAD_TOKEN", "The key is not valid")
	}
	if t.Kind == "jellyfin" && address.Token == "" {
		return fail(http.StatusBadRequest, "NO_TOKEN", "Jellyfin needs an API key")
	}
	if body.Name != nil {
		t.Name = strings.Join(strings.Fields(*body.Name), " ")
	}
	if utf8.RuneCountInString(t.Name) > 60 {
		return fail(http.StatusBadRequest, "BAD_NAME", "The name is too long")
	}
	if t.Name == "" {
		t.Name = map[string]string{"discord": "Discord", "ntfy": "ntfy", "jellyfin": "Jellyfin", "json": t.Host}[t.Kind]
	}
	for name, on := range body.Events {
		if !slices.Contains(hookEvents, name) {
			return fail(http.StatusBadRequest, "BAD_EVENT", "unknown event: "+name)
		}
		t.Events[name] = on
	}
	if body.Enabled != nil {
		t.Enabled = *body.Enabled
	}
	if body.Chats != nil {
		if len(*body.Chats) > 1000 {
			return fail(http.StatusBadRequest, "BAD_CHATS", "Too many chats")
		}
		t.Chats = append([]string{}, *body.Chats...)
	}
	if body.Pictures != nil {
		t.Pictures = *body.Pictures
	}
	if alertTexts[body.Lang] != nil {
		t.Lang = body.Lang
	}
	return t, address, true
}

func (s *hookService) handleSave(w http.ResponseWriter, r *http.Request) {
	var body hookBody
	if decodeBody(w, r, &body) != nil {
		return
	}
	id := r.PathValue("id")
	t, address, ok := s.resolve(w, r, body, id)
	if !ok {
		return
	}
	fail := func() { writeJSONError(w, http.StatusInternalServerError, "The webhook could not be saved") }
	sealed, err := s.seal(r.Context(), address)
	if err != nil {
		fail()
		return
	}
	if t.wants("problems") || t.wants("daily") {
		s.app.alerts.hookAdded(r.Context(), body.Timezone)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	saved := s.find(id)
	if saved == nil {
		if id != "" {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "No such webhook", "code": "GONE"})
			return
		}
		if len(s.targets) >= hooksMax {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "Too many webhooks", "code": "TOO_MANY"})
			return
		}
		random, err := randomID()
		if err != nil {
			fail()
			return
		}
		saved = &hookTarget{ID: random[:12]}
		s.targets = append(s.targets, saved)
		saved.Cursor = -1
	}
	// Files that came while it was off, or before it existed, are old news.
	if saved.Cursor < 0 || !saved.wants("files") && t.wants("files") {
		if err := s.app.db.Reader.QueryRowContext(r.Context(), `SELECT COALESCE(MAX(id),0) FROM downloads`).Scan(&saved.Cursor); err != nil {
			saved.Cursor = 0
			fail()
			return
		}
	}
	saved.Name, saved.Kind, saved.Host, saved.Enabled, saved.Events, saved.Chats, saved.Pictures, saved.Lang = t.Name, t.Kind, t.Host, t.Enabled, t.Events, t.Chats, t.Pictures, t.Lang
	saved.HasKey = address.Token != ""
	saved.Secret, saved.Next, saved.Attempts, saved.LastErr = sealed, 0, 0, ""
	if !saved.Enabled {
		saved.Outbox = nil
	}
	if err := s.saveLocked(r.Context()); err != nil {
		fail()
		return
	}
	s.poke()
	writeJSON(w, http.StatusOK, saved.view())
}

func (s *hookService) handleRemove(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := r.PathValue("id")
	s.targets = slices.DeleteFunc(s.targets, func(t *hookTarget) bool { return t.ID == id })
	if err := s.saveLocked(r.Context()); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "The webhook could not be removed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

// handleTest sends a test with the values of the form, saved or not.
func (s *hookService) handleTest(w http.ResponseWriter, r *http.Request) {
	var body hookBody
	if decodeBody(w, r, &body) != nil {
		return
	}
	t, address, ok := s.resolve(w, r, body, body.ID)
	if !ok {
		return
	}
	err := s.send(r.Context(), t, address, "test", alertText(t.Lang, "test"), false, nil)
	if body.ID != "" && body.URL == "" && body.Token == nil {
		s.mu.Lock()
		if saved := s.find(body.ID); saved != nil {
			if err == nil {
				saved.LastErr, saved.LastSent, saved.Next, saved.Attempts = "", s.now().UnixMilli(), 0, 0
				s.poke()
			} else {
				saved.LastErr = err.Error()
			}
			_ = s.saveLocked(r.Context())
		}
		s.mu.Unlock()
	}
	if err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error(), "code": "FAILED"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "at": time.Now().UnixMilli()})
}
