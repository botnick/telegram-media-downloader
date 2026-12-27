// Package asr turns speech into text through any engine that speaks the
// OpenAI transcription API: a self-hosted Whisper server or a cloud service.
package asr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	endpointPath = "/audio/transcriptions"
	maxAnswer    = 32 << 20
	// A small server without a graphics card needs minutes for one part.
	requestTimeout = 30 * time.Minute
)

// Segment is a piece of text and when it is spoken.
type Segment struct {
	Start int64  `json:"s"` // milliseconds
	End   int64  `json:"e"`
	Text  string `json:"t"`
}

// Result is the answer for one part of a recording.
type Result struct {
	Segments []Segment
	Language string
	Timed    bool // the engine said when each segment starts
	// Model is set when the answer comes from this program on another
	// computer (tgdl-server speech-server). Nothing has to be made up for.
	Model string
}

// Engine is where and how to ask.
type Engine struct {
	Endpoint string
	Key      string
	Model    string
	Language string // empty: the engine detects it
	Plain    bool   // the engine or model gives text without times
	HTTP     *http.Client
}

// Error is an answer that is not a transcript.
type Error struct {
	Status     int
	Message    string
	RetryAfter time.Duration
}

func (e *Error) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("the engine answered HTTP %d", e.Status)
	}
	return fmt.Sprintf("the engine answered HTTP %d: %s", e.Status, e.Message)
}

// Unreachable reports an error from before the engine saw the request.
func Unreachable(err error) bool {
	var op *net.OpError
	var dns *net.DNSError
	return errors.As(err, &dns) || errors.As(err, &op) && op.Op == "dial"
}

// Endpoint completes the address an operator types: a server, its /v1 base,
// or the full path of the transcription call.
func Endpoint(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw != "" && !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", errors.New("this is not a web address")
	}
	u.Fragment = ""
	path := strings.TrimRight(u.Path, "/")
	switch {
	case path == "":
		path = "/v1" + endpointPath
	case strings.HasSuffix(path, endpointPath), strings.HasSuffix(path, "/inference"):
	default:
		path += endpointPath
	}
	u.Path, u.RawPath = path, ""
	return u.String(), nil
}

// NewHTTPClient follows no redirects: a POST would arrive as a GET, and the
// recording should go only where the operator said.
func NewHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	return &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// Ask sends one part in the format Plain says, without a second try.
func (e *Engine) Ask(ctx context.Context, samples []int16) (Result, error) {
	return e.ask(ctx, samples, e.Plain)
}

// Transcribe sends one part. Models that refuse the format with times are
// asked again for plain text; Result.Timed tells which it was.
func (e *Engine) Transcribe(ctx context.Context, samples []int16) (Result, error) {
	if e.Plain {
		return e.ask(ctx, samples, true)
	}
	result, err := e.ask(ctx, samples, false)
	var answer *Error
	if errors.As(err, &answer) && (answer.Status == http.StatusBadRequest || answer.Status == http.StatusUnprocessableEntity) {
		if plain, plainErr := e.ask(ctx, samples, true); plainErr == nil {
			return plain, nil
		}
	}
	return result, err
}

const (
	gapAtLeast = 3 * SampleRate // of sound as loud as the speech around it
	gapAsks    = 8              // for one part
)

