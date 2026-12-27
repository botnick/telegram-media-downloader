package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/auth"
)

// API tokens let another program in without the dashboard password: the
// browser button, a phone shortcut, a script. Each has a name and can be
// taken back on its own. Only the hash is stored.
const (
	tokensKey    = "api_tokens"
	tokenPrefix  = "tgdl_"
	maxTokens    = 50
	tokenUseStep = 10 * time.Minute // how exact "last used" is
)

// What a token may do.
const (
	scopeSave = "save" // hand over posts and ask which are here
	scopeRead = "read" // what a guest sees
	scopeFull = "full" // everything but settings, passwords and tokens
)

type apiToken struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Scope    string `json:"scope"`
	Hash     string `json:"hash,omitempty"`
	Created  int64  `json:"created"`
	LastUsed int64  `json:"lastUsed"`
}

type tokenStore struct {
	mu     sync.Mutex
	loaded bool
	list   []apiToken
}

func registerTokenRoutes(mux *http.ServeMux, a *App) {
	mux.Handle("GET /api/tokens", a.requireAdmin(http.HandlerFunc(a.handleTokens)))
	mux.Handle("POST /api/tokens", a.requireAdmin(http.HandlerFunc(a.handleTokenCreate)))
	mux.Handle("DELETE /api/tokens/{id}", a.requireAdmin(http.HandlerFunc(a.handleTokenDelete)))
}

func (a *App) loadTokensLocked(ctx context.Context) error {
	if a.tokens.loaded {
		return nil
	}
	var raw string
	err := a.db.Reader.QueryRowContext(ctx, `SELECT value FROM kv WHERE key=?`, tokensKey).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var list []apiToken
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &list); err != nil {
			return err
		}
	}
	a.tokens.list, a.tokens.loaded = list, true
	return nil
}

func (a *App) saveTokensLocked(ctx context.Context, list []apiToken) error {
	raw, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if _, err = a.db.Writer.ExecContext(ctx, `INSERT INTO kv(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, tokensKey, string(raw), time.Now().UnixMilli()); err != nil {
		return err
	}
	a.tokens.list = list
	return nil
}

func bearerToken(r *http.Request) string {
	scheme, value, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if value = strings.TrimSpace(value); !ok || !strings.EqualFold(scheme, "Bearer") || !strings.HasPrefix(value, tokenPrefix) {
		return ""
	}
	return value
}

// tokenScope gives what a token may do; "" for one that is not known.
func (a *App) tokenScope(ctx context.Context, token string) (string, error) {
	sum := sha256.Sum256([]byte(token))
	hash := []byte(hex.EncodeToString(sum[:]))
	a.tokens.mu.Lock()
	defer a.tokens.mu.Unlock()
	if err := a.loadTokensLocked(ctx); err != nil {
		return "", err
	}
	for i, t := range a.tokens.list {
		if subtle.ConstantTimeCompare([]byte(t.Hash), hash) != 1 {
			continue
		}
		if now := time.Now(); now.Sub(time.UnixMilli(t.LastUsed)) > tokenUseStep {
			list := slices.Clone(a.tokens.list)
			list[i].LastUsed = now.UnixMilli()
			// Only information: a busy database must not turn the token away.
			if err := a.saveTokensLocked(ctx, list); err != nil {
				a.logf("API token: %v", err)
			}
		}
		return t.Scope, nil
	}
	return "", nil
}

// tokenAllowed keeps a token out of what controls access itself, whatever it
// may do otherwise: a leaked one must not be able to make itself permanent.
func tokenAllowed(scope string, r *http.Request) bool {
	p := r.URL.Path
	switch scope {
	case scopeSave:
		return p == "/api/save" || p == "/api/save/have"
	case scopeRead:
		return guestAllowed(r) && p != "/api/logout" || r.Method == http.MethodGet && strings.HasPrefix(p, "/files/")
	case scopeFull:
		if isAuthRoute(p) || p == "/api/logout" || mutatingMethod(r.Method) && p == "/api/config" {
			return false
		}
		for _, pre := range []string{"/api/auth/", "/api/tokens", "/api/people", "/api/webhooks", "/api/maintenance/session", "/api/accounts/auth"} {
			if strings.HasPrefix(p, pre) {
				return false
			}
		}
		return true
	}
	return false
}

// tokenRequest signs a request in with its token. It answers the request
// itself when it returns nil.
func (a *App) tokenRequest(w http.ResponseWriter, r *http.Request, token string) *http.Request {
	scope, err := a.tokenScope(r.Context(), token)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Internal error")
		return nil
	}
	if scope == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "This token is not valid (any more)", "code": "BAD_TOKEN"})
		return nil
	}
	if !tokenAllowed(scope, r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "This token may not do that", "code": "TOKEN_SCOPE"})
		return nil
	}
	role := "admin"
	if scope == scopeRead {
		role = "guest"
	}
	return r.WithContext(auth.WithSession(r.Context(), auth.Session{Role: role}))
}

func publicToken(t apiToken) apiToken { t.Hash = ""; return t }

func (a *App) handleTokens(w http.ResponseWriter, r *http.Request) {
	a.tokens.mu.Lock()
	defer a.tokens.mu.Unlock()
	if err := a.loadTokensLocked(r.Context()); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Internal error")
		return
	}
	out := make([]apiToken, 0, len(a.tokens.list))
	for _, t := range a.tokens.list {
		out = append(out, publicToken(t))
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": out})
}

func (a *App) handleTokenCreate(w http.ResponseWriter, r *http.Request) {
	body, ok := readAuthBody(w, r)
	if !ok {
		return
	}
	name, _ := body["name"].(string)
	scope, _ := body["scope"].(string)
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 60 {
		writeJSONError(w, http.StatusBadRequest, "Provide a name of up to 60 characters")
		return
	}
	if scope != scopeSave && scope != scopeRead && scope != scopeFull {
		writeJSONError(w, http.StatusBadRequest, "scope must be save, read or full")
		return
	}
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Internal error")
		return
	}
	token := tokenPrefix + base64.RawURLEncoding.EncodeToString(raw[:])
	sum := sha256.Sum256([]byte(token))
	id, err := randomID()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Internal error")
		return
	}
	entry := apiToken{ID: id, Name: name, Scope: scope, Hash: hex.EncodeToString(sum[:]), Created: time.Now().UnixMilli()}
	a.tokens.mu.Lock()
	defer a.tokens.mu.Unlock()
	if err := a.loadTokensLocked(r.Context()); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Internal error")
		return
	}
	if len(a.tokens.list) >= maxTokens {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "Remove a token first: 50 is the most", "code": "TOO_MANY"})
		return
	}
	if err := a.saveTokensLocked(r.Context(), append(slices.Clone(a.tokens.list), entry)); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Internal error")
		return
	}
	// The only time the token itself is shown.
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "entry": publicToken(entry)})
}

func (a *App) handleTokenDelete(w http.ResponseWriter, r *http.Request) {
	a.tokens.mu.Lock()
	defer a.tokens.mu.Unlock()
	if err := a.loadTokensLocked(r.Context()); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Internal error")
		return
	}
	id := r.PathValue("id")
	left := slices.DeleteFunc(slices.Clone(a.tokens.list), func(t apiToken) bool { return t.ID == id })
	if len(left) == len(a.tokens.list) {
		writeJSONError(w, http.StatusNotFound, "No such token")
		return
	}
	if err := a.saveTokensLocked(r.Context(), left); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}
