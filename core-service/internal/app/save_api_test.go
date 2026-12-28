package app

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gotd/td/tg"

	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/botnick/telegram-media-downloader/core-service/internal/version"
)

// tokenHTTP asks the way the browser extension does: with a token, from an
// origin of its own, without a cookie.
func tokenHTTP(t *testing.T, a *App, token, method, path, body string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Origin", "chrome-extension://abcdefghijklmnop")
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func makeToken(t *testing.T, a *App, scope string) (token, id string) {
	t.Helper()
	made := historyHTTP(t, a, "POST", "/api/tokens", `{"name":"Test","scope":"`+scope+`"}`)
	return made["token"].(string), made["entry"].(map[string]any)["id"].(string)
}

func TestTokensOpenOnlyWhatTheyAreFor(t *testing.T) {
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	save, saveID := makeToken(t, a, "save")
	read, _ := makeToken(t, a, "read")
	full, _ := makeToken(t, a, "full")
	for _, c := range []struct {
		token, method, path string
		want                int
	}{
		{save, "GET", "/api/save", 200},
		{save, "POST", "/api/save/have", 200},
		{save, "GET", "/api/downloads", 403},
		{save, "GET", "/api/config", 403},
		{save, "GET", "/files/x.jpg", 403},
		{save, "GET", "/api/tokens", 403},
		{read, "GET", "/api/downloads", 200},
		{read, "GET", "/api/config", 403},
		{read, "POST", "/api/save/have", 403},
		{read, "GET", "/files/x.jpg", 404},
		{full, "GET", "/api/config", 200},
		{full, "GET", "/api/downloads", 200},
		{full, "POST", "/api/save/have", 200},
		{full, "POST", "/api/config", 403},
		{full, "POST", "/api/tokens", 403},
		{full, "GET", "/api/auth/two-step", 403},
		{full, "POST", "/api/maintenance/sessions/revoke-all", 403},
		// These answer to the cookie only, wherever the request comes from.
		{full, "POST", "/api/auth/guest-password", 403},
		{full, "POST", "/api/auth/reset/request", 403},
		{"tgdl_" + strings.Repeat("x", 32), "GET", "/api/save", 401},
	} {
		status, out := tokenHTTP(t, a, c.token, c.method, c.path, `{"chat":"@somebody","messageIds":[1]}`)
		if status != c.want {
			t.Errorf("%s %s = %d %v, want %d", c.method, c.path, status, out, c.want)
		}
	}
	var stored string
	if err := a.db.Reader.QueryRow(`SELECT value FROM kv WHERE key=?`, tokensKey).Scan(&stored); err != nil || strings.Contains(stored, save) {
		t.Fatal("the token itself is stored", err)
	}
	listed := historyHTTP(t, a, "GET", "/api/tokens", "")["tokens"].([]any)
	if first := listed[0].(map[string]any); len(listed) != 3 || first["hash"] != nil || first["lastUsed"].(float64) == 0 {
		t.Fatalf("list %v", listed)
	}
	historyHTTP(t, a, "DELETE", "/api/tokens/"+saveID, "")
	if status, out := tokenHTTP(t, a, save, "GET", "/api/save", ""); status != 401 || out["code"] != "BAD_TOKEN" {
		t.Fatalf("a removed token still works: %d %v", status, out)
	}
	// A page elsewhere cannot use the cookie of a signed-in browser.
	r := httptest.NewRequest("POST", "/api/save/have", strings.NewReader(`{}`))
	r.Header.Set("Origin", "https://evil.example")
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("cross-origin without a token = %d", w.Code)
	}
}

