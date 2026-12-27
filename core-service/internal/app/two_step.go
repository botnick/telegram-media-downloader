package app

import (
	"encoding/base64"
	"errors"
	"net/http"
	"time"

	"rsc.io/qr"

	"github.com/botnick/telegram-media-downloader/core-service/internal/auth"
)

const (
	twoStepIssuer  = "Telegram Downloader"
	twoStepPending = 15 * time.Minute
	globalCodeKey  = "two-step-code"
)

// pendingTwoStep is a secret that was shown but not confirmed with a code
// yet; until then nothing about signing in changes.
type pendingTwoStep struct {
	secret, session string
	expires         time.Time
}

// passTwoStep asks for the second step of an admin whose password was right.
// It answers the request itself when it returns false. Caller holds configMu.
func (a *App) passTwoStep(w http.ResponseWriter, r *http.Request, code string) bool {
	record, err := a.config.TwoStep(r.Context())
	if err != nil {
		writeJSONError(w, 500, "Internal error")
		return false
	}
	if record == nil {
		return true
	}
	if code == "" {
		// The password was right, so this is not a failed attempt.
		a.loginRL.refund(clientKey(r))
		writeJSON(w, 403, map[string]any{"error": "Enter the code from your authenticator app", "code": "TWO_STEP_REQUIRED"})
		return false
	}
	return a.useCode(w, r, record, code)
}

// useCode checks a code and stores that it is used. Wrong codes are counted
// for all callers together: whoever tries already has the password, and six
// digits only hold if they cannot be guessed from many addresses.
func (a *App) useCode(w http.ResponseWriter, r *http.Request, record *auth.TwoStep, code string) bool {
	if allowed, _, _ := a.codeRL.allow(globalCodeKey, time.Now()); !allowed {
		writeJSON(w, 429, map[string]any{"error": "Too many wrong codes. Try again in 15 minutes.", "code": "TOO_MANY_CODES"})
		return false
	}
	ok, err := record.Use(code, time.Now())
	if errors.Is(err, auth.ErrCodeUsed) {
		a.codeRL.refund(globalCodeKey)
		writeJSON(w, 401, map[string]any{"error": "This code was already used. Wait for the next one.", "code": "CODE_USED"})
		return false
	}
	if err != nil {
		writeJSONError(w, 500, "Internal error")
		return false
	}
	if !ok {
		writeJSON(w, 401, map[string]any{"error": "Wrong code", "code": "BAD_CODE"})
		return false
	}
	a.codeRL.refund(globalCodeKey)
	if err := a.config.SaveTwoStep(r.Context(), record, false); err != nil {
		writeJSONError(w, 500, "Internal error")
		return false
	}
	return true
}

func (a *App) handleTwoStep(w http.ResponseWriter, r *http.Request) {
	record, err := a.config.TwoStep(r.Context())
	if err != nil {
		writeJSONError(w, 500, "Internal error")
		return
	}
	if record == nil {
		writeJSON(w, 200, map[string]any{"enabled": false})
		return
	}
	writeJSON(w, 200, map[string]any{"enabled": true, "since": record.Since, "recoveryLeft": len(record.Recovery)})
}

// adminPassword re-checks the password of a signed-in admin, who may have
// walked away from the screen. Caller holds configMu.
func (a *App) adminPassword(w http.ResponseWriter, r *http.Request, body map[string]any) bool {
	if !a.currentAdmin(w, r) {
		return false
	}
	config, err := a.config.Load(r.Context())
	if err != nil {
		writeJSONError(w, 500, "Internal error")
		return false
	}
	password, _ := body["password"].(string)
	if password == "" || !auth.MatchesAdmin(config, password) {
		// Not 401: the session is fine, and the page would ask to sign in.
		writeJSON(w, 403, map[string]any{"error": "Wrong password", "code": "BAD_PASSWORD"})
		return false
	}
	return true
}

// adminBothSteps also asks for the code while two-step sign-in is on: for what
// later signs in without either.
func (a *App) adminBothSteps(w http.ResponseWriter, r *http.Request, body map[string]any) bool {
	if !a.adminPassword(w, r, body) {
		return false
	}
	step, err := a.config.TwoStep(r.Context())
	if err != nil {
		writeJSONError(w, 500, "Internal error")
		return false
	}
	if step == nil {
		return true
	}
	code, _ := body["code"].(string)
	if code == "" {
		writeJSON(w, 403, map[string]any{"error": "Enter the code from your authenticator app", "code": "TWO_STEP_REQUIRED"})
		return false
	}
	return a.useCode(&codeAnswer{w}, r, step, code)
}

