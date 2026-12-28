package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/auth"
	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
)

func registerDialogRoutes(mux *http.ServeMux, a *App) {
	mux.Handle("GET /api/dialogs", a.requireSession(http.HandlerFunc(a.handleDialogs)))
	mux.Handle("GET /api/dialogs/{id}/topics", a.requireSession(http.HandlerFunc(a.handleDialogTopics)))
	mux.Handle("GET /api/dialogs/{id}/comments", a.requireSession(http.HandlerFunc(a.handleDialogComments)))
	mux.Handle("POST /api/dialogs/{id}/comments/join", a.requireAdmin(http.HandlerFunc(a.handleDialogComments)))
}

func (a *App) handleDialogTopics(w http.ResponseWriter, r *http.Request) {
	user, _ := auth.SessionFromContext(r.Context())
	if user.Role != "admin" {
		writeJSONError(w, http.StatusForbidden, "Only admins can browse Telegram topics")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	a.monitorOp.Lock()
	err := a.startTelegramEngine(ctx, false)
	var session *engine.DialogSession
	if err == nil {
		session, err = a.monitor.OpenDialogs(ctx)
	}
	a.monitorOp.Unlock()
	if err != nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Telegram account is not connected")
		return
	}
	defer session.Close()
	topics, err := session.ForumTopics(ctx, r.PathValue("id"))
	if err != nil {
		// Existing dialog reads usually cache channel access hashes. Reload
		// every dialog folder only when the cached topic lookup fails.
		if _, listErr := session.List(-1); listErr == nil {
			topics, err = session.ForumTopics(ctx, r.PathValue("id"))
		}
	}
	if err != nil {
		if a.output != nil {
			fmt.Fprintf(a.output, "Telegram forum topics unavailable: %v\n", err)
		}
		// Underlying Telegram errors can contain resource identifiers.
		// Keep per-account causes in server logs, not in the HTTP response.
		writeJSONError(w, http.StatusBadGateway, "Could not load forum topics. Check connected account access and server logs.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"topics": topics})
}

// handleDialogComments finds the discussion group holding a channel's
// comments (#141). POST …/comments/join also joins it.
func (a *App) handleDialogComments(w http.ResponseWriter, r *http.Request) {
	user, _ := auth.SessionFromContext(r.Context())
	if user.Role != "admin" {
		writeJSONError(w, http.StatusForbidden, "Only admins can look up comments")
		return
	}
	join := r.Method == http.MethodPost
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	a.monitorOp.Lock()
	err := a.startTelegramEngine(ctx, false)
	var session *engine.DialogSession
	if err == nil {
		session, err = a.monitor.OpenDialogs(ctx)
	}
	a.monitorOp.Unlock()
	if err != nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Telegram account is not connected")
		return
	}
	defer session.Close()
	id := r.PathValue("id")
	chat, err := session.CommentsChat(ctx, id, join)
	if err != nil && !errors.Is(err, telegram.ErrNoComments) {
		// A channel missing from the access-hash cache resolves after a
		// full dialog read, as for forum topics.
		if _, listErr := session.List(-1); listErr == nil {
			chat, err = session.CommentsChat(ctx, id, join)
		}
	}
	switch {
	case errors.Is(err, telegram.ErrNoComments):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "no_comments", "message": "This chat has no comments."})
	case err != nil:
		if a.output != nil {
			fmt.Fprintf(a.output, "Telegram comments unavailable: %v\n", err)
		}
		message := "Could not read the comments group. Check connected account access and server logs."
		if join {
			message = "Could not join the comments group. Check connected account access and server logs."
		}
		writeJSONError(w, http.StatusBadGateway, message)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"comments": chat})
	}
}

// setDialogsServerTiming reports the complete dialog acquisition duration,
// including engine startup and persisted access aggregation. It is not
// a pure Telegram RPC latency measurement.
func setDialogsServerTiming(w http.ResponseWriter, elapsed time.Duration) {
	w.Header().Set("Server-Timing", fmt.Sprintf("dialogs;dur=%.1f", float64(elapsed)/float64(time.Millisecond)))
}