func TestSaveTakesAPostWithItsAlbum(t *testing.T) {
	const group = "-1000000000042"
	account := &viewTestAccount{}
	factory := func(c engine.AccountConfig, _ *telegram.UpdateState, handler func(context.Context, tg.UpdatesClass) error, _ func(int64)) (engine.Account, error) {
		account.recoveryTestAccount = recoveryTestAccount{id: c.ID, fixtureAccount: fixtureAccount{handle: handler}}
		account.read = func(context.Context, telegram.Dialog, int) (*telegram.RefreshedMessage, error) {
			return nil, errors.New("not used")
		}
		return account, nil
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: factory})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	configureMonitor(t, a)
	if _, err = a.db.Writer.Exec(`UPDATE tgdl_queue_state SET paused=1`); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(a.downloadsDir, "have.jpg"), []byte("live"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = a.db.Writer.Exec(`INSERT INTO downloads(group_id,group_name,message_id,file_name,file_path,file_size,file_type,status) VALUES(?,'Mine',20,'have.jpg','have.jpg',4,'photo','completed')`, group); err != nil {
		t.Fatal(err)
	}
	token, _ := makeToken(t, a, "save")
	save := func(want int, body string) map[string]any {
		t.Helper()
		status, out := tokenHTTP(t, a, token, "POST", "/api/save", body)
		if status != want {
			t.Fatalf("%s = %d %v, want %d", body, status, out, want)
		}
		return out
	}
	if out := save(200, `{"url":"Look at this! https://t.me/c/42/17?single."}`); len(out["queued"].([]any)) != 1 {
		t.Fatal(out)
	}
	if out := save(200, `{"chat":"`+group+`","messageIds":[20],"single":true}`); len(out["queued"].([]any)) != 0 || len(out["present"].([]any)) != 1 {
		t.Fatal(out)
	}
	// The date tells apart messages that only share a number.
	save(200, `{"chat":"`+group+`","messageIds":[20],"date":1020}`)
	if out := save(404, `{"chat":"`+group+`","messageIds":[20],"date":1021}`); out["code"] != "OTHER_ACCOUNT" {
		t.Fatal(out)
	}
	if out := save(400, `{"url":"no link here"}`); out["code"] != "NO_LINK" {
		t.Fatal(out)
	}
	save(400, `{"chat":"nonsense","messageIds":[1]}`)
	save(400, `{"chat":"`+group+`","messageIds":[]}`)
	_, have := tokenHTTP(t, a, token, "POST", "/api/save/have", `{"chat":"`+group+`","messageIds":[17,18,20]}`)
	if here, waiting := have["here"].([]any), have["waiting"].([]any); len(here) != 1 || here[0].(float64) != 20 || len(waiting) != 1 || waiting[0].(float64) != 17 {
		t.Fatal(have)
	}
}

func TestExtensionFitsItsBrowser(t *testing.T) {
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for browser, key := range map[string]string{"chrome": "service_worker", "firefox": "scripts"} {
		data, err := extensionZip(browser)
		if err != nil {
			t.Fatal(err)
		}
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		names := map[string]bool{}
		for _, f := range z.File {
			names[strings.TrimPrefix(f.Name, "tgdl-extension/")] = true
		}
		f, err := z.Open("tgdl-extension/manifest.json")
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(f)
		var m struct {
			Version        string
			Background     map[string]any
			ContentScripts []struct{ JS []string } `json:"content_scripts"`
			Icons          map[string]string
		}
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		if m.Version != version.AppVersion || m.Background[key] == nil || len(m.Background) != 1 {
			t.Fatalf("%s: %s", browser, raw)
		}
		for _, name := range append(m.ContentScripts[0].JS, m.Icons["128"], "popup.html", "background.js") {
			if !names[name] {
				t.Errorf("%s: %s is missing", browser, name)
			}
		}
	}
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/save.user.js", nil))
	if body := w.Body.String(); w.Code != 200 || !strings.HasPrefix(body, "// ==UserScript==") || !strings.Contains(body, "@version      "+version.AppVersion) || !strings.Contains(body, "tgdlPosts") {
		t.Fatalf("userscript %d", w.Code)
	}
	w = httptest.NewRecorder()
	a.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/save.plugin", nil))
	body := w.Body.String()
	for _, want := range []string{`__version__ = "` + version.AppVersion + `"`, `"save": "เก็บเข้าเซิร์ฟเวอร์ของฉัน"`, `"OTHER_ACCOUNT": "Akun`, `"zh": {`, "class SaveToServer(BasePlugin)"} {
		if !strings.Contains(body, want) {
			t.Errorf("plugin lacks %s", want)
		}
	}
	if w.Code != 200 || strings.Contains(body, "{texts}") || strings.Contains(body, `\'`) {
		t.Fatalf("plugin %d", w.Code)
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		return
	}
	check := exec.Command(python, "-I", "-X", "utf8", "-c", "import ast,sys; t=ast.parse(sys.stdin.read()); [ast.literal_eval(n.value) for n in t.body if isinstance(n,ast.Assign)]")
	check.Stdin = strings.NewReader(body)
	if out, err := check.CombinedOutput(); err != nil {
		t.Fatalf("plugin is no Python: %s", out)
	}
}
