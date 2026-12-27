package app

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/backup"
	"github.com/botnick/telegram-media-downloader/core-service/internal/llm"
	"github.com/botnick/telegram-media-downloader/core-service/internal/modelfile"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
)

// The assistant answers questions about the saved messages and files and sums
// up what a chat said. It asks the language models of the services a person
// connected, and one that runs on this server. Free services run out and
// change their models all the time, so a question goes on to the next model
// until one answers.

const (
	assistantKey   = "assistant"
	assistantLocal = "local"
	assistantFresh = 24 * time.Hour // how long a list of models is believed
)

type assistantEngine struct {
	ID      string   `json:"id"`
	Key     string   `json:"key,omitempty"` // sealed
	Account string   `json:"account,omitempty"`
	URL     string   `json:"url,omitempty"`    // of a service that is not in the list
	Model   string   `json:"model,omitempty"`  // chosen by a person
	Models  []string `json:"models,omitempty"` // chosen here
	At      int64    `json:"at,omitempty"`     // when
}

type assistantState struct {
	Engines []assistantEngine `json:"engines"`
	Local   string            `json:"local"`   // the pack of the built-in model
	Private bool              `json:"private"` // only what runs here answers
}

func (s assistantState) on() bool { return s.Local != "" || !s.Private && len(s.Engines) > 0 }

// localModel is *llm.Local.
type localModel interface {
	Missing([]modelfile.File) []modelfile.File
	Fetch(context.Context, *http.Client, modelfile.File, func(done int64)) error
	Chat(ctx context.Context, pack string, threads int, ask llm.Ask) (string, error)
	Keep(pack string) error
	Stop()
}

// newLocalModel is replaced in tests.
var newLocalModel = func(dir string) localModel { return llm.NewLocal(dir) }

type assistantService struct {
	app    *App
	local  localModel
	client *http.Client

	mu      sync.Mutex // guards everything below
	state   assistantState
	fetch   *speechDownload
	stop    context.CancelFunc   // of the download
	resting map[string]time.Time // service|model: not before
	takes   map[string]int       // service|model: letters of a question, when it refused more
	trouble map[string]string    // service: what it said last
	retryAt time.Time            // of the download
	waits   int
	shown   time.Time

	wake chan struct{}
}

func newAssistantService(a *App) *assistantService {
	return &assistantService{app: a, local: newLocalModel(filepath.Join(a.dataDir, "assistant")), client: &http.Client{}, resting: map[string]time.Time{}, takes: map[string]int{}, trouble: map[string]string{}, wake: make(chan struct{}, 1)}
}

