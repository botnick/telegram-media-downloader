package llm

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/modelfile"
)

// Local runs a model on this machine: it downloads the program and the model,
// starts the program when there is a question and ends it when there has been
// none for a while.
type Local struct {
	dir  string
	http *http.Client

	one sync.Mutex // question at a time

	mu      sync.Mutex // guards what follows
	running *running
	idle    *time.Timer
}

type running struct {
	pack   string
	engine *Engine
	stop   context.CancelFunc
	ended  chan struct{} // closed when the program is gone
	said   *tail
}

// Two models by Google (Apache-2.0). Of four small ones that did this app's work
// in seven languages on a processor, they made the fewest mistakes and were
// the fastest for their size.
const (
	Small  = "small"
	Better = "better"
)

type pack struct {
	Name   string
	Memory int64 // bytes in use while it answers
	file   modelfile.File
}

var packs = map[string]pack{
	Small: {"Gemma 4 E2B", 4_200_000_000, modelfile.File{
		Name: "gemma-4-E2B-it-Q4_0.gguf", Size: 2841481184, SHA256: "8e30dff3ac4c8434c49a7036fa15564bdbb6044e42bf04550bf1a096ad7e6a52",
		URL: "https://huggingface.co/ggml-org/gemma-4-E2B-it-GGUF/resolve/2a8538c2e2d4687953a86c422c7c623cfd022880/gemma-4-E2B-it-Q4_0.gguf",
	}},
	Better: {"Gemma 4 E4B", 6_500_000_000, modelfile.File{
		Name: "gemma-4-E4B_q4_0-it.gguf", Size: 5154941280, SHA256: "676c35070db6dbe52f93e9c864ee0fba4eddea94b9c875d9cb10daff453fbaee",
		URL: "https://huggingface.co/google/gemma-4-E4B-it-qat-q4_0-gguf/resolve/4b4a2c1d584be7264f87aac328a1bc739ce81b6c/gemma-4-E4B_q4_0-it.gguf",
	}},
}

// Packs are the names of the models, the smaller first.
func Packs() []string { return []string{Small, Better} }

const (
	idleFor  = 10 * time.Minute
	startFor = 5 * time.Minute
	// Tokens of a question and its answer together.
	room = 16384
)

func NewLocal(dir string) *Local { return &Local{dir: dir, http: &http.Client{}} }

// Runs says whether there is a program for this kind of machine.
func Runs() bool { _, ok := here(); return ok }

// Files are what a pack downloads; nil for a pack that does not exist.
func Files(name string) []modelfile.File {
	p, ok := packs[name]
	exe, runs := here()
	if !ok || !runs {
		return nil
	}
	return []modelfile.File{exe, p.file}
}

// About is the name of a model, its download and the memory it needs, in bytes.
func About(name string) (title string, download, memory int64) {
	for _, f := range Files(name) {
		download += f.Size
	}
	return packs[name].Name, download, packs[name].Memory
}

// Missing are the files that are not on disk yet.
func (l *Local) Missing(files []modelfile.File) []modelfile.File {
	return modelfile.Missing(l.dir, files)
}

// Fetch downloads a file. What an earlier try left is continued.
func (l *Local) Fetch(ctx context.Context, client *http.Client, f modelfile.File, progress func(done int64)) error {
	return modelfile.Fetch(ctx, client, l.dir, f, progress)
}

