package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/botapi"
)

func registerAlertRoutes(mux *http.ServeMux, a *App) {
	s := a.alerts
	mux.Handle("GET /api/alerts", a.requireAdmin(http.HandlerFunc(s.handleGet)))
	mux.Handle("PUT /api/alerts", a.requireAdmin(http.HandlerFunc(s.handleSave)))
	mux.Handle("DELETE /api/alerts", a.requireAdmin(http.HandlerFunc(s.handleRemove)))
	mux.Handle("POST /api/alerts/bot", a.requireAdmin(http.HandlerFunc(s.handleBot)))
	mux.Handle("POST /api/alerts/link", a.requireAdmin(http.HandlerFunc(s.handleLink)))
	mux.Handle("POST /api/alerts/test", a.requireAdmin(http.HandlerFunc(s.handleTest)))
}

// viewLocked is what the dashboard sees; the token never leaves the server.
func (s *alertService) viewLocked() map[string]any {
	return map[string]any{
		"linked": s.state.linked(), "botUsername": s.state.BotUsername, "chatName": s.state.ChatName,
		"enabled": s.state.Enabled, "events": maps.Clone(s.state.Events), "diskGB": s.state.DiskGB,
		"dailyTime": s.state.DailyTime, "timezone": s.state.Timezone, "lang": s.state.Lang,
		"save": s.state.Save, "saveError": s.state.SaveError, "canSave": s.state.ChatID > 0, "address": s.state.Address,
		"app": s.state.appOn(), "canApp": s.state.canApp(),
		"lastSentAt": s.state.LastSentAt, "lastError": s.state.LastError, "waiting": len(s.state.Outbox),
		"digests": slices.AppendSeq([]string{}, maps.Keys(s.state.Digests)),
	}
}

func (s *alertService) handleGet(w http.ResponseWriter, r *http.Request) {
	chats := s.digestView(r.Context())
	s.mu.Lock()
	view := s.viewLocked()
	s.mu.Unlock()
	view["digestChats"] = chats
	writeJSON(w, http.StatusOK, view)
}

type alertSettings struct {
	Enabled   *bool           `json:"enabled"`
	Events    map[string]bool `json:"events"`
	DiskGB    *float64        `json:"diskGB"`
	DailyTime *string         `json:"dailyTime"`
	Timezone  *string         `json:"timezone"`
	Lang      *string         `json:"lang"`
	Save      *bool           `json:"save"`
	Address   *string         `json:"address"`
	Digests   map[string]bool `json:"digests"` // chat: summed up once a day
}

func (p alertSettings) problem() string {
	for name := range p.Events {
		if !slices.Contains(alertEvents, name) {
			return "unknown alert: " + name
		}
	}
	for chat := range p.Digests {
		if chat == "" || len(chat) > 40 {
			return "digests needs the IDs of chats"
		}
	}
	if p.DiskGB != nil && (*p.DiskGB < 0 || *p.DiskGB > maxMinFreeGB) {
		return "diskGB must be a number from 0 to 1048576"
	}
	if p.DailyTime != nil {
		if _, err := time.Parse("15:04", *p.DailyTime); err != nil || len(*p.DailyTime) != 5 {
			return "dailyTime must look like 09:00"
		}
	}
	if p.Timezone != nil {
		if _, err := time.LoadLocation(*p.Timezone); err != nil || *p.Timezone == "" || *p.Timezone == "Local" {
			return "unknown time zone"
		}
	}
	if p.Lang != nil && alertTexts[*p.Lang] == nil {
		return "unknown language"
	}
	if p.Address != nil && *p.Address != "" {
		u, err := url.Parse(*p.Address)
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(*p.Address) > 300 {
			return "address must look like https://media.example.com"
		}
	}
	return ""
}

