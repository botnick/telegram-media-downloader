package speechserver

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/asr"
	"github.com/botnick/telegram-media-downloader/core-service/internal/speech"
)

const testKey = "secret-key"

type fakeRecording func(ctx context.Context, samples []int16) (asr.Result, error)

func (f fakeRecording) TranscribeAll(ctx context.Context, samples []int16) (asr.Result, bool, error) {
	result, err := f(ctx, samples)
	return result, false, err
}

func testServer(t *testing.T, say fakeRecording) (*Server, *httptest.Server) {
	t.Helper()
	s := New(Config{Dir: t.TempDir(), Key: testKey, Pack: speech.Every, FFmpeg: func() string { return "" }, Log: t.Logf})
	s.ready = true
	s.begin = func(language string) recording {
		return fakeRecording(func(ctx context.Context, samples []int16) (asr.Result, error) {
			result, err := say(ctx, samples)
			if result.Language == "" {
				result.Language = language
			}
			return result, err
		})
	}
	server := httptest.NewServer(s.Handler())
	t.Cleanup(server.Close)
	return s, server
}

func wav(seconds int, level int16) []byte {
	samples := make([]int16, seconds*asr.SampleRate)
	for i := range samples {
		samples[i] = level
	}
	var out bytes.Buffer
	size := uint32(2 * len(samples))
	for _, field := range []any{[]byte("RIFF"), size + 40, []byte("WAVELIST"), uint32(3), []byte("abc\x00"), []byte("fmt "), uint32(16), uint16(1), uint16(1), uint32(16000), uint32(32000), uint16(2), uint16(16), []byte("data"), size, samples} {
		_ = binary.Write(&out, binary.LittleEndian, field)
	}
	return out.Bytes()
}

func form(file []byte, fields ...string) (io.Reader, string) {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for i := 0; i < len(fields); i += 2 {
		_ = w.WriteField(fields[i], fields[i+1])
	}
	if file != nil {
		part, _ := w.CreateFormFile("file", "a.wav")
		_, _ = part.Write(file)
	}
	_ = w.Close()
	return &body, w.FormDataContentType()
}

func send(t *testing.T, server *httptest.Server, key string, file []byte, fields ...string) (*http.Response, string) {
	t.Helper()
	body, kind := form(file, fields...)
	req, _ := http.NewRequestWithContext(t.Context(), "POST", server.URL+"/v1/audio/transcriptions", body)
	req.Header.Set("Content-Type", kind)
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res, string(raw)
}

