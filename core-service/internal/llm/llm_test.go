package llm

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func service(t *testing.T, answer func(w http.ResponseWriter, body map[string]any)) *Engine {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := map[string]any{}
		_ = json.Unmarshal(raw, &body)
		answer(w, body)
	}))
	t.Cleanup(server.Close)
	return &Engine{Endpoint: server.URL + "/v1", Key: "k", Model: t.Name(), HTTP: server.Client()}
}

func pieces(w http.ResponseWriter, all ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, p := range all {
		raw, _ := json.Marshal(p)
		fmt.Fprintf(w, ": waiting\n\ndata: {\"choices\":[{\"delta\":{\"content\":%s}}]}\n\n", raw)
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}

func TestAnswersInPieces(t *testing.T) {
	for _, c := range []struct {
		in   []string
		want string
	}{
		{[]string{"สวัส", "ดี"}, "สวัสดี"},
		{[]string{"<th", "ink>so he asks", "…</thi", "nk>\n\nFour", " [2]"}, "Four [2]"},
		{[]string{"<", "b>bold"}, "<b>bold"},
		{[]string{"<think>\n\n</think>\n\nYes"}, "Yes"},
	} {
		e := service(t, func(w http.ResponseWriter, _ map[string]any) { pieces(w, c.in...) })
		heard := ""
		got, err := e.Chat(t.Context(), Ask{Messages: []Message{{Role: "user", Text: "?"}}, Most: 10, Heard: func(p string) { heard += p }})
		if err != nil || got != c.want || heard != c.want {
			t.Errorf("%q: %q, heard %q, %v", c.in, got, heard, err)
		}
	}
	whole := service(t, func(w http.ResponseWriter, _ map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"all at once"}}]}`)
	})
	if got, err := whole.Chat(t.Context(), Ask{Messages: []Message{{Role: "user", Text: "?"}}}); err != nil || got != "all at once" {
		t.Errorf("%q %v", got, err)
	}
}

func TestExtrasAreDroppedWhenRefused(t *testing.T) {
	asked := 0
	e := service(t, func(w http.ResponseWriter, body map[string]any) {
		asked++
		if body["reasoning_effort"] != nil || body["response_format"] != nil {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"message":"unknown field"}}`)
			return
		}
		pieces(w, "Sure: {\"a\":1} ok")
	})
	e.Extra = map[string]any{"reasoning_effort": "low"}
	ask := Ask{Messages: []Message{{Role: "system", Text: "?"}}, Schema: json.RawMessage(`{"type":"object"}`)}
	for _, want := range []int{3, 4} { // the second time it is known
		got, err := e.Chat(t.Context(), ask)
		var v struct{ A int }
		if err != nil || ReadJSON(got, &v) != nil || v.A != 1 || asked != want {
			t.Fatalf("%q %v asked %d", got, err, asked)
		}
	}
	if ReadJSON("no", &struct{}{}) == nil || ReadJSON("} {", &struct{}{}) == nil {
		t.Error("read JSON out of nothing")
	}
}

func TestRefusals(t *testing.T) {
	for _, c := range []struct {
		status int
		header string
		body   string
		after  time.Duration
		daily  bool
	}{
		{429, "7", `{"error":{"message":"slow down"}}`, 7 * time.Second, false},
		{429, "", `[{"error":{"code":429,"message":"Quota exceeded for metric: GenerateRequestsPerDayPerProjectPerModel","details":[{"retryDelay": "31.5s"}]}}]`, 31500 * time.Millisecond, true},
		{429, "", `{"error":{"message":"Rate limit reached on tokens per minute. Please try again in 2m59.56s."}}`, 179560 * time.Millisecond, false},
		{401, "", `{"error":"no"}`, 0, false},
		{502, "", `<html>`, 0, false},
	} {
		e := service(t, func(w http.ResponseWriter, _ map[string]any) {
			if c.header != "" {
				w.Header().Set("Retry-After", c.header)
			}
			w.WriteHeader(c.status)
			fmt.Fprint(w, c.body)
		})
		_, err := e.Chat(t.Context(), Ask{Messages: []Message{{Role: "user", Text: "?"}}})
		var p *Problem
		if !errors.As(err, &p) || p.Status != c.status || p.After != c.after || p.Daily != c.daily || p.Message == "" {
			t.Errorf("%s: %+v", c.body, p)
		}
	}
	inside := service(t, func(w http.ResponseWriter, _ map[string]any) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"error\":{\"code\":502,\"message\":\"upstream\"}}\n\n")
	})
	var p *Problem
	if _, err := inside.Chat(t.Context(), Ask{Messages: []Message{{Role: "user", Text: "?"}}}); !errors.As(err, &p) || p.Status != 502 {
		t.Errorf("%v", err)
	}
	gone := &Engine{Endpoint: "http://127.0.0.1:1/v1", Key: "secret", HTTP: http.DefaultClient}
	if _, err := gone.Chat(t.Context(), Ask{Messages: []Message{{Role: "user", Text: "?"}}}); err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("%v", err)
	}
}

