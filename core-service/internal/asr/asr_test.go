package asr

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEndpoint(t *testing.T) {
	for raw, want := range map[string]string{
		"http://host:8000":                 "http://host:8000/v1/audio/transcriptions",
		"host:8000/":                       "http://host:8000/v1/audio/transcriptions",
		"https://api.example.com/v1/":      "https://api.example.com/v1/audio/transcriptions",
		"https://x.example/openai/v1":      "https://x.example/openai/v1/audio/transcriptions",
		"http://h/v1/audio/transcriptions": "http://h/v1/audio/transcriptions",
		"http://h:8080/inference":          "http://h:8080/inference",
		"https://h/v1?api-version=2":       "https://h/v1/audio/transcriptions?api-version=2",
		"":                                 "", "ftp://h/v1": "", "http://": "", "http://user:pass@h/": "",
	} {
		got, err := Endpoint(raw)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("Endpoint(%q) = %q, %v", raw, got, err)
		}
	}
}

func TestParseTidiesSegments(t *testing.T) {
	got, err := parse([]byte(`{"text":"a","segments":[{"start":-1,"end":2,"text":" one  two "},{"start":2,"end":3,"text":"la"},{"start":3,"end":4,"text":"la"},
		{"start":1,"end":99,"text":"end"},{"start":5,"end":6,"text":"  "}]}`), 10000)
	if err != nil || !got.Timed || len(got.Segments) != 3 || got.Segments[0] != (Segment{0, 2000, "one two"}) || got.Segments[1] != (Segment{2000, 4000, "la"}) || got.Segments[2] != (Segment{3000, 10000, "end"}) {
		t.Fatalf("%+v %v", got, err)
	}
	for _, raw := range []string{`<html>`, `{"ok":true}`, `[]`} {
		if _, err := parse([]byte(raw), 1); err == nil {
			t.Errorf("%s was taken for a transcript", raw)
		}
	}
}

func TestErrorText(t *testing.T) {
	for raw, want := range map[string]string{
		`{"error":{"message":"bad key"}}`: "bad key", `{"error":"nope"}`: "nope", `{"detail":"no model"}`: "no model",
		`{"detail":[{"msg":"x"}]}`: `[{"msg":"x"}]`, "<html>502</html>": "", "plain words": "plain words",
	} {
		if got := errorText([]byte(raw)); got != want {
			t.Errorf("errorText(%s) = %q", raw, got)
		}
	}
	if got := (&Error{Status: http.StatusTeapot}).Error(); !strings.Contains(got, "418") {
		t.Error(got)
	}
}

func TestQuietestCutsInTheGap(t *testing.T) {
	samples := make([]int16, 10*SampleRate)
	for i := range samples {
		samples[i] = 5000
		if i%2 == 0 {
			samples[i] = -32768
		}
	}
	for i := 7 * SampleRate; i < 7*SampleRate+SampleRate/2; i++ {
		samples[i] = 3
	}
	if cut := quietest(samples, 5*SampleRate); cut < 7*SampleRate || cut > 7*SampleRate+SampleRate/2 {
		t.Fatalf("cut at %d", cut)
	}
	if Silent(samples) || !Silent(samples[7*SampleRate:7*SampleRate+100]) {
		t.Fatal("silence is judged wrong")
	}
}

// The engine hears only the first 4 seconds of whatever it gets.
func TestLoudGapsAreAskedAgain(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		fmt.Fprintf(w, `{"text":"x","segments":[{"start":0,"end":4,"text":"call %d"}]}`, calls)
	}))
	defer server.Close()
	engine := &Engine{Endpoint: server.URL, HTTP: server.Client()}
	samples := make([]int16, 40*SampleRate)
	for i := 0; i < 20*SampleRate; i++ { // then silence
		samples[i] = int16(1000 - 2000*(i%2))
	}
	got, _, err := engine.TranscribeAll(context.Background(), samples)
	if err != nil || len(got.Segments) != 5 || got.Segments[4] != (Segment{16000, 20000, "call 5"}) {
		t.Fatalf("%+v %v", got.Segments, err)
	}
	calls = 0
	if got, _, _ = engine.TranscribeAll(context.Background(), samples[:6*SampleRate]); calls != 1 || len(got.Segments) != 1 {
		t.Fatalf("a short gap was asked: %d", calls)
	}
}

// A model without times answers one text per request.
func TestWindowModelsGetShortPieces(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls++; r.FormValue("response_format") == "verbose_json" {
			fmt.Fprint(w, `{"text":"x","segments":[{"start":0,"end":30,"text":"a"},{"start":30,"end":60,"text":"b"},{"start":60,"end":70,"text":"c"}]}`)
			return
		}
		fmt.Fprintf(w, `{"text":"piece %d"}`, calls)
	}))
	defer server.Close()
	engine := &Engine{Endpoint: server.URL, HTTP: server.Client()}
	samples := make([]int16, 70*SampleRate)
	for i := range samples {
		samples[i] = int16(1000 - 2000*(i%2))
	}
	got, windows, err := engine.TranscribeAll(context.Background(), samples)
	if err != nil || !windows || !engine.Plain || calls != 5 || len(got.Segments) != 4 || got.Segments[0].Text != "piece 2" || got.Segments[3].End != 70000 {
		t.Fatalf("%+v %v %v %d", got.Segments, windows, err, calls)
	}
}

func TestUnloop(t *testing.T) {
	for text, want := range map[string]string{
		"hello ha ha ha": "hello ha ha ha", "end" + strings.Repeat("ทา", 90) + "ท": "endทา", "ok" + strings.Repeat(" you", 30): "ok you", "": "",
	} {
		if got := unloop(text); got != want {
			t.Errorf("unloop(%.20q) = %q", text, got)
		}
	}
}
