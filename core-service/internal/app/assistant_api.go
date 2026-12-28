package app

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/llm"
)

func registerAssistantRoutes(mux *http.ServeMux, a *App) {
	s := a.assistant
	mux.Handle("GET /api/assistant", a.requireAdmin(http.HandlerFunc(s.handleGet)))
	mux.Handle("PUT /api/assistant", a.requireAdmin(http.HandlerFunc(s.handleSave)))
	mux.Handle("PUT /api/assistant/services/{id}", a.requireAdmin(http.HandlerFunc(s.handleConnect)))
	mux.Handle("DELETE /api/assistant/services/{id}", a.requireAdmin(http.HandlerFunc(s.handleDisconnect)))
	mux.Handle("POST /api/assistant/ask", a.requireAdmin(http.HandlerFunc(s.handleAsk)))
	mux.Handle("POST /api/assistant/summary", a.requireAdmin(http.HandlerFunc(s.handleSummary)))
	mux.Handle("POST /api/assistant/translate", a.requireAdmin(http.HandlerFunc(s.handleTranslate)))
}

func assistantHost(address string) string {
	if u, err := url.Parse(address); err == nil {
		return u.Host
	}
	return address
}

// assistantServer is who gets a key: also http and https are not the same.
func assistantServer(address string) string {
	scheme, _, _ := strings.Cut(address, "://")
	return scheme + "://" + assistantHost(address)
}

// view is what the dashboard sees; the keys never leave the server.
func (s *assistantService) view() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	services := []map[string]any{}
	add := func(id, name string) {
		one := map[string]any{"id": id, "name": name, "connected": false}
		if i := slices.IndexFunc(s.state.Engines, func(e assistantEngine) bool { return e.ID == id }); i >= 0 {
			e := s.state.Engines[i]
			model := e.Model
			if model == "" && len(e.Models) > 0 {
				model = e.Models[0]
			}
			one["url"] = e.URL
			one["connected"], one["model"], one["chosen"], one["host"], one["account"], one["problem"] = true, model, e.Model != "", assistantHost(e.URL), e.Account, s.trouble[id]
		}
		services = append(services, one)
	}
	for _, service := range llm.Services {
		add(service.ID, service.Name)
	}
	add(llm.Custom, "")
	models := []map[string]any{}
	if llm.Runs() {
		for _, pack := range llm.Packs() {
			title, download, memory := llm.About(pack)
			models = append(models, map[string]any{"pack": pack, "name": title, "size": download, "memory": memory})
		}
	}
	return map[string]any{
		"on": s.state.on(), "local": s.state.Local, "private": s.state.Private, "models": models, "services": services,
		"download": s.fetch, "localReady": s.state.Local != "" && len(s.local.Missing(llm.Files(s.state.Local))) == 0, "localProblem": s.trouble[assistantLocal],
	}
}

func (s *assistantService) handleGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.view())
}

const assistantNotSaved = "the settings could not be saved"

