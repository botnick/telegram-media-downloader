package app

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/auth"
)

// softKey answers like a phone or a security key.
type softKey struct {
	id, user []byte
	key      *ecdsa.PrivateKey
	count    uint32
	flags    byte // 1 present, 4 verified
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func newSoftKey(t *testing.T) *softKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &softKey{id: id, key: key, flags: 5}
}

func (k *softKey) authData(host string) []byte {
	hash := sha256.Sum256([]byte(host))
	return binary.BigEndian.AppendUint32(append(hash[:], k.flags), k.count)
}

func clientData(kind, challenge, origin string) []byte {
	raw, _ := json.Marshal(map[string]any{"type": kind, "challenge": challenge, "origin": origin, "crossOrigin": false})
	return raw
}

func (k *softKey) make(host, origin, challenge string) map[string]any {
	data := k.authData(host)
	data[32] |= 0x40
	data = append(data, make([]byte, 16)...)
	data = binary.BigEndian.AppendUint16(data, uint16(len(k.id)))
	data = append(data, k.id...)
	point, _ := k.key.PublicKey.Bytes() // 4, x, y
	data = append(data, 0xa5, 1, 2, 3, 0x26, 0x20, 1, 0x21, 0x58, 0x20)
	data = append(data, point[1:33]...)
	data = append(data, 0x22, 0x58, 0x20)
	data = append(data, point[33:]...)
	object := append([]byte("\xa3cfmtdnonegattStmt\xa0hauthData\x58"), byte(len(data)))
	return map[string]any{"id": b64(k.id), "rawId": b64(k.id), "type": "public-key",
		"response": map[string]any{"clientDataJSON": b64(clientData("webauthn.create", challenge, origin)), "attestationObject": b64(append(object, data...))}}
}

func (k *softKey) sign(host, origin, challenge string) map[string]any {
	k.count++
	data, client := k.authData(host), clientData("webauthn.get", challenge, origin)
	hash := sha256.Sum256(client)
	digest := sha256.Sum256(append(append([]byte{}, data...), hash[:]...))
	signature, _ := ecdsa.SignASN1(rand.Reader, k.key, digest[:])
	return map[string]any{"id": b64(k.id), "rawId": b64(k.id), "type": "public-key",
		"response": map[string]any{"clientDataJSON": b64(client), "authenticatorData": b64(data), "signature": b64(signature), "userHandle": b64(k.user)}}
}

