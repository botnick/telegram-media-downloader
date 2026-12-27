package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/botnick/telegram-media-downloader/core-service/internal/auth"
)

// Signing in with a passkey: the fingerprint, face or PIN of a device in place
// of the password. The device checks who it is (user verification is required),
// so it counts for both steps of two-step sign-in, and making one asks for
// both. A passkey works only at the address it was made at; browsers offer
// them over HTTPS and on localhost.

const (
	maxPasskeys     = 20
	passkeyFor      = 5 * time.Minute
	maxPasskeyTries = 2000 // sign-ins begun and not finished
)

type passkeyTry struct {
	data    webauthn.SessionData
	session string // whose, when a passkey is being made; "" for signing in
	expires time.Time
}

type passkeyTries struct {
	mu   sync.Mutex
	open map[string]passkeyTry // by challenge
}

func (t *passkeyTries) add(try passkeyTry) {
	now := time.Now()
	try.expires = now.Add(passkeyFor)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.open == nil {
		t.open = map[string]passkeyTry{}
	}
	oldest, at := "", try.expires
	for challenge, other := range t.open {
		if !now.Before(other.expires) {
			delete(t.open, challenge)
		} else if other.expires.Before(at) {
			oldest, at = challenge, other.expires
		}
	}
	if len(t.open) >= maxPasskeyTries {
		delete(t.open, oldest)
	}
	t.open[try.data.Challenge] = try
}

// take gives a try once.
func (t *passkeyTries) take(challenge, session string) (webauthn.SessionData, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	try, ok := t.open[challenge]
	if !ok || try.session != session || !time.Now().Before(try.expires) {
		return webauthn.SessionData{}, false
	}
	delete(t.open, challenge)
	return try.data, true
}

func registerPasskeyRoutes(mux *http.ServeMux, a *App) {
	limited := newRateLimiter(60, 15*time.Minute)
	mux.Handle("GET /api/auth/passkeys", a.requireAdmin(http.HandlerFunc(a.handlePasskeys)))
	mux.Handle("POST /api/auth/passkeys/start", a.twoStepRL.middleware(a.requireAdmin(http.HandlerFunc(a.handlePasskeyStart))))
	mux.Handle("POST /api/auth/passkeys", a.twoStepRL.middleware(a.requireAdmin(http.HandlerFunc(a.handlePasskeyAdd))))
	mux.Handle("DELETE /api/auth/passkeys/{id}", a.requireAdmin(http.HandlerFunc(a.handlePasskeyRemove)))
	mux.Handle("POST /api/login/passkey/start", limited.middleware(http.HandlerFunc(a.handlePasskeyLoginStart)))
	mux.Handle("POST /api/login/passkey", limited.middleware(http.HandlerFunc(a.handlePasskeyLogin)))
}

// passkeyHost is the address of the dashboard as passkeys know it: a name
// without port. "" where browsers have no passkeys, such as a bare IP.
func passkeyHost(r *http.Request) string {
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host != "localhost" && (!strings.Contains(host, ".") || net.ParseIP(host) != nil) || strings.ContainsAny(host, ":[]") {
		return ""
	}
	return host
}

// relyingParty checks what a device signs against the page it was asked on.
// The gateway has made sure that Origin and Host are the same address.
func relyingParty(r *http.Request) (*webauthn.WebAuthn, string, error) {
	host := passkeyHost(r)
	origin, err := url.Parse(r.Header.Get("Origin"))
	if host == "" || err != nil || origin.Hostname() == "" || origin.Scheme != "https" && host != "localhost" {
		return nil, "", errors.New("passkeys need HTTPS and an address with a name")
	}
	party, err := webauthn.New(&webauthn.Config{
		RPID: host, RPDisplayName: twoStepIssuer, RPOrigins: []string{origin.Scheme + "://" + origin.Host},
		AttestationPreference:  protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{ResidentKey: protocol.ResidentKeyRequirementRequired, UserVerification: protocol.VerificationRequired},
	})
	return party, host, err
}

type passkeyUser struct {
	record *auth.Passkeys
	host   string
}

func (u passkeyUser) WebAuthnID() []byte                         { return u.record.User }
func (u passkeyUser) WebAuthnName() string                       { return "admin" }
func (u passkeyUser) WebAuthnDisplayName() string                { return "admin (" + u.host + ")" }
func (u passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.record.For(u.host) }