func TestTooLongAndCutOff(t *testing.T) {
	for body, want := range map[string]bool{
		`{"error":{"message":"This model's maximum context length is 8192 tokens. However, your messages resulted in 9000 tokens"}}`: true,
		`{"error":{"message":"request (9000 tokens) exceeds the available context size (8192 tokens), try increasing it"}}`:          true,
		`{"error":{"message":"Input token count exceeds the maximum number of tokens allowed"}}`:                                     true,
		`{"error":{"message":"unknown field reasoning_effort"}}`:                                                                     false,
	} {
		asked := 0
		e := service(t, func(w http.ResponseWriter, _ map[string]any) { asked++; w.WriteHeader(400); fmt.Fprint(w, body) })
		e.Extra = map[string]any{"reasoning_effort": "low"}
		_, err := e.Chat(t.Context(), Ask{Messages: []Message{{Role: "user", Text: "?"}}})
		var p *Problem
		if !errors.As(err, &p) || p.TooLong != want || want && asked != 1 {
			t.Errorf("%s: %+v, asked %d", body, p, asked)
		}
	}
	for end, want := range map[string]bool{"stop": false, "length": true} {
		e := service(t, func(w http.ResponseWriter, _ map[string]any) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"half\"}}]}\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":%q}]}\n\ndata: [DONE]\n\n", end)
		})
		cut := !want
		if _, err := e.Chat(t.Context(), Ask{Messages: []Message{{Role: "user", Text: "?"}}, Cut: &cut}); err != nil || cut != want {
			t.Errorf("%s: %v %v", end, cut, err)
		}
	}
}

func TestPick(t *testing.T) {
	list := []Model{{ID: "nvidia/nemotron-3-ultra-550b-a55b:free", Free: true}, {ID: "google/gemma-4-31b-it"}, {ID: "google/gemma-4-31b-it:free", Free: true}, {ID: "openrouter/free", Free: true},
		{ID: "z-ai/glm-5.3:free", Free: true}, {ID: "qwen/qwen4:free", Free: true}, {ID: "qwen/qwen5"}}
	open, _ := Find("openrouter")
	if got := open.Pick(list); !slices.Equal(got, []string{"google/gemma-4-31b-it:free", "z-ai/glm-5.3:free", "qwen/qwen4:free", "openrouter/free"}) {
		t.Errorf("%q", got)
	}
	if got := open.Pick(nil); len(got) == 0 {
		t.Error("no model without a list")
	}
	for in, want := range map[string]string{"192.168.1.5:11434": "http://192.168.1.5:11434/v1", "https://api.x.ai/v1/": "https://api.x.ai/v1", "https://a.b/openai/chat/completions": "https://a.b/openai", "ftp://a": "", "": "", "http://u:p@h": ""} {
		if got, _ := Address(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

func TestUnpackStaysInItsFolder(t *testing.T) {
	var raw bytes.Buffer
	z := gzip.NewWriter(&raw)
	w := tar.NewWriter(z)
	heads := []*tar.Header{
		{Name: "llama/llama-server", Typeflag: tar.TypeReg, Mode: 0o755, Size: 2},
		{Name: "llama/../../../evil", Typeflag: tar.TypeReg, Mode: 0o644, Size: 2},
		{Name: "llama/lib.so.1", Typeflag: tar.TypeSymlink, Linkname: "../../lib.so.1.2"},
	}
	if runtime.GOOS == "windows" {
		heads = heads[:2] // its archives have no links, and making one needs a right
	}
	for _, h := range heads {
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			_, _ = w.Write([]byte("ok"))
		}
	}
	_, _ = w.Close(), z.Close()
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.tar.gz")
	if err := os.WriteFile(archive, raw.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 { // also over an older one
		if err := unpack(archive, filepath.Join(dir, "p")); err != nil {
			t.Fatal(err)
		}
	}
	if link, _ := os.Readlink(filepath.Join(dir, "p", "lib.so.1")); link != "lib.so.1.2" && runtime.GOOS != "windows" {
		t.Errorf("link %q", link)
	}
	if info, err := os.Stat(filepath.Join(dir, "p", "llama-server")); err != nil || info.Mode()&0o100 == 0 && os.PathSeparator == '/' {
		t.Errorf("%v %v", info, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Errorf("%v", entries)
	}
}

// With the real program and model: TGDL_LLM_DIR is a folder that has them.
func TestRealModel(t *testing.T) {
	dir := os.Getenv("TGDL_LLM_DIR")
	if dir == "" {
		t.Skip("TGDL_LLM_DIR is not set")
	}
	l := NewLocal(dir)
	defer l.Stop()
	for _, q := range []string{"What is 2+3? Answer with the number only.", "เมืองหลวงของไทยคืออะไร ตอบสั้นๆ"} {
		start := time.Now()
		got, err := l.Chat(t.Context(), Small, 0, Ask{Messages: []Message{{Role: "user", Text: q}}, Most: 50})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s (%v)", got, time.Since(start).Round(time.Millisecond))
	}
	r := l.running
	l.Stop()
	select {
	case <-r.ended:
	default:
		t.Error("still running")
	}
}