func (p alertSettings) apply(state *alertState) {
	if p.Enabled != nil {
		state.Enabled = *p.Enabled
	}
	for name, on := range p.Events {
		state.Events[name] = on
	}
	if p.DiskGB != nil {
		state.DiskGB = *p.DiskGB
	}
	if p.DailyTime != nil {
		state.DailyTime = *p.DailyTime
	}
	if p.Timezone != nil {
		state.Timezone = *p.Timezone
	}
	if p.Lang != nil {
		state.Lang = *p.Lang
	}
	if p.Address != nil {
		address, _, _ := strings.Cut(*p.Address, "#")
		state.Address = strings.TrimRight(address, "/")
	}
}

func (s *alertService) handleSave(w http.ResponseWriter, r *http.Request) {
	var patch alertSettings
	if err := decodeBody(w, r, &patch); err != nil {
		return
	}
	if problem := patch.problem(); problem != "" {
		writeJSONError(w, http.StatusBadRequest, problem)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	wasBackup := s.state.wants("backup")
	before := s.state
	patch.apply(&s.state)
	if s.state.Address != before.Address {
		// The page at the address signs the owner in, so another one is
		// switched on with the password again.
		s.state.App = false
	}
	if s.state.DiskGB != before.DiskGB {
		delete(s.state.Active, "disk_low") // judged again by the new limit
	}
	if s.state.DailyTime != before.DailyTime || s.state.Timezone != before.Timezone {
		s.restartDailyLocked()
	}
	for chat, on := range patch.Digests {
		s.setDigestLocked(chat, on)
	}
	if patch.Save != nil {
		s.setSaveLocked(*patch.Save)
	}
	if !s.state.Enabled {
		s.state.Outbox, s.state.LastError = nil, ""
	}
	if !wasBackup && s.state.wants("backup") {
		s.state.BackupSince = s.now().UnixMilli() // failures while it was off stay quiet
	}
	if err := s.saveLocked(r.Context()); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "alert settings could not be saved")
		return
	}
	s.poke() // the bot's button follows the address and the language
	writeJSON(w, http.StatusOK, s.viewLocked())
}

func (s *alertService) handleRemove(w http.ResponseWriter, r *http.Request) {
	if err := s.dropApp(r.Context()); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "alert settings could not be saved")
		return
	}
	// Without its token the button could not be taken away any more.
	attempt, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if err := s.syncApp(attempt); err != nil {
		s.logf("the bot's button was not removed: %v", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending = nil
	s.state.Token, s.state.BotUsername, s.state.ChatID, s.state.ChatName = "", "", 0, ""
	s.state.App, s.state.AppSet, s.state.Digests = false, "", nil
	s.state.Active, s.state.BackupSeen, s.state.Outbox = map[string]int64{}, map[string]int64{}, nil
	s.state.LastError, s.state.LastSentAt = "", 0
	s.setSaveLocked(false)
	if err := s.saveLocked(r.Context()); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "alert settings could not be saved")
		return
	}
	writeJSON(w, http.StatusOK, s.viewLocked())
}

// writeBotError answers with a code the dashboard can explain. Not a 5xx:
// some reverse proxies replace the body of those.
func writeBotError(w http.ResponseWriter, err error) {
	code := "TELEGRAM_UNREACHABLE"
	var answer *botapi.Error
	if errors.As(err, &answer) {
		switch answer.Code {
		case http.StatusUnauthorized, http.StatusNotFound:
			code = "BAD_TOKEN"
		case http.StatusConflict:
			code = "BOT_IN_USE"
		case http.StatusForbidden:
			code = "BOT_BLOCKED"
		default:
			code = "TELEGRAM_REFUSED"
		}
	}
	writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": err.Error(), "code": code})
}

// handleBot checks a token and returns the t.me link that connects a chat.
// The random code in the link makes sure a stranger who finds the bot
// cannot become the receiver.
func (s *alertService) handleBot(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
	}
	if err := decodeBody(w, r, &body); err != nil {
		return
	}
	token := strings.TrimSpace(body.Token)
	if !botapi.ValidToken(token) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "this does not look like a bot token", "code": "BAD_TOKEN"})
		return
	}
	client, err := s.client(r.Context(), token)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	bot, err := client.Me(r.Context())
	if err != nil {
		writeBotError(w, err)
		return
	}
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "no random code available")
		return
	}
	link := &alertLink{token: token, username: bot.Username, code: hex.EncodeToString(random[:]), expires: s.now().Add(alertLinkFor)}
	s.mu.Lock()
	s.pending = link
	s.pokeSaveLocked() // two readers of one bot would take each other's messages
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"username": bot.Username, "link": "https://t.me/" + bot.Username + "?start=" + link.code})
}