// TranscribeAll sends one part of a recording and makes up for two habits of
// Whisper models. They sometimes stop listening in the middle of a window and
// skip the rest without saying so: loud stretches without text are asked
// again. And models that give no times write one text per window of 30
// seconds, which is cut off or runs in circles when it gets long (Thai needs
// three times the tokens of English): those get short pieces, and Plain is
// set for the rest of the recording.
//
// windows reports a model that never gives times within a window.
func (e *Engine) TranscribeAll(ctx context.Context, samples []int16) (result Result, windows bool, err error) {
	if !e.Plain {
		result, err = e.Transcribe(ctx, samples)
		if err != nil || len(result.Segments) == 0 || result.Model != "" {
			return result, false, err
		}
		long := 0
		for _, segment := range result.Segments {
			if segment.End-segment.Start > piece.Milliseconds() {
				long++
			}
		}
		if result.Timed && long == 0 {
			result.Segments, err = e.fillGaps(ctx, samples, result.Segments)
			return result, false, err
		}
		windows = !result.Timed || len(samples) > samplesIn(30*time.Second) && long >= len(result.Segments)-1
		if len(samples) <= samplesIn(piece) {
			return result, windows, nil
		}
		e.Plain = true
	}
	result = Result{Language: result.Language}
	for _, p := range Pieces(samples, samplesIn(piece), samplesIn(pieceSlack)) {
		if Silent(samples[p[0]:p[1]]) {
			continue
		}
		one, err := e.Ask(ctx, samples[p[0]:p[1]])
		if err != nil {
			return Result{}, windows, err
		}
		offset := int64(p[0]) * 1000 / SampleRate
		for _, segment := range one.Segments {
			segment.Start += offset
			segment.End += offset
			result.Segments = append(result.Segments, segment)
		}
		if result.Language == "" {
			result.Language = one.Language
		}
	}
	return result, windows, nil
}

func (e *Engine) fillGaps(ctx context.Context, samples []int16, segments []Segment) ([]Segment, error) {
	var heard, heardFor int64
	for _, segment := range segments {
		part := cut(samples, segment.Start, segment.End)
		heard += loudness(part) * int64(len(part))
		heardFor += int64(len(part))
	}
	if heardFor == 0 {
		return segments, nil
	}
	level, asks := max(heard/heardFor/3, silencePeak), 0
	for i := 0; i <= len(segments) && asks < gapAsks; i++ {
		from, to := int64(0), int64(len(samples))*1000/SampleRate
		if i > 0 {
			from = segments[i-1].End
		}
		if i < len(segments) {
			to = segments[i].Start
		}
		gap := cut(samples, from, to)
		if loudFor(gap, level) < gapAtLeast {
			continue
		}
		asks++
		more, err := e.Ask(ctx, gap)
		if err != nil {
			return nil, err
		}
		for j := range more.Segments {
			more.Segments[j].Start += from
			more.Segments[j].End += from
		}
		// The loop goes on with the gap after what was found.
		segments = slices.Insert(segments, i, more.Segments...)
	}
	return segments, nil
}

func cut(samples []int16, from, to int64) []int16 {
	start := min(max(from*SampleRate/1000, 0), int64(len(samples)))
	end := min(max(to*SampleRate/1000, start), int64(len(samples)))
	return samples[start:end]
}

// loudFor counts the samples in moments at least that loud.
func loudFor(samples []int16, level int64) int {
	n := 0
	for at := 0; at+quietWindow <= len(samples); at += quietWindow {
		if loudness(samples[at:at+quietWindow]) >= level {
			n += quietWindow
		}
	}
	return n
}

func loudness(samples []int16) int64 {
	if len(samples) == 0 {
		return 0
	}
	sum := int64(0)
	for _, s := range samples {
		sum += max(int64(s), -int64(s))
	}
	return sum / int64(len(samples))
}