func (s *assistantService) load(ctx context.Context) error {
	var raw string
	err := s.app.db.Reader.QueryRowContext(ctx, `SELECT value FROM kv WHERE key=?`, assistantKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return json.Unmarshal([]byte(raw), &s.state)
}

func (s *assistantService) saveLocked(ctx context.Context) error {
	raw, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	_, err = s.app.db.Writer.ExecContext(ctx, `INSERT INTO kv(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, assistantKey, string(raw), time.Now().UnixMilli())
	return err
}

func (s *assistantService) copyState() assistantState {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.state
	state.Engines = slices.Clone(state.Engines)
	return state
}

// run downloads the built-in model.
func (s *assistantService) run(ctx context.Context) {
	defer s.local.Stop()
	ticker := time.NewTicker(speechEvery)
	defer ticker.Stop()
	for ctx.Err() == nil {
		s.download(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.wake:
		}
	}
}

func (s *assistantService) download(ctx context.Context) {
	s.mu.Lock()
	pack, wait := s.state.Local, time.Until(s.retryAt)
	s.mu.Unlock()
	if pack == "" || wait > 0 {
		return
	}
	files := s.local.Missing(llm.Files(pack))
	if len(files) == 0 {
		return
	}
	_, total, _ := llm.About(pack)
	before := total
	for _, f := range files {
		before -= f.Size
	}
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	s.mu.Lock()
	if s.state.Local != pack {
		s.mu.Unlock()
		poke(s.wake)
		return
	}
	s.fetch, s.stop = &speechDownload{Done: before, Total: total}, cancel
	s.mu.Unlock()
	s.publish(true)
	var err error
	for _, f := range files {
		if err = s.local.Fetch(work, s.client, f, func(done int64) {
			s.mu.Lock()
			s.fetch = &speechDownload{Done: before + done, Total: total}
			s.mu.Unlock()
			s.publish(false)
		}); err != nil {
			break
		}
		before += f.Size
	}
	stopped := work.Err() != nil
	s.mu.Lock()
	s.fetch, s.stop = nil, nil
	switch {
	case stopped:
	case err != nil:
		s.logf("%v", err)
		s.trouble[assistantLocal] = truncateRunes(err.Error(), 300)
		s.retryAt = time.Now().Add(min(speechMaxWait, time.Minute<<min(s.waits, 10)))
		s.waits++
	default:
		delete(s.trouble, assistantLocal)
		s.waits = 0
	}
	s.mu.Unlock()
	if stopped && ctx.Err() == nil {
		// Another pack was chosen meanwhile. What was being written could not
		// be deleted until now on Windows.
		if err := s.local.Keep(s.copyState().Local); err != nil {
			s.logf("%v", err)
		}
		poke(s.wake)
	}
	s.publish(true)
}

func (s *assistantService) publish(now bool) {
	s.mu.Lock()
	if !now && time.Since(s.shown) < 500*time.Millisecond {
		s.mu.Unlock()
		return
	}
	s.shown = time.Now()
	fetch := s.fetch
	s.mu.Unlock()
	s.app.hub.Broadcast(ws.Event{Type: "assistant_status", Flat: true, Payload: map[string]any{"download": fetch}, Roles: []string{"admin"}})
}

func (s *assistantService) logf(format string, args ...any) {
	if s.app.output != nil {
		fmt.Fprintf(s.app.output, "Assistant: "+format+"\n", args...)
	}
}

func (s *assistantService) seal(ctx context.Context, key string) (string, error) {
	if key == "" {
		return "", nil
	}
	secret, err := s.app.shareSecret(ctx)
	if err != nil {
		return "", err
	}
	blob, err := backup.SealSecret(map[string]any{"key": key}, secret)
	return base64.StdEncoding.EncodeToString(blob), err
}

func (s *assistantService) open(ctx context.Context, sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	secret, err := s.app.shareSecret(ctx)
	if err != nil {
		return "", err
	}
	blob, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return "", err
	}
	value, err := backup.OpenSecret(blob, secret)
	if err != nil {
		return "", err
	}
	key, _ := value["key"].(string)
	return key, nil
}

// connect makes an engine ready to ask, without a model.
func (s *assistantService) connect(e assistantEngine, key string) (*llm.Engine, llm.Service) {
	service, ok := llm.Find(e.ID)
	if !ok {
		// Both ways servers know to have a model answer without thinking aloud.
		extra := map[string]any{"chat_template_kwargs": map[string]any{"enable_thinking": false}, "reasoning_effort": "none"}
		return &llm.Engine{Endpoint: e.URL, Key: key, Extra: extra, Slow: true, HTTP: s.client}, llm.Service{ID: llm.Custom, Name: assistantHost(e.URL), Room: 16000}
	}
	return &llm.Engine{Endpoint: strings.Replace(service.Endpoint, "ACCOUNT", e.Account, 1), Key: key, Extra: service.Extra, HTTP: s.client}, service
}

// renew asks a service again which models it has.
func (s *assistantService) renew(ctx context.Context, e *assistantEngine, engine *llm.Engine, service llm.Service) {
	if e.Model != "" || service.ID == llm.Custom || time.Since(time.Unix(e.At, 0)) < assistantFresh {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	list, _ := engine.Models(ctx)
	e.Models, e.At = service.Pick(list), time.Now().Unix()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.state.Engines {
		if s.state.Engines[i].ID == e.ID {
			s.state.Engines[i].Models, s.state.Engines[i].At = e.Models, e.At
			if err := s.saveLocked(ctx); err != nil {
				s.logf("%v", err)
			}
		}
	}
}

var (
	errNoAssistant   = errors.New("no language model is connected")
	errAssistantBusy = errors.New("every connected language model is out of its free allowance or does not answer")
	errDoesNotFit    = errors.New("the question is too long for the model whose turn it is")
)

const askLeast = 3000 // letters; a model that refuses this many is of no use

// ask puts a question to one model after the other. build makes the question
// for a model that takes that many letters; without messages it does not fit,
// and errDoesNotFit comes back. again is called when an answer
// broke off and the next model starts from the beginning.
func (s *assistantService) ask(ctx context.Context, build func(room int) llm.Ask, again func()) (text, by string, err error) {
	state := s.copyState()
	if !state.on() {
		return "", "", errNoAssistant
	}
	try := func(id, model, name string, room int, chat func(llm.Ask) (string, error)) (string, error) {
		for room = s.takesOf(id, model, room); ; room /= 2 {
			question := build(room)
			if len(question.Messages) == 0 {
				return "", errDoesNotFit
			}
			begun := false
			if heard := question.Heard; heard != nil {
				question.Heard = func(piece string) { begun = true; heard(piece) }
			}
			answer, err := chat(question)
			if err == nil || ctx.Err() != nil {
				return answer, err
			}
			s.logf("%s, %s: %v", name, model, err)
			if begun && again != nil {
				again()
			}
			var p *llm.Problem
			if errors.As(err, &p) && p.TooLong && room/2 >= askLeast {
				s.mu.Lock()
				s.takes[id+"|"+model] = room / 2
				s.mu.Unlock()
				continue
			}
			s.rest(id, model, err)
			return "", err
		}
	}
	if !state.Private {
		for _, e := range state.Engines {
			if s.copyState().Private {
				break // switched on while a service did not answer
			}
			key, err := s.open(ctx, e.Key)
			if err != nil {
				s.logf("%s: %v", e.ID, err)
				continue
			}
			engine, service := s.connect(e, key)
			s.renew(ctx, &e, engine, service)
			models := e.Models
			if e.Model != "" {
				models = []string{e.Model}
			}
			for _, model := range models {
				if s.rests(e.ID, model) {
					continue
				}
				one := *engine
				one.Model = model
				answer, err := try(e.ID, model, service.Name, service.Room, func(q llm.Ask) (string, error) { return one.Chat(ctx, q) })
				if err == nil {
					s.answered(e.ID)
					return answer, service.Name + " · " + model, nil
				}
				if err == errDoesNotFit {
					return "", "", err
				}
				if ctx.Err() != nil {
					return "", "", ctx.Err()
				}
				if s.copyState().Private {
					break
				}
			}
		}
	}
	if state.Local != "" && len(s.local.Missing(llm.Files(state.Local))) == 0 {
		threads := 0
		if s.app.speech.busy() {
			threads = 1
		}
		title, _, _ := llm.About(state.Local)
		answer, err := try(assistantLocal, title, title, 9000, func(q llm.Ask) (string, error) { return s.local.Chat(ctx, state.Local, threads, q) })
		if err == nil {
			s.answered(assistantLocal)
			return answer, title, nil
		}
		if err == errDoesNotFit {
			return "", "", err
		}
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
	}
	return "", "", errAssistantBusy
}

func (s *assistantService) answered(id string) {
	s.mu.Lock()
	delete(s.trouble, id)
	s.mu.Unlock()
}

// takesOf is how long a question to a model may be.
func (s *assistantService) takesOf(id, model string, room int) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if less, ok := s.takes[id+"|"+model]; ok {
		return min(room, less)
	}
	return room
}

func (s *assistantService) rests(id, model string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Now().Before(s.resting[id+"|"+model]) || time.Now().Before(s.resting[id])
}

// rest leaves a model alone for as long as its answer suggests.
func (s *assistantService) rest(id, model string, err error) {
	var p *llm.Problem
	if !errors.As(err, &p) {
		p = &llm.Problem{Message: err.Error()}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trouble[id] = truncateRunes(p.Error(), 300)
	if id == assistantLocal {
		return // nothing to go on to
	}
	if p.TooLong {
		return // the next question may be shorter
	}
	wait, whole := 2*time.Minute, false
	switch p.Status {
	case http.StatusTooManyRequests:
		if wait = time.Minute; p.Daily {
			wait = time.Hour
		}
		if p.After > 0 {
			wait = min(p.After, 24*time.Hour)
		}
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusPaymentRequired:
		wait, whole = time.Hour, true
	case http.StatusNotFound, http.StatusBadRequest, http.StatusUnprocessableEntity:
		if id == llm.Custom {
			break // a server of one's own is mended and tried again
		}
		wait = 6 * time.Hour
		for i := range s.state.Engines {
			if s.state.Engines[i].ID == id {
				s.state.Engines[i].At = 0 // perhaps the model is gone
			}
		}
	}
	if whole {
		s.resting[id] = time.Now().Add(wait)
	} else {
		s.resting[id+"|"+model] = time.Now().Add(wait)
	}
}