func (s *assistantService) handleSave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Local   *string `json:"local"`
		Private *bool   `json:"private"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		return
	}
	if body.Local != nil && *body.Local != "" && llm.Files(*body.Local) == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "there is no such model for this computer", "code": "BAD_MODEL"})
		return
	}
	s.mu.Lock()
	if body.Private != nil {
		s.state.Private = *body.Private
	}
	changed := body.Local != nil && *body.Local != s.state.Local
	if changed {
		s.state.Local = *body.Local
		if s.stop != nil {
			s.stop()
		}
		s.waits, s.retryAt = 0, time.Time{}
		delete(s.trouble, assistantLocal)
	}
	pack, err := s.state.Local, s.saveLocked(r.Context())
	s.mu.Unlock()
	if changed {
		if gone := s.local.Keep(pack); gone != nil {
			s.logf("%v", gone)
		}
		poke(s.wake)
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, assistantNotSaved)
		return
	}
	writeJSON(w, http.StatusOK, s.view())
}

var cloudflareAccount = regexp.MustCompile(`^[0-9a-f]{32}$`)

// handleConnect tries a service with a short question before it is saved.
func (s *assistantService) handleConnect(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key     *string `json:"key"` // null keeps the saved one
		Account string  `json:"account"`
		URL     string  `json:"url"`
		Model   string  `json:"model"` // empty: chosen here
	}
	if err := decodeBody(w, r, &body); err != nil {
		return
	}
	fail := func(status int, code, text string, more ...any) {
		answer := map[string]any{"error": text, "code": code}
		if len(more) > 0 {
			answer["models"] = more[0]
		}
		writeJSON(w, status, answer)
	}
	e := assistantEngine{ID: r.PathValue("id"), Account: strings.TrimSpace(body.Account), Model: strings.TrimSpace(body.Model)}
	service, known := llm.Find(e.ID)
	if !known && e.ID != llm.Custom {
		fail(http.StatusNotFound, "GONE", "no such service")
		return
	}
	if !known {
		var err error
		if e.URL, err = llm.Address(body.URL); err != nil {
			fail(http.StatusBadRequest, "BAD_URL", err.Error())
			return
		}
	}
	if e.ID == "cloudflare" && !cloudflareAccount.MatchString(e.Account) {
		fail(http.StatusBadRequest, "BAD_ACCOUNT", "the account ID has 32 letters and digits")
		return
	}
	key := ""
	if body.Key != nil {
		key = strings.TrimSpace(*body.Key)
	} else {
		for _, saved := range s.copyState().Engines {
			// A key belongs to the server it was made for.
			if saved.ID == e.ID && assistantServer(saved.URL) == assistantServer(e.URL) {
				key, _ = s.open(r.Context(), saved.Key)
			}
		}
	}
	if known && key == "" || len(key) > 1000 || strings.ContainsAny(key, "\r\n") || len(e.Model) > 200 {
		fail(http.StatusBadRequest, "BAD_KEY", "enter the key of the service")
		return
	}
	engine, service := s.connect(e, key)
	ctx, cancel := context.WithTimeout(r.Context(), 50*time.Second)
	defer cancel()
	list, err := engine.Models(ctx)
	if err != nil && !known && e.Model == "" {
		s.failConnect(w, err)
		return
	}
	models := []string{e.Model}
	if e.Model == "" {
		if !known {
			names := []string{}
			for _, m := range list {
				names = append(names, m.ID)
			}
			if len(names) != 1 {
				fail(http.StatusConflict, "CHOOSE_MODEL", "choose a model", names)
				return
			}
			e.Model, models = names[0], names
		} else {
			e.Models, e.At = service.Pick(list), time.Now().Unix()
			models = e.Models
		}
	}
	for _, model := range models {
		engine.Model = model
		_, err = engine.Chat(ctx, llm.Ask{Messages: []llm.Message{{Role: "user", Text: "Say OK."}}, Most: 400})
		var p *llm.Problem
		if err == nil || !errors.As(err, &p) || p.Status == http.StatusUnauthorized || p.Status == http.StatusForbidden || ctx.Err() != nil {
			break
		}
	}
	// A good key whose free allowance is used up is a good key.
	var p *llm.Problem
	if err != nil && (!errors.As(err, &p) || p.Status != http.StatusTooManyRequests) {
		s.failConnect(w, err)
		return
	}
	if e.Key, err = s.seal(r.Context(), key); err != nil {
		writeJSONError(w, http.StatusInternalServerError, assistantNotSaved)
		return
	}
	s.mu.Lock()
	order := func(id string) int {
		at := slices.IndexFunc(llm.Services, func(s llm.Service) bool { return s.ID == id })
		if at < 0 {
			return len(llm.Services)
		}
		return at
	}
	engines := slices.DeleteFunc(slices.Clone(s.state.Engines), func(old assistantEngine) bool { return old.ID == e.ID })
	engines = append(engines, e)
	slices.SortFunc(engines, func(a, b assistantEngine) int { return order(a.ID) - order(b.ID) })
	s.state.Engines = engines
	s.clearLocked(e.ID)
	err = s.saveLocked(r.Context())
	s.mu.Unlock()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, assistantNotSaved)
		return
	}
	writeJSON(w, http.StatusOK, s.view())
}

func (s *assistantService) failConnect(w http.ResponseWriter, err error) {
	var p *llm.Problem
	if !errors.As(err, &p) {
		p = &llm.Problem{Message: "no answer in time"}
	}
	code := "REFUSED"
	switch p.Status {
	case 0:
		code = "UNREACHABLE"
	case http.StatusUnauthorized, http.StatusForbidden:
		code = "BAD_KEY"
	case http.StatusBadRequest: // what Google says
		if strings.Contains(strings.ToLower(p.Message), "api key") {
			code = "BAD_KEY"
		}
	}
	writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": p.Error(), "code": code})
}

func (s *assistantService) clearLocked(id string) {
	delete(s.trouble, id)
	maps.DeleteFunc(s.takes, func(name string, _ int) bool { return strings.HasPrefix(name, id+"|") })
	for name := range s.resting {
		if name == id || strings.HasPrefix(name, id+"|") {
			delete(s.resting, name)
		}
	}
}

func (s *assistantService) handleDisconnect(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	s.state.Engines = slices.DeleteFunc(slices.Clone(s.state.Engines), func(e assistantEngine) bool { return e.ID == id })
	s.clearLocked(id)
	err := s.saveLocked(r.Context())
	s.mu.Unlock()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, assistantNotSaved)
		return
	}
	writeJSON(w, http.StatusOK, s.view())
}

// events sends an answer while it is written, one JSON object on each line.
type events struct {
	w    http.ResponseWriter
	send *http.ResponseController
}

func newEvents(w http.ResponseWriter) *events {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	return &events{w: w, send: http.NewResponseController(w)}
}

func (e *events) emit(kind string, fields map[string]any) {
	out := map[string]any{"type": kind}
	for k, v := range fields {
		out[k] = v
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return
	}
	_, _ = e.w.Write(append(append([]byte("data: "), raw...), '\n', '\n'))
	_ = e.send.Flush()
}

func (e *events) problem(err error) {
	code := "FAILED"
	switch {
	case errors.Is(err, errNoAssistant):
		code = "NO_MODEL"
	case errors.Is(err, errAssistantBusy):
		code = "BUSY"
	}
	e.emit("error", map[string]any{"code": code})
}