func (a *App) handleTwoStepStart(w http.ResponseWriter, r *http.Request) {
	body, ok := readAuthBody(w, r)
	if !ok {
		return
	}
	a.configMu.Lock()
	defer a.configMu.Unlock()
	if !a.adminPassword(w, r, body) {
		return
	}
	if record, err := a.config.TwoStep(r.Context()); err != nil {
		writeJSONError(w, 500, "Internal error")
		return
	} else if record != nil {
		writeJSON(w, 409, map[string]any{"error": "Two-step sign-in is already on", "code": "ALREADY_ON"})
		return
	}
	secret, err := auth.NewTwoStepSecret()
	if err != nil {
		writeJSONError(w, 500, "Internal error")
		return
	}
	host := r.Host
	if host == "" || len(host) > 100 {
		host = "dashboard"
	}
	uri := auth.TwoStepURI(secret, twoStepIssuer, host)
	image, err := qr.Encode(uri, qr.M)
	if err != nil {
		writeJSONError(w, 500, "Internal error")
		return
	}
	session, _ := a.sessionFromRequest(r)
	a.twoStepPending = &pendingTwoStep{secret: secret, session: session.Token, expires: time.Now().Add(twoStepPending)}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"secret": secret, "uri": uri, "qrImage": "data:image/png;base64," + base64.StdEncoding.EncodeToString(image.PNG())})
}

func (a *App) handleTwoStepConfirm(w http.ResponseWriter, r *http.Request) {
	body, ok := readAuthBody(w, r)
	if !ok {
		return
	}
	code, _ := body["code"].(string)
	a.configMu.Lock()
	defer a.configMu.Unlock()
	if !a.currentAdmin(w, r) {
		return
	}
	session, _ := a.sessionFromRequest(r)
	pending := a.twoStepPending
	if pending == nil || pending.session != session.Token || !time.Now().Before(pending.expires) {
		writeJSON(w, 409, map[string]any{"error": "Start again: this code has expired", "code": "NOT_STARTED"})
		return
	}
	now := time.Now()
	record := &auth.TwoStep{Secret: pending.secret, Since: now.UnixMilli()}
	if ok, err := record.Use(code, now); err != nil {
		writeJSONError(w, 500, "Internal error")
		return
	} else if !ok {
		writeJSON(w, 400, map[string]any{"error": "Wrong code", "code": "BAD_CODE"})
		return
	}
	codes, err := record.NewRecoveryCodes()
	if err != nil {
		writeJSONError(w, 500, "Internal error")
		return
	}
	// Whoever is signed in elsewhere got in without the second step.
	if err := a.config.SaveTwoStep(r.Context(), record, true); err != nil {
		writeJSONError(w, 500, "Internal error")
		return
	}
	a.twoStepPending = nil
	a.revokeWebSockets("", "admin")
	if !a.issueSession(w, r, "admin") {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"success": true, "recoveryCodes": codes})
}

// changeTwoStep is the common part of new recovery codes and switching off:
// both need the password and a code.
func (a *App) changeTwoStep(w http.ResponseWriter, r *http.Request, change func(*auth.TwoStep)) {
	body, ok := readAuthBody(w, r)
	if !ok {
		return
	}
	code, _ := body["code"].(string)
	a.configMu.Lock()
	defer a.configMu.Unlock()
	if !a.adminPassword(w, r, body) {
		return
	}
	record, err := a.config.TwoStep(r.Context())
	if err != nil {
		writeJSONError(w, 500, "Internal error")
		return
	}
	if record == nil {
		writeJSON(w, 409, map[string]any{"error": "Two-step sign-in is off", "code": "ALREADY_OFF"})
		return
	}
	// 401 would make the page ask to sign in again.
	if !a.useCode(&codeAnswer{w}, r, record, code) {
		return
	}
	change(record)
}

// codeAnswer turns the 401 of a wrong code into a 400.
type codeAnswer struct{ http.ResponseWriter }

func (w *codeAnswer) WriteHeader(status int) {
	if status == http.StatusUnauthorized {
		status = http.StatusBadRequest
	}
	w.ResponseWriter.WriteHeader(status)
}

func (a *App) handleTwoStepRecovery(w http.ResponseWriter, r *http.Request) {
	a.changeTwoStep(w, r, func(record *auth.TwoStep) {
		codes, err := record.NewRecoveryCodes()
		if err == nil {
			err = a.config.SaveTwoStep(r.Context(), record, false)
		}
		if err != nil {
			writeJSONError(w, 500, "Internal error")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, 200, map[string]any{"success": true, "recoveryCodes": codes})
	})
}

func (a *App) handleTwoStepOff(w http.ResponseWriter, r *http.Request) {
	a.changeTwoStep(w, r, func(*auth.TwoStep) {
		if err := a.config.SaveTwoStep(r.Context(), nil, false); err != nil {
			writeJSONError(w, 500, "Internal error")
			return
		}
		writeJSON(w, 200, map[string]any{"success": true})
	})
}
