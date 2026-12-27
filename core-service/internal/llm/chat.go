// Package llm talks to language models: free and paid services that speak the
// OpenAI chat form, and a model that runs on this machine.
package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Message is one turn. Pictures are JPEG files.
type Message struct {
	Role     string // system, user or assistant
	Text     string
	Pictures [][]byte
}

// Ask is a question to a model.
type Ask struct {
	Messages []Message
	Most     int             // tokens of the answer
	Schema   json.RawMessage // the answer is JSON of this form
	Heard    func(piece string)
	Cut      *bool // set to whether the answer broke off at Most
}

// Engine is an address that speaks the OpenAI chat form, with one model.
type Engine struct {
	Endpoint string // without /chat/completions
	Key      string
	Model    string
	Also     []string       // models the service itself goes on to (OpenRouter)
	Extra    map[string]any // what this service wants besides
	Slow     bool           // runs on a machine without much power
	HTTP     *http.Client
}

// Problem is an answer that is no answer.
type Problem struct {
	Status  int // 0: nothing usable came back
	Message string
	After   time.Duration // the service asks to wait this long; 0: it does not say
	Daily   bool          // the allowance of the day is used up
	TooLong bool          // the model takes shorter questions only
}

func (p *Problem) Error() string {
	if p.Status == 0 {
		return p.Message
	}
	return fmt.Sprintf("%d: %s", p.Status, p.Message)
}

// silent ends an answer in which nothing moves for this long. A small machine
// reads a long question for minutes, so such an engine gets longer.
const (
	silent     = 90 * time.Second
	silentSlow = 10 * time.Minute
)

// plain remembers the models that refuse the extras: 1 without what makes them
// think less, 2 also without a form for the answer.
var plain sync.Map

// Chat asks and returns the whole answer.
func (e *Engine) Chat(ctx context.Context, ask Ask) (string, error) {
	name := e.Endpoint + "|" + e.Model
	level := 0
	if v, ok := plain.Load(name); ok {
		level = v.(int)
	}
	for {
		text, err := e.try(ctx, ask, level)
		var p *Problem
		if errors.As(err, &p) && (p.Status == http.StatusBadRequest || p.Status == http.StatusUnprocessableEntity) && !p.TooLong && level < 2 {
			level++
			if level == 1 && len(e.Extra) == 0 {
				level = 2
			}
			if level == 2 && ask.Schema == nil {
				return "", err
			}
			continue
		}
		if err == nil && level > 0 {
			plain.Store(name, level)
		}
		return text, err
	}
}

func (e *Engine) try(ctx context.Context, ask Ask, level int) (string, error) {
	body := map[string]any{"model": e.Model, "messages": e.messages(ask), "max_tokens": ask.Most, "temperature": 0.2, "stream": true}
	if len(e.Also) > 0 {
		body["models"] = append([]string{e.Model}, e.Also...)
	}
	if level < 1 {
		for k, v := range e.Extra {
			body[k] = v
		}
	}
	if ask.Schema != nil && level < 2 {
		body["response_format"] = map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": "answer", "strict": true, "schema": ask.Schema}}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	wait := silent
	if e.Slow {
		wait = silentSlow
	}
	watch := time.AfterFunc(wait, func() { cancel(&Problem{Message: "the model did not answer in time"}) })
	defer watch.Stop()
	res, err := e.send(ctx, http.MethodPost, "/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return "", because(ctx, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", refusal(res)
	}
	text, cut, err := listen(res, func() { watch.Reset(wait) }, ask.Heard)
	if err != nil {
		return "", because(ctx, err)
	}
	if strings.TrimSpace(text) == "" {
		return "", &Problem{Message: "the model gave an empty answer"}
	}
	if ask.Cut != nil {
		*ask.Cut = cut
	}
	return text, nil
}

func because(ctx context.Context, err error) error {
	var p *Problem
	if errors.As(context.Cause(ctx), &p) {
		return p
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.As(err, &p) {
		return p
	}
	return &Problem{Message: "no answer from the service"} // the address may hold a secret
}

func (e *Engine) messages(ask Ask) []map[string]any {
	out := make([]map[string]any, 0, len(ask.Messages))
	for i, m := range ask.Messages {
		text := m.Text
		if i == 0 && ask.Schema != nil {
			// Also said in words, for models that do not know the form.
			text += "\n\nAnswer with one JSON object of this form and nothing else:\n" + string(ask.Schema)
		}
		if len(m.Pictures) == 0 {
			out = append(out, map[string]any{"role": m.Role, "content": text})
			continue
		}
		parts := []map[string]any{}
		for _, p := range m.Pictures {
			parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(p)}})
		}
		out = append(out, map[string]any{"role": m.Role, "content": append(parts, map[string]any{"type": "text", "text": text})})
	}
	return out
}

func (e *Engine) send(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(e.Endpoint, "/")+path, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if e.Key != "" {
		req.Header.Set("Authorization", "Bearer "+e.Key)
	}
	return e.HTTP.Do(req)
}