func (a *App) handleDialogs(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	dialogs, incomplete, err := a.browseDialogs(r.Context())
	setDialogsServerTiming(w, time.Since(start))
	if err != nil {
		// Not set up yet is no fault: the page itself says what to do next.
		if a.output != nil && !errors.Is(err, errNoAccounts) && !errors.Is(err, errNoAPICredentials) {
			fmt.Fprintf(a.output, "Telegram dialogs unavailable: %v\n", err)
		}
		saved, savedErr := telegram.SavedSessions(a.dataDir)
		if errors.Is(err, errNoAccounts) || (savedErr == nil && len(saved) == 0) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "no_account", "message": "No Telegram account configured"})
		} else if errors.Is(err, errNoAPICredentials) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "no_api_credentials", "message": "Configure Telegram API credentials in Settings first"})
		} else if errors.Is(err, engine.ErrEngineNotRunning) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "not_connected", "message": "Telegram client not connected"})
		} else {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "dialogs_unavailable", "message": "Could not read Telegram chats. Check the account connection and try again."})
		}
		return
	}
	accessByID := a.loadDialogAccess(r)
	cfg, err := a.config.Load(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	groups, _ := cfg["groups"].([]any)
	groupByID := map[string]map[string]any{}
	for _, raw := range groups {
		if group, ok := raw.(map[string]any); ok {
			groupByID[toString(group["id"])] = group
		}
	}
	allowDM := false
	if value, ok := cfg["allowDmDownloads"].(bool); ok {
		allowDM = value
	}
	result := make([]map[string]any, 0, len(dialogs))
	viewer, _ := auth.SessionFromContext(r.Context())
	private := viewer.Role == "admin" && r.URL.Query().Get("private") == "1"
	for _, dialog := range dialogs {
		dmDisabled := (dialog.Type == "user" || dialog.Type == "bot") && !allowDM
		if dmDisabled && !private && !blockingChatState(dialog.Access.State) {
			continue
		}
		group := groupByID[dialog.ID]
		filters := map[string]any{"photos": true, "videos": true, "files": true, "links": true, "voice": false, "gifs": false, "stickers": false}
		if configured, ok := group["filters"].(map[string]any); ok {
			for key, value := range configured {
				filters[key] = value
			}
		}
		autoForward := map[string]any{"enabled": false, "destination": nil, "deleteAfterForward": false}
		if configured, ok := group["autoForward"].(map[string]any); ok {
			for key, value := range configured {
				autoForward[key] = value
			}
		}
		var members any
		if dialog.Members != nil {
			members = *dialog.Members
		}
		access, knownAccess := accessByID[dialog.ID]
		if !knownAccess {
			access = legacyDialogAccess(group)
		}
		if dialog.Access.State != "" {
			access = liveDialogAccess(dialog)
		}
		if sess, ok := auth.SessionFromContext(r.Context()); ok && sess.Role == "guest" {
			if _, ok := access["accounts"].([]map[string]any); ok {
				access["accounts"] = []map[string]any{}
			}
		}
		result = append(result, map[string]any{
			"id": dialog.ID, "name": dialog.Name, "type": dialog.Type, "username": dialog.Username,
			"archived": dialog.Archived, "members": members, "enabled": group != nil && group["enabled"] == true,
			"inConfig": group != nil, "suspended": group != nil && group["suspended"] == true,
			"filters": filters, "autoForward": autoForward, "photoUrl": "/api/groups/" + dialog.ID + "/photo", "accountIds": dialog.AccountIDs,
			"access": access, "dmDisabled": dmDisabled,
		})
	}
	accountList := make([]map[string]any, 0)
	accountIDs := map[string]bool{}
	if rawAccounts, ok := cfg["accounts"].([]any); ok {
		for _, raw := range rawAccounts {
			if account, ok := raw.(map[string]any); ok {
				id := toString(account["id"])
				if id == "" || accountIDs[id] {
					continue
				}
				accountIDs[id] = true
				accountList = append(accountList, map[string]any{"id": id, "name": firstNonEmpty(toString(account["name"]), toString(account["username"]), id), "phone": toString(account["phone"]), "username": toString(account["username"])})
			}
		}
	}
	if saved, savedErr := telegram.SavedSessions(a.dataDir); savedErr == nil {
		for _, session := range saved {
			if session.ID == "" || accountIDs[session.ID] {
				continue
			}
			accountIDs[session.ID] = true
			accountList = append(accountList, map[string]any{"id": session.ID, "name": session.ID, "phone": "", "username": ""})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "dialogs": result, "allowDM": allowDM, "accounts": accountList, "incomplete": incomplete})
}