func noPasskeysHere(w http.ResponseWriter) {
	writeJSON(w, http.StatusBadRequest, map[string]any{"error": "Passkeys need HTTPS and an address with a name", "code": "NO_PASSKEYS_HERE"})
}

func (a *App) handlePasskeys(w http.ResponseWriter, r *http.Request) {
	record, err := a.config.Passkeys(r.Context())
	if err != nil {
		writeJSONError(w, 500, "Internal error")
		return
	}
	list := []map[string]any{}
	for _, key := range record.List {
		list = append(list, map[string]any{"id": key.ID, "name": key.Name, "host": key.Host, "created": key.Created, "lastUsed": key.LastUsed})
	}
	writeJSON(w, 200, map[string]any{"passkeys": list, "host": passkeyHost(r)})
}

func (a *App) handlePasskeyStart(w http.ResponseWriter, r *http.Request) {
	body, ok := readAuthBody(w, r)
	if !ok {
		return
	}
	party, host, err := relyingParty(r)
	if err != nil {
		noPasskeysHere(w)
		return
	}
	a.configMu.Lock()
	defer a.configMu.Unlock()
	if !a.adminPassword(w, r, body) {
		return
	}
	step, err := a.config.TwoStep(r.Context())
	if err != nil {
		writeJSONError(w, 500, "Internal error")
		return
	}
	if step != nil {
		code, _ := body["code"].(string)
		if code == "" {
			writeJSON(w, 403, map[string]any{"error": "Enter the code from your authenticator app", "code": "TWO_STEP_REQUIRED"})
			return
		}
		if !a.useCode(&codeAnswer{w}, r, step, code) {
			return
		}
	}
	record, err := a.config.Passkeys(r.Context())
	if err != nil {
		writeJSONError(w, 500, "Internal error")
		return
	}
	if len(record.List) >= maxPasskeys {
		writeJSON(w, 409, map[string]any{"error": "There are 20 passkeys already. Remove one first.", "code": "TOO_MANY"})
		return
	}
	if len(record.List) == 0 {
		// The user handle has to be the same when the answer comes.
		if err := a.config.SavePasskeys(r.Context(), record); err != nil {
			writeJSONError(w, 500, "Internal error")
			return
		}
	}
	options, data, err := party.BeginRegistration(passkeyUser{record, host}, webauthn.WithExclusions(webauthn.Credentials(record.For(host)).CredentialDescriptors()))
	if err != nil {
		a.logf("Passkey: %v", err)
		writeJSONError(w, 500, "Internal error")
		return
	}
	session, _ := a.sessionFromRequest(r)
	a.passkeys.add(passkeyTry{data: *data, session: session.Token})
	writeJSON(w, 200, options)
}

// handlePasskeyAdd takes {name, credential}, the credential as the browser
// made it, in base64url.
func (a *App) handlePasskeyAdd(w http.ResponseWriter, r *http.Request) {
	name, answer, ok := readPasskey(w, r)
	if !ok {
		return
	}
	party, host, err := relyingParty(r)
	if err != nil {
		noPasskeysHere(w)
		return
	}
	made, err := protocol.ParseCredentialCreationResponseBytes(answer)
	if err != nil {
		badPasskey(w, a, err, 400)
		return
	}
	a.configMu.Lock()
	defer a.configMu.Unlock()
	if !a.currentAdmin(w, r) {
		return
	}
	session, _ := a.sessionFromRequest(r)
	data, ok := a.passkeys.take(made.Response.CollectedClientData.Challenge, session.Token)
	if !ok {
		writeJSON(w, 409, map[string]any{"error": "This took too long. Please start again.", "code": "NOT_STARTED"})
		return
	}
	record, err := a.config.Passkeys(r.Context())
	if err != nil {
		writeJSONError(w, 500, "Internal error")
		return
	}
	credential, err := party.CreateCredential(passkeyUser{record, host}, data, made)
	if err != nil {
		badPasskey(w, a, err, 400)
		return
	}
	id, err := randomID()
	if err != nil {
		writeJSONError(w, 500, "Internal error")
		return
	}
	record.List = append(record.List, auth.Passkey{ID: id, Name: name, Host: host, Created: time.Now().UnixMilli(), Credential: *credential})
	if err := a.config.SavePasskeys(r.Context(), record); err != nil {
		writeJSONError(w, 500, "Internal error")
		return
	}
	writeJSON(w, 200, map[string]any{"id": id})
}

