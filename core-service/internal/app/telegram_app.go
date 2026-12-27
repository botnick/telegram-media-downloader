package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/auth"
	"github.com/botnick/telegram-media-downloader/core-service/internal/botapi"
)

// The dashboard inside Telegram: the bot's menu button opens it as a Mini App.
// Telegram hands the page who opened it, signed with the bot's token, and that
// signs in the owner of the connected chat and nobody else. Whoever has the
// bot's token could sign the same, so it is off until switched on with the
// password (and code), and then stands for both steps like a passkey.

const appSignedFor = 10 * time.Minute // the page asks at once; clocks differ

func registerTelegramAppRoutes(mux *http.ServeMux, a *App) {
	limited := newRateLimiter(60, 15*time.Minute)
	mux.Handle("PUT /api/alerts/app", a.twoStepRL.middleware(a.requireAdmin(http.HandlerFunc(a.handleTelegramApp))))
	mux.Handle("POST /api/login/telegram", limited.middleware(http.HandlerFunc(a.handleTelegramLogin)))
}

// canApp: Telegram opens only HTTPS pages, and only one person's chat tells
// who the owner is.
func (s *alertState) canApp() bool {
	return s.linked() && s.ChatID > 0 && strings.HasPrefix(s.Address, "https://")
}

func (s *alertState) appOn() bool { return s.App && s.canApp() }

func (s *alertService) appIsOn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.appOn()
}

// appPage signs in and goes on to the file, if one is given.
func (s *alertState) appPage(file int64) string {
	page := s.Address + "/login.html?app=1"
	if file != 0 {
		page += "&file=" + strconv.FormatInt(file, 10)
	}
	return page
}

// syncApp makes the button beside the message field what the settings say.
func (s *alertService) syncApp(ctx context.Context) error {
	s.mu.Lock()
	state := s.state
	s.mu.Unlock()
	want, text, page := "", "", ""
	if state.appOn() {
		text, page = alertText(state.Lang, "app_button"), state.appPage(0)
		want = text + "|" + page
	}
	if want == state.AppSet || !state.linked() {
		return nil
	}
	token, err := s.openToken(ctx, state.Token)
	if err != nil {
		return err
	}
	client, err := s.client(ctx, token)
	if err != nil {
		return err
	}
	if err := client.SetMenuButton(ctx, state.ChatID, text, page); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Token != state.Token || s.state.ChatID != state.ChatID {
		return nil // another bot meanwhile
	}
	s.state.AppSet = want
	return s.saveLocked(ctx)
}

// dropApp ends signing in from Telegram; the button goes when it can.
func (s *alertService) dropApp(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.state.App {
		return nil
	}
	s.state.App = false
	s.poke()
	return s.saveLocked(ctx)
}

// handleTelegramApp takes {on, password, code}; switching off needs neither.
func (a *App) handleTelegramApp(w http.ResponseWriter, r *http.Request) {
	body, ok := readAuthBody(w, r)
	if !ok {
		return
	}
	on, ok := body["on"].(bool)
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "on must be true or false")
		return
	}
	s := a.alerts
	if !on {
		if err := s.dropApp(r.Context()); err != nil {
			writeJSONError(w, 500, "alert settings could not be saved")
			return
		}
	} else if !a.allowTelegramApp(w, r, body) {
		return
	} else if err := s.syncApp(r.Context()); err != nil {
		if dropped := s.dropApp(r.Context()); dropped != nil {
			a.logf("Telegram app: %v", dropped)
		}
		writeBotError(w, err)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	writeJSON(w, http.StatusOK, s.viewLocked())
}

func (a *App) allowTelegramApp(w http.ResponseWriter, r *http.Request, body map[string]any) bool {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	if !a.adminBothSteps(w, r, body) {
		return false
	}
	s := a.alerts
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.state.canApp() {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "This needs a bot connected to your own chat and a dashboard address that starts with https://", "code": "NO_APP_HERE"})
		return false
	}
	s.state.App, s.state.AppSet = true, "" // also mends a button changed elsewhere
	if err := s.saveLocked(r.Context()); err != nil {
		writeJSONError(w, 500, "alert settings could not be saved")
		return false
	}
	return true
}

var (
	errAppOff      = errors.New("Opening the dashboard in Telegram is switched off")
	errAppLate     = errors.New("This took too long. Close the page and open it again.")
	errAppStranger = errors.New("This Telegram account does not open this dashboard")
)

// handleTelegramLogin takes {data}: what Telegram gave the page, unchanged.
func (a *App) handleTelegramLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Data string `json:"data"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil || body.Data == "" {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	// Reading the bot's token takes configMu itself. It may be
	// switched off until it is held here, so that is looked at again.
	err := a.alerts.openedByOwner(r.Context(), body.Data)
	a.configMu.Lock()
	defer a.configMu.Unlock()
	if !a.readyForSignIn(w, r) {
		return
	}
	if err == nil && !a.alerts.appIsOn() {
		err = errAppOff
	}
	if err != nil {
		switch err {
		case errAppOff:
			writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error(), "code": "APP_OFF"})
		case errAppLate:
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": err.Error(), "code": "APP_LATE"})
		case errAppStranger:
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": err.Error(), "code": "APP_STRANGER"})
		default:
			a.logf("Telegram app: %v", err)
			writeJSONError(w, 500, "Internal error")
		}
		return
	}
	if a.issueSession(w, r, "admin") {
		writeJSON(w, 200, map[string]any{"success": true, "role": "admin"})
	}
}

// openedByOwner is nil when Telegram signed, just now and for this bot, that
// the person of the connected chat opened the page.
func (s *alertService) openedByOwner(ctx context.Context, data string) error {
	s.mu.Lock()
	state := s.state
	s.mu.Unlock()
	if !state.appOn() {
		return errAppOff
	}
	token, err := s.openToken(ctx, state.Token)
	if err != nil {
		return err
	}
	signed, ok := botapi.OpenedBy(token, data)
	if !ok || signed.UserID != state.ChatID {
		return errAppStranger
	}
	if age := s.now().Sub(signed.At); age > appSignedFor || age < -appSignedFor {
		return errAppLate
	}
	return nil
}

// readyForSignIn answers the request itself while there is nothing to sign in
// to. Called with configMu held.
func (a *App) readyForSignIn(w http.ResponseWriter, r *http.Request) bool {
	config, err := a.config.Load(r.Context())
	if err != nil {
		writeJSONError(w, 500, "Internal error")
		return false
	}
	web, _ := config["web"].(map[string]any)
	if !auth.IsConfigured(config) || !webBoolValue(web, "enabled", true) {
		writeJSON(w, 503, map[string]any{"error": "Web dashboard not initialised. Run `tgdl-server setup --password-stdin`.", "setupRequired": true})
		return false
	}
	return true
}