func (e *Engine) ask(ctx context.Context, samples []int16, plain bool) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	body, contentType, err := e.form(samples, plain)
	if err != nil {
		return Result{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.Endpoint, body)
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", contentType)
	if e.Key != "" {
		req.Header.Set("Authorization", "Bearer "+e.Key)
	}
	res, err := e.HTTP.Do(req)
	if err != nil {
		return Result{}, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil {
		return Result{}, err
	}
	if res.StatusCode != http.StatusOK {
		return Result{}, &Error{Status: res.StatusCode, Message: errorText(raw), RetryAfter: retryAfter(res.Header.Get("Retry-After"))}
	}
	return parse(raw, int64(len(samples))*1000/SampleRate)
}

func (e *Engine) form(samples []int16, plain bool) (*bytes.Buffer, string, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	fields := [][2]string{{"model", e.Model}, {"response_format", "json"}, {"temperature", "0"}}
	if !plain {
		fields[1][1] = "verbose_json"
		fields = append(fields, [2]string{"timestamp_granularities[]", "segment"})
	}
	if e.Language != "" {
		fields = append(fields, [2]string{"language", e.Language})
	}
	for _, field := range fields {
		if err := form.WriteField(field[0], field[1]); err != nil {
			return nil, "", err
		}
	}
	file, err := form.CreateFormFile("file", "audio.wav")
	if err != nil {
		return nil, "", err
	}
	if err := writeWAV(file, samples); err != nil {
		return nil, "", err
	}
	if err := form.Close(); err != nil {
		return nil, "", err
	}
	return &body, form.FormDataContentType(), nil
}

func parse(raw []byte, length int64) (Result, error) {
	var answer struct {
		Text     *string `json:"text"`
		Language string  `json:"language"`
		Tgdl     struct {
			Model string `json:"model"`
		} `json:"tgdl"`
		Segments []struct {
			Start    float64  `json:"start"`
			End      float64  `json:"end"`
			Text     string   `json:"text"`
			NoSpeech *float64 `json:"no_speech_prob"`
			LogProb  *float64 `json:"avg_logprob"`
		} `json:"segments"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil || (answer.Text == nil && answer.Segments == nil) {
		return Result{}, errors.New("the answer is not a transcript; check the address")
	}
	result := Result{Language: answer.Language, Timed: len(answer.Segments) > 0, Model: answer.Tgdl.Model}
	at := int64(0)
	for _, s := range answer.Segments {
		text := unloop(strings.Join(strings.Fields(s.Text), " "))
		// Whisper's own rule for text it made up over silence or music.
		invented := s.NoSpeech != nil && s.LogProb != nil && *s.NoSpeech > 0.6 && *s.LogProb < -1
		if text == "" || invented {
			continue
		}
		start := min(max(milliseconds(s.Start), at), length)
		end := min(max(milliseconds(s.End), start), length)
		at = start
		// A decoder that got stuck repeats one line over and over.
		if n := len(result.Segments); n > 0 && result.Segments[n-1].Text == text && result.Model == "" {
			result.Segments[n-1].End = max(end, result.Segments[n-1].End)
			continue
		}
		result.Segments = append(result.Segments, Segment{Start: start, End: end, Text: text})
	}
	if len(answer.Segments) == 0 && answer.Text != nil {
		if text := strings.Join(strings.Fields(*answer.Text), " "); text != "" {
			result.Segments = []Segment{{End: length, Text: unloop(text)}}
		}
	}
	return result, nil
}

// unloop shortens a run of the same few letters at the end of a text: a
// decoder that lost its way repeats them until its limit.
func unloop(text string) string {
	const repeats, longest = 8, 40
	runes := []rune(text)
	for size := 1; size <= longest && size*repeats <= len(runes); size++ {
		start := len(runes) - size
		for start > 0 && runes[start-1] == runes[start-1+size] {
			start--
		}
		if len(runes)-start >= size*repeats {
			return strings.TrimSpace(string(runes[:start+size]))
		}
	}
	return text
}

func milliseconds(seconds float64) int64 {
	if math.IsNaN(seconds) || seconds < 0 {
		return 0
	}
	return int64(math.Round(min(seconds, 1e9) * 1000))
}

// errorText finds the message in the error shapes engines use.
func errorText(raw []byte) string {
	var answer struct {
		Error   json.RawMessage `json:"error"`
		Detail  json.RawMessage `json:"detail"`
		Message string          `json:"message"`
	}
	text := ""
	if json.Unmarshal(raw, &answer) == nil {
		text = answer.Message
		for _, field := range []json.RawMessage{answer.Error, answer.Detail} {
			var nested struct {
				Message string `json:"message"`
			}
			var plain string
			if json.Unmarshal(field, &plain) == nil && plain != "" {
				text = plain
			} else if json.Unmarshal(field, &nested) == nil && nested.Message != "" {
				text = nested.Message
			} else if text == "" && len(field) > 0 && string(field) != "null" {
				text = string(field)
			}
		}
	} else if !bytes.Contains(raw, []byte("<")) { // not a web page
		text = string(raw)
	}
	runes := []rune(strings.Join(strings.Fields(strings.ToValidUTF8(text, "")), " "))
	if len(runes) > 300 {
		return string(runes[:300]) + "…"
	}
	return string(runes)
}

func retryAfter(value string) time.Duration {
	if seconds, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && seconds > 0 {
		return time.Duration(min(seconds, 86400)) * time.Second
	}
	return 0
}