func (a *App) handlePasskeyRemove(w http.ResponseWriter, r *http.Request) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	record, err := a.config.Passkeys(r.Context())
	if err != nil {
		writeJSONError(w, 500, "Internal error")
		return
	}
	left := slices.DeleteFunc(slices.Clone(record.List), func(k auth.Passkey) bool { return k.ID == r.PathValue("id") })
	if len(left) == len(record.List) {
		writeJSONError(w, 404, "No such passkey")
		return
	}
	record.List = left
	if err := a.config.SavePasskeys(r.Context(), record); err != nil {
		writeJSONError(w, 500, "Internal error")
		return
	}
	writeJSON(w, 200, map[string]any{"success": true})
}

func (a *App) handlePasskeyLoginStart(w http.ResponseWriter, r *http.Request) {
	party, _, err := relyingParty(r)
	if err != nil {
		noPasskeysHere(w)
		return
	}
	options, data, err := party.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		a.logf("Passkey: %v", err)
		writeJSONError(w, 500, "Internal error")
		return
	}
	a.passkeys.add(passkeyTry{data: *data})
	writeJSON(w, 200, options)
}

func (a *App) handlePasskeyLogin(w http.ResponseWriter, r *http.Request) {
	_, answer, ok := readPasskey(w, r)
	if !ok {
		return
	}
	party, host, err := relyingParty(r)
	if err != nil {
		noPasskeysHere(w)
		return
	}
	signed, err := protocol.ParseCredentialRequestResponseBytes(answer)
	if err != nil {
		badPasskey(w, a, err, 401)
		return
	}
	data, ok := a.passkeys.take(signed.Response.CollectedClientData.Challenge, "")
	if !ok {
		writeJSON(w, 409, map[string]any{"error": "This took too long. Please start again.", "code": "NOT_STARTED"})
		return
	}
	a.configMu.Lock()
	defer a.configMu.Unlock()
	config, err := a.config.Load(r.Context())
	if err != nil {
		writeJSONError(w, 500, "Internal error")
		return
	}
	web, _ := config["web"].(map[string]any)
	if !auth.IsConfigured(config) || !webBoolValue(web, "enabled", true) {
		writeJSON(w, 503, map[string]any{"error": "Web dashboard not initialised. Run `tgdl-server setup --password-stdin`.", "setupRequired": true})
		return
	}
	record, err := a.config.Passkeys(r.Context())
	if err != nil {
		writeJSONError(w, 500, "Internal error")
		return
	}
	user := passkeyUser{record, host}
	credential, err := party.ValidateDiscoverableLogin(func(_, handle []byte) (webauthn.User, error) {
		if !bytes.Equal(handle, record.User) {
			return nil, errors.New("not a user of this dashboard")
		}
		return user, nil
	}, data, signed)
	if err == nil && credential.Authenticator.CloneWarning {
		err = errors.New("its counter went back, there may be a copy of it")
	}
	if err != nil {
		badPasskey(w, a, err, 401)
		return
	}
	for i := range record.List {
		if key := &record.List[i]; key.Host == host && bytes.Equal(key.Credential.ID, credential.ID) {
			key.Credential, key.LastUsed = *credential, time.Now().UnixMilli()
		}
	}
	if err := a.config.SavePasskeys(r.Context(), record); err != nil {
		writeJSONError(w, 500, "Internal error")
		return
	}
	if a.issueSession(w, r, "admin") {
		writeJSON(w, 200, map[string]any{"success": true, "role": "admin"})
	}
}

func readPasskey(w http.ResponseWriter, r *http.Request) (string, []byte, bool) {
	var body struct {
		Name       string          `json:"name"`
		Credential json.RawMessage `json:"credential"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&body); err != nil || len(body.Credential) == 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON body")
		return "", nil, false
	}
	name := truncateRunes(strings.Join(strings.Fields(body.Name), " "), 60)
	if name == "" {
		name = "Passkey"
	}
	return name, body.Credential, true
}

func badPasskey(w http.ResponseWriter, a *App, err error, status int) {
	var detail *protocol.Error
	if errors.As(err, &detail) {
		a.logf("Passkey refused: %s %s %s", detail.Type, detail.Details, detail.DevInfo)
	} else {
		a.logf("Passkey refused: %v", err)
	}
	writeJSON(w, status, map[string]any{"error": "This passkey does not open this dashboard (any more)", "code": "BAD_PASSKEY"})
}