// listen reads an answer that comes in pieces, or in one from a service that
// does not do pieces. cut: it was not finished.
func listen(res *http.Response, moved func(), heard func(string)) (text string, cut bool, err error) {
	var all strings.Builder
	think := thoughts{say: func(piece string) {
		all.WriteString(piece)
		if heard != nil {
			heard(piece)
		}
	}}
	type part struct {
		Content string `json:"content"`
	}
	take := func(raw []byte) (done bool, err error) {
		var chunk struct {
			Choices []struct {
				Delta   part   `json:"delta"`
				Message part   `json:"message"`
				Finish  string `json:"finish_reason"`
			} `json:"choices"`
			Error json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal(raw, &chunk); err != nil {
			return false, nil // comments and events of other kinds
		}
		if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
			status, message := readError(raw)
			return true, &Problem{Status: status, Message: message}
		}
		if len(chunk.Choices) > 0 {
			think.hear(chunk.Choices[0].Delta.Content + chunk.Choices[0].Message.Content)
			cut = cut || chunk.Choices[0].Finish == "length"
		}
		return false, nil
	}
	if !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		raw, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
		if err != nil {
			return "", false, err
		}
		_, err = take(raw)
		think.end()
		return all.String(), cut, err
	}
	lines := bufio.NewScanner(res.Body)
	lines.Buffer(make([]byte, 1<<16), 8<<20)
	for lines.Scan() {
		moved()
		data, ok := bytes.CutPrefix(lines.Bytes(), []byte("data:"))
		if !ok {
			continue
		}
		if data = bytes.TrimSpace(data); string(data) == "[DONE]" {
			break
		}
		if done, err := take(data); done || err != nil {
			return "", false, err
		}
	}
	think.end()
	return all.String(), cut, lines.Err()
}

// thoughts leaves out what some models write between <think> and </think>
// before they answer.
type thoughts struct {
	say    func(string)
	held   string
	inside bool
	past   bool // the answer has begun
}

func (t *thoughts) hear(piece string) {
	if piece == "" {
		return
	}
	if t.past {
		t.say(piece)
		return
	}
	t.held += piece
	if t.inside {
		if _, after, ok := strings.Cut(t.held, "</think>"); ok {
			t.held, t.inside = strings.TrimLeft(after, "\n "), false
		} else {
			return
		}
	}
	start := strings.TrimLeft(t.held, "\n ")
	if strings.HasPrefix(start, "<think>") {
		t.held, t.inside = "", true
		t.hear(strings.TrimPrefix(start, "<think>"))
		return
	}
	if start == "" || strings.HasPrefix("<think>", start) {
		return // could still become one
	}
	t.past, t.held = true, ""
	t.say(start)
}

func (t *thoughts) end() {
	if !t.past && !t.inside && t.held != "" {
		t.say(t.held)
	}
	t.held = ""
}

var (
	retryIn = regexp.MustCompile(`(?i)(?:retry|try again) in ([0-9.]+(?:ms|h|m|s)(?:[0-9.]+s)?)`)
	delay   = regexp.MustCompile(`"retryDelay":\s*"([0-9.]+s)"`)
	tooLong = regexp.MustCompile(`(?i)context.{0,40}(?:length|size|window)|(?:prompt|input|request|messages?).{0,40}too (?:long|large)|too many (?:input )?tokens|maximum.{0,30}tokens|exceeds?.{0,40}(?:context|tokens)`)
	daily   = regexp.MustCompile(`(?i)per.?day|\bRPD\b|\bTPD\b|daily`)
)

// refusal says why a service did not answer and how long to leave it alone.
func refusal(res *http.Response) *Problem {
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	_, message := readError(raw)
	if message == "" {
		message = http.StatusText(res.StatusCode)
	}
	p := &Problem{Status: res.StatusCode, Message: message}
	if seconds, err := strconv.ParseFloat(res.Header.Get("Retry-After"), 64); err == nil && seconds > 0 {
		p.After = time.Duration(seconds * float64(time.Second))
	}
	for _, find := range []*regexp.Regexp{delay, retryIn} {
		if m := find.FindSubmatch(raw); p.After == 0 && m != nil {
			p.After, _ = time.ParseDuration(string(m[1]))
		}
	}
	p.TooLong = p.Status == http.StatusRequestEntityTooLarge || (p.Status == http.StatusBadRequest || p.Status == http.StatusUnprocessableEntity) && tooLong.Match(raw)
	p.Daily = p.Status == http.StatusTooManyRequests && daily.Match(raw)
	return p
}

// readError finds the message in the forms services use for it.
func readError(raw []byte) (status int, message string) {
	type inner struct {
		Code     json.RawMessage `json:"code"`
		Message  string          `json:"message"`
		Metadata struct {
			Raw string `json:"raw"`
		} `json:"metadata"`
	}
	var body struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	var list []json.RawMessage // Google wraps it in a list
	if json.Unmarshal(raw, &list) == nil && len(list) > 0 {
		raw = list[0]
	}
	if json.Unmarshal(raw, &body) != nil {
		return 0, ""
	}
	var e inner
	if json.Unmarshal(body.Error, &e) != nil {
		_ = json.Unmarshal(body.Error, &e.Message)
	}
	_ = json.Unmarshal(e.Code, &status)
	message = e.Message
	if message == "" {
		message = body.Message
	}
	if e.Metadata.Raw != "" && len(e.Metadata.Raw) < 300 {
		message += " (" + e.Metadata.Raw + ")"
	}
	if r := []rune(message); len(r) > 400 {
		message = string(r[:400]) + "…"
	}
	return status, message
}

// ReadJSON reads the JSON object in an answer, whatever is written around it.
func ReadJSON(answer string, to any) error {
	from, end := strings.IndexByte(answer, '{'), strings.LastIndexByte(answer, '}')
	if from < 0 || end < from {
		return errors.New("the model did not answer in the form it was asked for")
	}
	if json.Unmarshal([]byte(answer[from:end+1]), to) != nil {
		return errors.New("the model did not answer in the form it was asked for")
	}
	return nil
}