func TestAnswers(t *testing.T) {
	parts := 0
	_, server := testServer(t, func(_ context.Context, samples []int16) (asr.Result, error) {
		parts++
		return asr.Result{Segments: []asr.Segment{{Start: 500, End: 1500, Text: fmt.Sprintf("a <%d>", parts)}}}, nil
	})
	sound := wav(150, 1000) // two parts
	for format, want := range map[string]string{
		"":     `{"text":"a <1> a <2>"}`,
		"text": "a <1> a <2>",
		"srt":  "1\n00:00:00,500 --> 00:00:01,500\na <1>\n\n2\n00:0",
		"vtt":  "WEBVTT\n\n00:00:00.500 --> 00:00:01.500\na &lt;1&gt;\n",
	} {
		parts = 0
		if res, body := send(t, server, testKey, sound, "response_format", format, "model", "whatever"); res.StatusCode != 200 || !strings.HasPrefix(body, want) {
			t.Errorf("%q = %d %q", format, res.StatusCode, body)
		}
	}
	parts = 0
	res, body := send(t, server, testKey, sound, "response_format", "verbose_json", "language", "th-TH")
	var got struct {
		Language string
		Duration float64
		Segments []struct{ Start, End float64 }
		Tgdl     struct{ Model string }
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil || res.StatusCode != 200 {
		t.Fatal(err, body)
	}
	if got.Language != "th" || got.Duration != 150 || len(got.Segments) != 2 || got.Segments[1].Start < 105 || got.Tgdl.Model != "built-in/all" {
		t.Errorf("%+v", got)
	}
	parts = 0
	if res, body := send(t, server, testKey, wav(1, 1000), "stream", "true"); res.Header.Get("Content-Type") != "text/event-stream" || !strings.Contains(body, `"type":"transcript.text.done"`) {
		t.Errorf("stream = %q", body)
	}
	// Silence is not shown to the models.
	parts = 0
	if _, body := send(t, server, testKey, wav(1, 0), "response_format", "verbose_json"); parts != 0 || !strings.Contains(body, `"segments":[]`) || !strings.Contains(body, `"text":""`) {
		t.Errorf("silence = %q", body)
	}
}

// The dashboard's own client gets what the engine said, untouched.
func TestDashboardClient(t *testing.T) {
	asked := 0
	_, server := testServer(t, func(context.Context, []int16) (asr.Result, error) {
		asked++
		return asr.Result{Language: "en", Segments: []asr.Segment{{Start: 0, End: 1000, Text: "yes"}, {Start: 1000, End: 40000, Text: "yes"}}}, nil
	})
	endpoint, err := asr.Endpoint(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	loud := make([]int16, 60*asr.SampleRate)
	for i := range loud {
		loud[i] = 5000
	}
	engine := &asr.Engine{Endpoint: endpoint, Key: testKey, HTTP: asr.NewHTTPClient()}
	result, windows, err := engine.TranscribeAll(t.Context(), loud)
	if err != nil || windows || asked != 1 || len(result.Segments) != 2 || result.Segments[1].End != 40000 || result.Model != "built-in/all" || result.Language != "en" {
		t.Errorf("%+v %v %v after %d", result, windows, err, asked)
	}
	engine.Key = "wrong"
	var refused *asr.Error
	if _, _, err := engine.TranscribeAll(t.Context(), loud); !errors.As(err, &refused) || refused.Status != 401 || asked != 1 {
		t.Errorf("wrong key: %v", err)
	}
}

func TestRefusals(t *testing.T) {
	s, server := testServer(t, func(context.Context, []int16) (asr.Result, error) { return asr.Result{}, errors.New("broke") })
	sound := wav(1, 1000)
	check := func(name string, res *http.Response, body string, status int, code string) {
		t.Helper()
		var got struct {
			Error struct{ Message, Code string }
		}
		if err := json.Unmarshal([]byte(body), &got); err != nil || res.StatusCode != status || got.Error.Code != code || got.Error.Message == "" {
			t.Errorf("%s = %d %s", name, res.StatusCode, body)
		}
	}
	res, body := send(t, server, "", sound)
	check("no key", res, body, 401, "invalid_api_key")
	res, body = send(t, server, testKey+"x", sound)
	check("wrong key", res, body, 401, "invalid_api_key")
	res, body = send(t, server, testKey, nil)
	check("no file", res, body, 400, "missing_file")
	res, body = send(t, server, testKey, sound, "response_format", "doc")
	check("format", res, body, 400, "invalid_response_format")
	res, body = send(t, server, testKey, sound, "language", "klingon")
	check("language", res, body, 400, "invalid_language")
	res, body = send(t, server, testKey, []byte("nonsense, and no ffmpeg"))
	check("not sound", res, body, 400, "invalid_file")
	res, body = send(t, server, testKey, sound)
	check("engine broke", res, body, 500, "server_error")

	s.line.Store(maxLine)
	res, body = send(t, server, testKey, sound)
	check("full", res, body, 429, "rate_limit_exceeded")
	if res.Header.Get("Retry-After") == "" || s.line.Load() != maxLine {
		t.Error("the line is not counted right")
	}
	s.line.Store(0)
	s.ready = false
	res, body = send(t, server, testKey, sound)
	check("not ready", res, body, 503, "not_ready")
	if res.Header.Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
	get := func(path, key string) int {
		req, _ := http.NewRequestWithContext(t.Context(), "GET", server.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+key)
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	for _, test := range []struct {
		path, key string
		want      int
	}{{"/health", "", 200}, {"/", "", 200}, {"/v1/models", "", 401}, {"/v1/models", testKey, 200}, {"/v1/models/built-in/all", testKey, 200}, {"/models/whisper-1", testKey, 200}, {"/v1/models/x", testKey, 404}, {"/nothing", "", 404}} {
		if got := get(test.path, test.key); got != test.want {
			t.Errorf("%s = %d", test.path, got)
		}
	}
}

func TestOneAtATimeAndLeaving(t *testing.T) {
	started, release := make(chan struct{}, 9), make(chan struct{})
	stopped := make(chan struct{}, 9)
	s, server := testServer(t, func(ctx context.Context, _ []int16) (asr.Result, error) {
		started <- struct{}{}
		select {
		case <-release:
			return asr.Result{Segments: []asr.Segment{{Text: "done"}}}, nil
		case <-ctx.Done():
			stopped <- struct{}{}
			return asr.Result{}, ctx.Err()
		}
	})
	ask := func(ctx context.Context) error {
		body, kind := form(wav(1, 1000))
		req, _ := http.NewRequestWithContext(ctx, "POST", server.URL+"/v1/audio/transcriptions", body)
		req.Header.Set("Content-Type", kind)
		req.Header.Set("Authorization", "Bearer "+testKey)
		res, err := server.Client().Do(req)
		if err == nil {
			_ = res.Body.Close()
		}
		return err
	}
	ctx, leave := context.WithCancel(t.Context())
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- ask(ctx) }()
	<-started
	go func() { second <- ask(t.Context()) }()
	for s.line.Load() != 2 {
		time.Sleep(time.Millisecond)
	}
	select {
	case <-started:
		t.Fatal("two at a time")
	case <-time.After(50 * time.Millisecond):
	}
	leave() // the work for nobody ends, and the next one starts
	<-stopped
	<-started
	close(release)
	if err := <-second; err != nil || <-first == nil {
		t.Error(err)
	}
}

func TestPrepareTriesAgain(t *testing.T) {
	tries := 0
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if tries++; tries < 3 {
			w.WriteHeader(502)
			return
		}
		_, _ = w.Write([]byte("model"))
	}))
	defer source.Close()
	s := New(Config{Dir: t.TempDir(), Key: testKey, Pack: speech.ThaiEnglish, Log: t.Logf})
	s.patience = time.Millisecond
	s.files = []speech.File{{Name: "m", URL: source.URL, Size: 5, SHA256: "9372c470eeadd5ecd9c3c74c2b3cb633f8e2f2fad799250a0f70d652b6b825e4"}}
	if s.ready {
		t.Fatal("ready without models")
	}
	s.Prepare(t.Context())
	if !s.ready || s.problem != "" || tries != 3 {
		t.Errorf("ready %v, %q, %d tries", s.ready, s.problem, tries)
	}
	// The timer for the memory does not block anybody.
	s.turn <- struct{}{}
	s.leave()
	s.turn <- struct{}{}
	s.leave()
	s.idle.Stop()
}