// Keep deletes everything but what a pack needs; "" deletes all.
func (l *Local) Keep(name string) error {
	l.Stop()
	if name == "" {
		return os.RemoveAll(l.dir)
	}
	entries, err := os.ReadDir(l.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		needed := entry.Name() == build || slices.ContainsFunc(Files(name), func(f modelfile.File) bool { return strings.TrimSuffix(entry.Name(), ".part") == f.Name })
		if !needed {
			if err := os.RemoveAll(filepath.Join(l.dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// Chat asks the model of a pack. Questions wait for each other.
func (l *Local) Chat(ctx context.Context, name string, threads int, ask Ask) (string, error) {
	l.one.Lock()
	defer l.one.Unlock()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	r, err := l.start(ctx, name, threads)
	if err != nil {
		return "", err
	}
	defer l.rest()
	text, err := r.engine.Chat(ctx, ask)
	select {
	case <-r.ended:
		if err != nil && ctx.Err() == nil {
			return "", &Problem{Message: "the model stopped: " + r.said.last()}
		}
	default:
	}
	return text, err
}

func (l *Local) start(ctx context.Context, name string, threads int) (*running, error) {
	l.mu.Lock()
	if l.idle != nil {
		l.idle.Stop()
	}
	r := l.running
	l.mu.Unlock()
	if r != nil {
		select {
		case <-r.ended:
		default:
			if r.pack == name {
				return r, nil
			}
		}
		l.Stop()
	}
	files := Files(name)
	if files == nil {
		return nil, &Problem{Message: "there is no built-in model for this kind of computer"}
	}
	if len(l.Missing(files)) > 0 {
		return nil, &Problem{Message: "the model is not downloaded yet"}
	}
	folder := filepath.Join(l.dir, build)
	exe := filepath.Join(folder, "llama-server")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if _, err := os.Stat(exe); err != nil {
		if err := unpack(filepath.Join(l.dir, files[0].Name), folder); err != nil {
			return nil, fmt.Errorf("unpack the program: %w", err)
		}
	}
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	if threads <= 0 {
		threads = min(8, max(1, (runtime.GOMAXPROCS(0)+1)/2))
	}
	key := rand.Text() // for others on this machine the port is closed
	life, stop := context.WithCancel(context.Background())
	cmd := exec.CommandContext(life, exe, // #nosec G204 -- the program above, unpacked from a checked archive
		"--model", filepath.Join(l.dir, files[1].Name), "--host", "127.0.0.1", "--port", strconv.Itoa(port),
		"--ctx-size", strconv.Itoa(room), "--parallel", "1", "--threads", strconv.Itoa(threads), "--cache-ram", "0",
		"--jinja", "--reasoning-budget", "0", "--no-webui", "--offline")
	cmd.Dir = folder
	cmd.Env = append(os.Environ(), "LLAMA_API_KEY="+key)
	r = &running{pack: name, stop: stop, ended: make(chan struct{}), said: &tail{}, engine: &Engine{
		Endpoint: "http://127.0.0.1:" + strconv.Itoa(port) + "/v1", Key: key, Model: name, Slow: true, HTTP: l.http,
		Extra: map[string]any{"chat_template_kwargs": map[string]any{"enable_thinking": false}},
	}}
	cmd.Stdout, cmd.Stderr = r.said, r.said
	cmd.WaitDelay = 5 * time.Second
	started := make(chan error, 1)
	go func() {
		defer close(r.ended)
		over, err := run(cmd)
		started <- err
		if err == nil {
			_ = cmd.Wait()
			over()
		}
	}()
	if err := <-started; err != nil {
		stop()
		return nil, &Problem{Message: "the model could not be started: " + err.Error()}
	}
	l.mu.Lock()
	l.running = r
	l.mu.Unlock()
	if err := l.ready(ctx, r); err != nil {
		l.Stop()
		return nil, err
	}
	return r, nil
}

// ready waits until the model is read into memory.
func (l *Local) ready(ctx context.Context, r *running) error {
	ctx, cancel := context.WithTimeoutCause(ctx, startFor, &Problem{Message: "the model did not start in time"})
	defer cancel()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(r.engine.Endpoint, "/v1")+"/health", nil)
		if err != nil {
			return err
		}
		if res, err := l.http.Do(req); err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return because(ctx, ctx.Err())
		case <-r.ended:
			return &Problem{Message: "the model could not be started: " + r.said.last()}
		case <-ticker.C:
		}
	}
}

func (l *Local) rest() {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := l.running
	if l.idle != nil {
		l.idle.Stop()
	}
	l.idle = time.AfterFunc(idleFor, func() {
		if l.one.TryLock() { // nobody is asking
			defer l.one.Unlock()
			l.mu.Lock()
			same := l.running == r
			l.mu.Unlock()
			if same {
				l.Stop()
			}
		}
	})
}

// Stop ends the program and with it a question it is working on.
func (l *Local) Stop() {
	l.mu.Lock()
	r := l.running
	l.running = nil
	l.mu.Unlock()
	if r != nil {
		r.stop()
		<-r.ended
	}
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// tail keeps the end of what a program says.
type tail struct {
	mu  sync.Mutex
	end []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.end = append(t.end, p...); len(t.end) > 8192 {
		t.end = bytes.Clone(t.end[len(t.end)-4096:])
	}
	return len(p), nil
}

// last is the last line that says something, or that names an error.
func (t *tail) last() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines := strings.Split(strings.TrimSpace(string(t.end)), "\n")
	for _, line := range slices.Backward(lines) {
		if low := strings.ToLower(line); strings.Contains(low, "error") || strings.Contains(low, "fail") {
			return line
		}
	}
	return lines[len(lines)-1]
}