func TestPasskeys(t *testing.T) {
	a, token := archiveTestApp(t, false)
	ctx := context.Background()
	if err := a.config.SetAdminPassword(ctx, "right password"); err != nil {
		t.Fatal(err)
	}
	call := func(cookie, method, origin, path string, body any, want int) (map[string]any, string) {
		t.Helper()
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
		r.Host = strings.SplitN(origin, "://", 2)[1]
		r.Header.Set("Origin", origin)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: a.sessions.CookieName(), Value: cookie})
		}
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		session := ""
		for _, c := range w.Result().Cookies() {
			session = c.Value
		}
		return out, session
	}
	const home, host = "https://media.example.com", "media.example.com"
	challenge := func(out map[string]any) string { return out["publicKey"].(map[string]any)["challenge"].(string) }
	offered := func(origin string) bool {
		out, _ := call("", "GET", origin, "/api/auth_check", nil, 200)
		return out["passkey"].(bool)
	}
	add := func(k *softKey, origin string, body map[string]any) map[string]any {
		t.Helper()
		out, _ := call(token, "POST", origin, "/api/auth/passkeys/start", body, 200)
		public := out["publicKey"].(map[string]any)
		k.user, _ = base64.RawURLEncoding.DecodeString(public["user"].(map[string]any)["id"].(string))
		name := strings.Split(strings.SplitN(origin, "://", 2)[1], ":")[0]
		made, _ := call(token, "POST", origin, "/api/auth/passkeys", map[string]any{"name": " My  phone ", "credential": k.make(name, origin, challenge(out))}, 200)
		return made
	}
	signIn := func(k *softKey, origin, signedFor string, want int) string {
		t.Helper()
		out, _ := call("", "POST", origin, "/api/login/passkey/start", nil, 200)
		_, session := call("", "POST", origin, "/api/login/passkey", map[string]any{"credential": k.sign(strings.SplitN(signedFor, "://", 2)[1], signedFor, challenge(out))}, want)
		return session
	}

	password := map[string]any{"password": "right password"}
	call("", "POST", home, "/api/auth/passkeys/start", password, 401)
	call(token, "POST", home, "/api/auth/passkeys/start", map[string]any{"password": "wrong"}, 403)
	call(token, "POST", "http://media.example.com", "/api/auth/passkeys/start", password, 400)
	call(token, "POST", "https://192.168.1.5", "/api/auth/passkeys/start", password, 400)
	if offered(home) {
		t.Fatal("offered without one")
	}
	phone := newSoftKey(t)
	made := add(phone, home, password)
	if !offered(home) || offered("https://other.example.com") || offered("https://192.168.1.5") {
		t.Fatal("offered at the wrong address")
	}
	session := signIn(phone, home, home, 200)
	if out, _ := call(session, "GET", home, "/api/auth/passkeys", nil, 200); len(out["passkeys"].([]any)) != 1 || fmt.Sprint(out["passkeys"].([]any)[0].(map[string]any)["name"]) != "My phone" || strings.Contains(fmt.Sprint(out), "publicKey") {
		t.Fatal(out)
	}

	// What must not open it.
	if signIn(newSoftKey(t), home, home, 401) != "" {
		t.Fatal("a stranger")
	}
	forged := newSoftKey(t)
	forged.id, forged.user = phone.id, phone.user
	signIn(forged, home, home, 401)                                              // the right names, another key
	signIn(phone, home, "https://evil.example.com", 401)                         // signed on another page
	signIn(phone, "https://other.example.com", "https://other.example.com", 401) // made for another address
	phone.flags = 1
	signIn(phone, home, home, 401) // nobody proved who they are
	phone.flags = 5
	out, _ := call("", "POST", home, "/api/login/passkey/start", nil, 200)
	answer := map[string]any{"credential": phone.sign(host, home, challenge(out))}
	call("", "POST", home, "/api/login/passkey", answer, 200)
	call("", "POST", home, "/api/login/passkey", answer, 409) // once only
	phone.count = 0
	signIn(phone, home, home, 401) // a copy of the device
	phone.count = 100
	signIn(phone, home, home, 200)
	out, _ = call(token, "POST", home, "/api/auth/passkeys/start", password, 200)
	call("", "POST", home, "/api/login/passkey", map[string]any{"credential": phone.sign(host, home, challenge(out))}, 409)

	// With two-step sign-in, making one takes the code too.
	secret, _ := auth.NewTwoStepSecret()
	if err := a.config.SaveTwoStep(ctx, &auth.TwoStep{Secret: secret}, false); err != nil {
		t.Fatal(err)
	}
	if out, _ := call(token, "POST", home, "/api/auth/passkeys/start", password, 403); out["code"] != "TWO_STEP_REQUIRED" {
		t.Fatal(out)
	}
	call(token, "POST", home, "/api/auth/passkeys/start", map[string]any{"password": "right password", "code": "000"}, 400)
	signIn(phone, home, home, 200) // stands for both steps
	if err := a.config.SaveTwoStep(ctx, nil, false); err != nil {
		t.Fatal(err)
	}

	add(newSoftKey(t), "http://localhost:3000", password)
	call(token, "DELETE", home, "/api/auth/passkeys/"+made["id"].(string), nil, 200)
	signIn(phone, home, home, 401)
	if offered(home) || !offered("http://localhost:3000") {
		t.Fatal("after removing")
	}
	// Resetting the password from the server's log starts afresh.
	a.resetTokens["reset"] = time.Now().Add(time.Minute)
	call("", "POST", home, "/api/auth/reset/confirm", map[string]any{"token": "reset", "newPassword": "another password"}, 200)
	if offered("http://localhost:3000") {
		t.Fatal("kept after a reset")
	}
}
