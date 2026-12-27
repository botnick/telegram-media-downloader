package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Service is a service with a known address. What is free there changes every
// few months, so the models are picked from the list the service itself gives;
// what is written here only says which of them to like.
type Service struct {
	ID       string
	Name     string
	Endpoint string // ACCOUNT stands for the number of an account
	Room     int    // letters of a question it takes for free
	Extra    map[string]any
	like     []string // regular expressions, the best first
	known    []string // when the service gives no list
	free     bool     // its list says what costs nothing
}

const Custom = "custom"

// Services were looked up on 28 December 2026. The order of the models is by
// their scores in several languages, then by what the free allowance is worth.
var Services = []Service{
	{
		ID: "google", Name: "Google Gemini", Endpoint: "https://generativelanguage.googleapis.com/v1beta/openai", Room: 60000,
		Extra: map[string]any{"reasoning_effort": "low"},
		like:  []string{`^gemini-4-hydrogen$`, `^gemini-3\.8-flash$`, `^gemini-3\.6-flash$`, `^gemma-4-31b-it$`, `^gemini-3\.5-flash-lite$`, `^gemini-[0-9.]+-flash$`, `^gemini-[0-9.]+-flash-lite$`, `^gemma-`},
		known: []string{"gemini-3.8-flash", "gemini-3.6-flash", "gemma-4-31b-it"},
	},
	{
		ID: "openrouter", Name: "OpenRouter", Endpoint: "https://openrouter.ai/api/v1", Room: 40000, free: true,
		Extra: map[string]any{"reasoning": map[string]any{"effort": "low", "exclude": true}},
		like:  []string{`^google/gemma-4-31b`, `^z-ai/glm-5`, `^deepseek/`, `^qwen/`, `^google/gemma`, `^nvidia/nemotron-3-ultra`, `^nvidia/nemotron-3\.5-super`, `^particle-ai/`, `^openrouter/free$`},
		known: []string{"google/gemma-4-31b-it:free", "openrouter/free"},
	},
	{
		ID: "groq", Name: "Groq", Endpoint: "https://api.groq.com/openai/v1", Room: 12000,
		Extra: map[string]any{"reasoning_effort": "low"},
		like:  []string{`^qwen/qwen3\.[5-9]`, `^openai/gpt-oss-120b$`, `^openai/gpt-oss-20b$`, `^qwen/`},
		known: []string{"qwen/qwen3.8-27b", "openai/gpt-oss-120b"},
	},
	{
		ID: "zai", Name: "Z.ai", Endpoint: "https://api.z.ai/api/paas/v4", Room: 40000,
		Extra: map[string]any{"thinking": map[string]any{"type": "disabled"}},
		known: []string{"glm-4.7-flash", "glm-4.5-flash"},
	},
	{
		ID: "cloudflare", Name: "Cloudflare Workers AI", Endpoint: "https://api.cloudflare.com/client/v4/accounts/ACCOUNT/ai/v1", Room: 20000,
		known: []string{"@cf/google/gemma-4-26b-a4b-it", "@cf/openai/gpt-oss-120b"},
	},
}

// Find is a service by its ID.
func Find(id string) (Service, bool) {
	for _, s := range Services {
		if s.ID == id {
			return s, true
		}
	}
	return Service{}, false
}

// Model is a model a service lists.
type Model struct {
	ID      string `json:"id"`
	Context int    `json:"context,omitempty"`
	Free    bool   `json:"free,omitempty"`
	Sees    bool   `json:"sees,omitempty"` // takes pictures
}

// Models reads the list of a service. It also tells whether a key is good,
// except at OpenRouter, whose list is open to all.
func (e *Engine) Models(ctx context.Context) ([]Model, error) {
	res, err := e.send(ctx, http.MethodGet, "/models", nil)
	if err != nil {
		return nil, because(ctx, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, refusal(res)
	}
	var body struct {
		Data []struct {
			ID           string `json:"id"`
			Context      int    `json:"context_length"`
			Architecture struct {
				Input  []string `json:"input_modalities"`
				Output []string `json:"output_modalities"`
			} `json:"architecture"`
			Pricing *struct{ Prompt, Completion string } `json:"pricing"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(&body); err != nil || body.Data == nil {
		return nil, &Problem{Message: "the address answers, but not like a service for language models"}
	}
	var out []Model
	for _, m := range body.Data {
		if o := m.Architecture.Output; len(o) > 0 && !slices.Equal(o, []string{"text"}) {
			continue
		}
		out = append(out, Model{
			ID: strings.TrimPrefix(m.ID, "models/"), Context: m.Context, Sees: slices.Contains(m.Architecture.Input, "image"),
			Free: m.Pricing != nil && m.Pricing.Prompt == "0" && m.Pricing.Completion == "0",
		})
	}
	return out, nil
}

// most is how many models of one service are tried after each other. Services
// count what is free per model, so this also makes the allowance larger.
const most = 4

// Pick chooses models of a service from its list, the best first.
func (s Service) Pick(list []Model) []string {
	var out []string
	for _, like := range s.like {
		fits := regexp.MustCompile(like)
		for _, m := range list {
			if fits.MatchString(m.ID) && (!s.free || m.Free) && !slices.Contains(out, m.ID) {
				out = append(out, m.ID)
			}
		}
	}
	if len(out) == 0 {
		return s.known
	}
	if last := len(out) - 1; len(out) > most {
		out = append(out[:most-1:most-1], out[last]) // the last is the one that is always there
	}
	return out
}

// Address checks an address typed by a person and brings it into the form the
// engine needs: a server's plain address gets its /v1.
func Address(typed string) (string, error) {
	typed = strings.TrimSpace(typed)
	if typed != "" && !strings.Contains(typed, "://") {
		typed = "http://" + typed
	}
	u, err := url.Parse(typed)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", errors.New("this is not a web address")
	}
	path := strings.TrimSuffix(strings.TrimRight(u.Path, "/"), "/chat/completions")
	if path == "" {
		path = "/v1"
	}
	return u.Scheme + "://" + u.Host + path, nil
}