// browseDialogs shares active Telegram listings for equivalent session roles.
// Each caller can cancel its own wait without aborting work needed by others.
// Results are not retained after a listing finishes.
// dialogListing is one shared Telegram listing. Incomplete means some
// folder could not be read to the end; the chats read so far are included.
type dialogListing struct {
	dialogs    []engine.Dialog
	incomplete bool
}

func (a *App) browseDialogs(ctx context.Context) ([]engine.Dialog, bool, error) {
	user, _ := auth.SessionFromContext(ctx)
	// Admin is allowed to start the engine, unlike a guest; don't let a
	// guest's listing race suppress an administrator's startup attempt.
	key := "guest"
	if user.Role == "admin" {
		key = "admin"
	}
	ch := a.dialogListing.DoChan(key, func() (any, error) {
		// A bounded context independent of the first request prevents its
		// disconnect from cancelling every other waiting HTTP request.
		listCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		return a.browseDialogsRemote(listCtx)
	})
	select {
	case <-ctx.Done():
		return nil, false, ctx.Err()
	case result := <-ch:
		if result.Err != nil {
			return nil, false, result.Err
		}
		listing := result.Val.(dialogListing)
		return listing.dialogs, listing.incomplete, nil
	}
}

func (a *App) browseDialogsRemote(ctx context.Context) (dialogListing, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	stage := "open"
	var openDuration, listDuration, persistDuration time.Duration
	count := 0
	defer func() {
		if a.output != nil && (count > 0 || stage != "open") {
			fmt.Fprintf(a.output, "dialog listing stages: stage=%s open=%s list=%s persist=%s count=%d\n",
				stage, openDuration, listDuration, persistDuration, count)
		}
	}()
	phaseStart := time.Now()
	// Pair startup with acquiring a run lease. Account changes, purge and the
	// idle-job drain cannot slip between them. Release the operation lock before
	// network reads so account removal/shutdown can cancel a slow listing.
	a.monitorOp.Lock()
	version := a.dialogVersion
	observedAt := time.Now().UnixMilli()
	var session *engine.DialogSession
	var err error
	user, _ := auth.SessionFromContext(ctx)
	if user.Role == "admin" {
		err = a.startTelegramEngine(ctx, false)
	}
	if err == nil {
		session, err = a.monitor.OpenDialogs(ctx)
	}
	a.monitorOp.Unlock()
	openDuration = time.Since(phaseStart)
	if err == nil {
		stage = "list"
	}
	if err != nil {
		return dialogListing{}, err
	}
	// Keep the connection available for subsequent browsing. Monitor stop,
	// account changes and shutdown retain ownership of its lifetime.
	defer session.Close()
	// Access aggregation needs every account's full list; a UI cap could hide
	// a readable account and incorrectly mark the chat unavailable.
	phaseStart = time.Now()
	dialogs, err := session.List(-1)
	listDuration = time.Since(phaseStart)
	if a.output != nil {
		for _, warning := range session.Warnings() {
			fmt.Fprintf(a.output, "Telegram dialogs incomplete: %s\n", warning)
		}
	}
	count = len(dialogs)
	if err == nil {
		stage = "validate"
	}
	if err != nil {
		return dialogListing{}, err
	}
	a.monitorOp.Lock()
	defer a.monitorOp.Unlock()
	if err := session.Err(); err != nil {
		return dialogListing{}, err
	}
	if version != a.dialogVersion {
		return dialogListing{}, errors.New("chat list changed; refresh to load current chats")
	}
	stage = "persist"
	phaseStart = time.Now()
	// Access states aggregate every account's view of a chat. A list cut
	// short could miss the account that can still read a chat and mark it
	// unavailable, which blocks forwards; keep the earlier evidence instead.
	if len(session.Warnings()) == 0 {
		if err := a.saveDialogAccess(ctx, dialogs, observedAt); err != nil {
			persistDuration = time.Since(phaseStart)
			return dialogListing{}, err
		}
	}
	persistDuration = time.Since(phaseStart)
	stage = "done"
	return dialogListing{dialogs: dialogs, incomplete: len(session.Warnings()) > 0}, nil
}