// handleLink looks for the /start of the pending link; the page asks every
// few seconds. The body carries the browser's language and time zone.
func (s *alertService) handleLink(w http.ResponseWriter, r *http.Request) {
	var patch alertSettings
	if err := decodeBody(w, r, &patch); err != nil {
		return
	}
	// Connecting matters more than a rare time zone or an unknown language.
	if (alertSettings{Timezone: patch.Timezone}).problem() != "" {
		patch.Timezone = nil
	}
	if (alertSettings{Lang: patch.Lang}).problem() != "" {
		patch.Lang = nil
	}
	if (alertSettings{Address: patch.Address}).problem() != "" {
		patch.Address = nil
	}
	if problem := patch.problem(); problem != "" {
		writeJSONError(w, http.StatusBadRequest, problem)
		return
	}
	s.mu.Lock()
	link := s.pending
	if link != nil && s.now().After(link.expires) {
		s.pending, link = nil, nil
	}
	if link == nil && s.state.linked() && s.now().Sub(s.linkedAt) < 2*time.Minute {
		// Another tab finished it, or the answer that said so was lost.
		defer s.mu.Unlock()
		writeJSON(w, http.StatusOK, s.viewLocked())
		return
	}
	s.mu.Unlock()
	if link == nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "the link has expired", "code": "LINK_EXPIRED"})
		return
	}
	client, err := s.client(r.Context(), link.token)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	chat, err := client.FindStart(r.Context(), link.code)
	if err != nil {
		writeBotError(w, err)
		return
	}
	if chat == nil {
		writeJSON(w, http.StatusOK, map[string]any{"linked": false})
		return
	}
	sealed, err := s.sealToken(r.Context(), link.token)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "the bot token could not be stored")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending != link {
		// Another tab finished or replaced this link.
		writeJSON(w, http.StatusOK, s.viewLocked())
		return
	}
	s.pending = nil
	patch.apply(&s.state)
	if s.state.ChatID != chat.ID {
		s.state.Digests = nil // chosen for somebody else
	}
	s.state.Token, s.state.BotUsername, s.state.ChatID, s.state.ChatName = sealed, link.username, chat.ID, chat.DisplayName()
	s.state.App, s.state.AppSet = false, "" // another bot, perhaps another person
	s.state.Enabled = true
	s.setSaveLocked(chat.ID > 0)
	// A new receiver hears about everything that is wrong right now.
	s.state.Active, s.state.BackupSeen, s.state.Outbox = map[string]int64{}, map[string]int64{}, nil
	s.state.BackupSince, s.state.LastError = s.now().UnixMilli(), ""
	s.linkedAt = s.now()
	s.restartDailyLocked()
	s.queueLocked(alertText(s.state.Lang, "linked"))
	if err := s.saveLocked(r.Context()); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "alert settings could not be saved")
		return
	}
	writeJSON(w, http.StatusOK, s.viewLocked())
}

func (s *alertService) handleTest(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	linked, lang := s.state.linked(), s.state.Lang
	s.mu.Unlock()
	if !linked {
		writeJSONError(w, http.StatusConflict, "no bot is connected")
		return
	}
	err := s.send(r.Context(), alertText(lang, "test"))
	s.mu.Lock()
	if err != nil {
		s.state.LastError = err.Error()
	} else {
		s.state.LastError, s.state.LastSentAt = "", s.now().UnixMilli()
		for i := range s.state.Outbox { // it works again: send the rest now
			s.state.Outbox[i].Next = 0
		}
		s.poke()
	}
	_ = s.saveLocked(r.Context())
	view := s.viewLocked()
	s.mu.Unlock()
	if err != nil {
		writeBotError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}