func (a *App) loadDialogAccess(r *http.Request) map[string]map[string]any {
	result, _ := a.readDialogAccess(r.Context())
	return result
}

func (a *App) readDialogAccess(ctx context.Context) (map[string]map[string]any, error) {
	result := map[string]map[string]any{}
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT chat_id,state,code,detail,migrated_to,first_seen_at,checked_at,next_check_at,checks,accounts FROM chat_access`)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, state string
		var code, detail, migrated, accountsJSON sql.NullString
		var firstSeen, checked, nextCheck sql.NullInt64
		var checks int
		if err := rows.Scan(&id, &state, &code, &detail, &migrated, &firstSeen, &checked, &nextCheck, &checks, &accountsJSON); err != nil {
			return result, err
		}
		accounts := []map[string]any{}
		var accountMap map[string]struct {
			State  string `json:"state"`
			Code   string `json:"code"`
			Detail string `json:"detail"`
			At     int64  `json:"at"`
		}
		if accountsJSON.Valid && json.Unmarshal([]byte(accountsJSON.String), &accountMap) == nil {
			for accountID, account := range accountMap {
				if accountID == "_" {
					continue
				}
				var code any
				if account.Code != "" {
					code = account.Code
				}
				accounts = append(accounts, map[string]any{"id": accountID, "state": account.State, "code": code, "detail": account.Detail, "at": account.At})
			}
		}
		sort.Slice(accounts, func(i, j int) bool { return accounts[i]["id"].(string) < accounts[j]["id"].(string) })
		access := map[string]any{"state": state, "code": dialogNullableString(code), "detail": dialogNullableString(detail), "migratedTo": dialogNullableString(migrated), "firstSeenAt": dialogNullableInt(firstSeen), "checkedAt": dialogNullableInt(checked), "nextCheckAt": dialogNullableInt(nextCheck), "checks": checks, "accounts": accounts}
		result[id] = access
	}
	return result, rows.Err()
}

func legacyDialogAccess(group map[string]any) map[string]any {
	if group == nil || (group["suspended"] != true && group["_resolveFailedAt"] == nil) {
		return map[string]any{"state": "ok"}
	}
	state := "banned"
	code := any(nil)
	if reason := toString(group["_resolveFailedReason"]); reason != "" {
		if index := strings.IndexByte(reason, ':'); index >= 0 && index+1 < len(reason) {
			code = reason[index+1:]
			if code == "USER_NOT_PARTICIPANT" {
				state = "left"
			} else if code == "CHANNEL_PRIVATE" {
				state = "private"
			}
		}
	}
	return map[string]any{"state": state, "code": code, "detail": nil, "migratedTo": nil, "firstSeenAt": group["_resolveFailedAt"], "checkedAt": group["_resolveFailedAt"], "nextCheckAt": nil, "checks": 0, "accounts": []map[string]any{}, "legacy": true}
}

func dialogNullableString(value sql.NullString) any {
	if !value.Valid || strings.TrimSpace(value.String) == "" {
		return nil
	}
	return value.String
}

func dialogNullableInt(value sql.NullInt64) any {
	if !value.Valid {
		return nil
	}
	return value.Int64
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
