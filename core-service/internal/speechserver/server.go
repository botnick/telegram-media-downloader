// Package speechserver offers the built-in speech engine to other computers
// through the OpenAI transcription API, so that a small server can leave the
// work to a faster machine.
package speechserver

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/asr"
	"github.com/botnick/telegram-media-downloader/core-service/internal/speech"
	"github.com/botnick/telegram-media-downloader/core-service/internal/version"
)

const (
	maxUpload = 1 << 30
	inMemory  = 32 << 20 // sixteen minutes of plain sound
	maxLine   = 32       // recordings waiting or in work
	restAfter = 5 * time.Minute
)

// Config is how the server is set up.
type Config struct {
	Dir     string // for the models
	Key     string
	Pack    string
	Threads int
	FFmpeg  func() string
	Log     func(format string, args ...any)
}

type recording interface {
	TranscribeAll(ctx context.Context, samples []int16) (result asr.Result, windows bool, err error)
}

// Server is the engine behind HTTP. One recording is worked on at a time: it
// keeps every thread busy already.
type Server struct {
	config    Config
	key       [sha256.Size]byte
	engine    *speech.Engine
	files     []speech.File
	downloads *http.Client
	patience  time.Duration // before a failed download is tried again
	begin     func(language string) recording

	turn chan struct{}
	line atomic.Int64

	mu      sync.Mutex
	ready   bool
	percent int
	problem string
	idle    *time.Timer
}

// New does not start the download of the models; see Prepare.
func New(config Config) *Server {
	engine := speech.New(config.Dir)
	engine.Threads = config.Threads
	s := &Server{
		config: config, key: sha256.Sum256([]byte(config.Key)), engine: engine, files: speech.Files(config.Pack),
		downloads: &http.Client{}, patience: 10 * time.Second, turn: make(chan struct{}, 1),
	}
	s.begin = func(language string) recording { return engine.Recording(config.Pack, language) }
	s.ready = len(engine.Missing(s.files)) == 0
	return s
}

// Prepare downloads the models that are missing and tries until it has them.
func (s *Server) Prepare(ctx context.Context) {
	total := int64(0)
	for _, f := range s.files {
		total += f.Size
	}
	for wait := s.patience; ; wait = min(2*wait, 10*time.Minute) {
		missing := s.engine.Missing(s.files)
		if len(missing) == 0 {
			break
		}
		before := total
		for _, f := range missing {
			before -= f.Size
		}
		s.config.Log("downloading the engine (%d MB)", (total-before)/1e6)
		var err error
		for _, f := range missing {
			if err = s.engine.Fetch(ctx, s.downloads, f, func(done int64) { s.progress(int((before + done) * 100 / total)) }); err != nil {
				break
			}
			before += f.Size
		}
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			continue
		}
		s.config.Log("%v; trying again in %s", err, wait)
		s.mu.Lock()
		s.problem = err.Error()
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
	s.mu.Lock()
	s.ready, s.problem = true, ""
	s.mu.Unlock()
	s.config.Log("ready")
}

func (s *Server) progress(percent int) {
	s.mu.Lock()
	step := percent/10 > s.percent/10
	s.percent, s.problem = percent, ""
	s.mu.Unlock()
	if step {
		s.config.Log("downloaded %d%%", percent)
	}
}

// Handler answers with and without /v1 in front.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.health)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "This is a speech server of Telegram Media Downloader. Enter this address in the dashboard under Settings, Speech to text.\n")
	})
	for _, base := range []string{"", "/v1"} {
		mux.HandleFunc("GET "+base+"/models", s.guard(s.models))
		mux.HandleFunc("GET "+base+"/models/{id...}", s.guard(s.model))
		mux.HandleFunc("POST "+base+"/audio/transcriptions", s.guard(s.transcribe))
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		refuse(w, http.StatusNotFound, "not_found", "there is nothing at this address; sound goes to POST /v1/audio/transcriptions")
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		kind, key, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		got := sha256.Sum256([]byte(strings.TrimSpace(key)))
		if !strings.EqualFold(kind, "Bearer") || subtle.ConstantTimeCompare(got[:], s.key[:]) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			refuse(w, http.StatusUnauthorized, "invalid_api_key", "the key is missing or wrong; it is shown where the speech server was started")
			return
		}
		next(w, r)
	}
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	ready := s.ready
	s.mu.Unlock()
	answer(w, http.StatusOK, map[string]any{"ok": true, "ready": ready, "version": version.AppVersion})
}

func info(id string) map[string]any {
	return map[string]any{"id": id, "object": "model", "created": 0, "owned_by": "tgdl"}
}

// anyModel is a name programs expect to find. The engine is the same whatever
// name they send.
const anyModel = "whisper-1"

func (s *Server) models(w http.ResponseWriter, _ *http.Request) {
	answer(w, http.StatusOK, map[string]any{"object": "list", "data": []any{info(speech.ModelPrefix + s.config.Pack), info(anyModel)}})
}

func (s *Server) model(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id != speech.ModelPrefix+s.config.Pack && id != anyModel {
		refuse(w, http.StatusNotFound, "model_not_found", "there is no such model")
		return
	}
	answer(w, http.StatusOK, info(id))
}

func (s *Server) transcribe(w http.ResponseWriter, r *http.Request) {
	defer s.line.Add(-1)
	if s.line.Add(1) > maxLine {
		w.Header().Set("Retry-After", "60")
		refuse(w, http.StatusTooManyRequests, "rate_limit_exceeded", "too many recordings are waiting")
		return
	}
	s.mu.Lock()
	ready, percent, problem := s.ready, s.percent, s.problem
	s.mu.Unlock()
	if !ready {
		text := fmt.Sprintf("the engine is still being downloaded (%d%%)", percent)
		if problem != "" {
			text = "the engine could not be downloaded yet: " + problem
		}
		w.Header().Set("Retry-After", "30")
		refuse(w, http.StatusServiceUnavailable, "not_ready", text)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		if tooBig := new(http.MaxBytesError); errors.As(err, &tooBig) {
			refuse(w, http.StatusRequestEntityTooLarge, "file_too_large", "the file is larger than 1 GB")
			return
		}
		refuse(w, http.StatusBadRequest, "invalid_request", "the request is not a form with a file in it")
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	language, format := languageCode(r.FormValue("language")), r.FormValue("response_format")
	if format == "" {
		format = "json"
	}
	if !slices.Contains([]string{"json", "text", "srt", "verbose_json", "vtt"}, format) {
		refuse(w, http.StatusBadRequest, "invalid_response_format", "response_format must be json, text, srt, verbose_json or vtt")
		return
	}
	if language != "" && !slices.Contains(speech.Languages(s.config.Pack), language) {
		refuse(w, http.StatusBadRequest, "invalid_language", "the engine does not know the language "+strconv.Quote(language)+"; leave it out to have it detected")
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		refuse(w, http.StatusBadRequest, "missing_file", "the field file is missing")
		return
	}
	defer file.Close()
	result, duration, err := s.work(r.Context(), file, language)
	switch {
	case r.Context().Err() != nil: // nobody listens any more
	case errors.As(err, new(*soundError)):
		refuse(w, http.StatusBadRequest, "invalid_file", err.Error())
	case err != nil:
		s.config.Log("%v", err)
		refuse(w, http.StatusInternalServerError, "server_error", err.Error())
	default:
		if stream, _ := strconv.ParseBool(r.FormValue("stream")); stream && format == "json" {
			writeStream(w, result)
			return
		}
		s.write(w, format, result, duration)
	}
}

// languageCode takes what programs send: th, th-TH or Thai.
func languageCode(raw string) string {
	code := strings.ToLower(strings.TrimSpace(raw))
	if name, ok := names[code]; ok {
		return name
	}
	code, _, _ = strings.Cut(strings.ReplaceAll(code, "_", "-"), "-")
	return code
}

var names = map[string]string{
	"arabic": "ar", "chinese": "zh", "dutch": "nl", "english": "en", "french": "fr", "german": "de", "hindi": "hi", "indonesian": "id", "italian": "it",
	"japanese": "ja", "korean": "ko", "malay": "ms", "polish": "pl", "portuguese": "pt", "russian": "ru", "spanish": "es", "thai": "th", "turkish": "tr",
	"ukrainian": "uk", "vietnamese": "vi",
}

// soundError is about what was sent.
type soundError struct{ error }

// work waits for its turn and writes the recording down. duration is in
// milliseconds.
func (s *Server) work(ctx context.Context, file multipart.File, language string) (result asr.Result, duration int64, err error) {
	select {
	case s.turn <- struct{}{}:
	case <-ctx.Done():
		return result, 0, ctx.Err()
	}
	defer s.leave()
	next, done, err := s.open(ctx, file)
	unreadable := func(err error) error {
		if errors.Is(err, asr.ErrNoAudio) {
			return &soundError{err}
		}
		s.config.Log("%v", err) // with paths that are nobody else's business
		return &soundError{errors.New("the file could not be read as sound")}
	}
	if err != nil {
		return result, 0, err
	}
	defer done()
	recording := s.begin(language)
	result = asr.Result{Language: language, Segments: []asr.Segment{}}
	for {
		samples, start, err := next()
		if err == io.EOF {
			return result, duration, nil
		}
		if err != nil {
			return result, 0, unreadable(err)
		}
		duration = start + int64(len(samples))*1000/asr.SampleRate
		if asr.Silent(samples) {
			continue
		}
		part, _, err := recording.TranscribeAll(ctx, samples)
		if err != nil {
			return result, 0, err
		}
		for _, segment := range part.Segments {
			segment.Start, segment.End = segment.Start+start, segment.End+start
			result.Segments = append(result.Segments, segment)
		}
		if result.Language == "" {
			result.Language = part.Language
		}
	}
}

// leave lets the next one work, and frees the memory when nobody comes.
func (s *Server) leave() {
	s.mu.Lock()
	if s.idle != nil {
		s.idle.Stop()
	}
	s.idle = time.AfterFunc(restAfter, func() {
		select {
		case s.turn <- struct{}{}:
			s.engine.Rest()
			<-s.turn
		default:
		}
	})
	s.mu.Unlock()
	<-s.turn
}

type nextPart func() (samples []int16, start int64, err error)

// open reads what the dashboard sends directly and everything else through
// ffmpeg.
func (s *Server) open(ctx context.Context, file multipart.File) (next nextPart, done func(), err error) {
	if samples, ok := asr.ReadWAV(file, inMemory); ok {
		parts := asr.Parts(samples)
		return func() ([]int16, int64, error) {
			if len(parts) == 0 {
				return nil, 0, io.EOF
			}
			p := parts[0]
			parts = parts[1:]
			return samples[p[0]:p[1]], int64(p[0]) * 1000 / asr.SampleRate, nil
		}, func() {}, nil
	}
	ffmpeg := s.config.FFmpeg()
	if ffmpeg == "" {
		return nil, nil, &soundError{errors.New("without ffmpeg only WAV files with 16 kHz, one channel and 16 bit can be read; install ffmpeg where the speech server runs")}
	}
	dir, err := os.MkdirTemp("", "tgdl-speech-")
	if err != nil {
		return nil, nil, err
	}
	remove := func() { _ = os.RemoveAll(dir) }
	path := filepath.Join(dir, "sound")
	if _, err = file.Seek(0, io.SeekStart); err == nil {
		err = save(path, file)
	}
	var reader *asr.Reader
	if err == nil {
		reader, err = asr.Open(ctx, ffmpeg, path)
	}
	if err != nil {
		remove()
		return nil, nil, err
	}
	return reader.Next, func() { reader.Close(); remove() }, nil
}

func save(path string, from io.Reader) error {
	to, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600) // #nosec G304 -- in a folder just made
	if err != nil {
		return err
	}
	_, err = io.Copy(to, from)
	return errors.Join(err, to.Close())
}

type segment struct {
	ID          int     `json:"id"`
	Seek        int     `json:"seek"`
	Start       float64 `json:"start"`
	End         float64 `json:"end"`
	Text        string  `json:"text"`
	Tokens      []int   `json:"tokens"`
	Temperature float64 `json:"temperature"`
	LogProb     float64 `json:"avg_logprob"`
	Compression float64 `json:"compression_ratio"`
	NoSpeech    float64 `json:"no_speech_prob"`
}

// writeStream answers clients that asked for a stream: the text at once, in
// the events they wait for.
func writeStream(w http.ResponseWriter, result asr.Result) {
	w.Header().Set("Content-Type", "text/event-stream")
	text := textOf(result)
	for _, event := range []map[string]any{{"type": "transcript.text.delta", "delta": text}, {"type": "transcript.text.done", "text": text}} {
		raw, _ := json.Marshal(event)
		_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], raw)
	}
}

func textOf(result asr.Result) string {
	lines := make([]string, len(result.Segments))
	for i, segment := range result.Segments {
		lines[i] = segment.Text
	}
	return strings.Join(lines, " ")
}

func (s *Server) write(w http.ResponseWriter, format string, result asr.Result, duration int64) {
	text := textOf(result)
	plain := func(kind, body string) {
		w.Header().Set("Content-Type", kind+"; charset=utf-8")
		_, _ = io.WriteString(w, body)
	}
	switch format {
	case "text":
		plain("text/plain", text+"\n")
	case "srt":
		plain("text/plain", subtitles(result.Segments, "", ","))
	case "vtt":
		plain("text/vtt", subtitles(result.Segments, "WEBVTT\n\n", "."))
	case "json":
		answer(w, http.StatusOK, map[string]any{"text": text})
	default:
		segments := make([]segment, len(result.Segments))
		for i, s := range result.Segments {
			segments[i] = segment{ID: i, Start: float64(s.Start) / 1000, End: float64(s.End) / 1000, Text: s.Text, Tokens: []int{}, Compression: 1}
		}
		answer(w, http.StatusOK, map[string]any{
			"task": "transcribe", "language": result.Language, "duration": float64(duration) / 1000, "text": text, "segments": segments,
			// Tells a dashboard that this is the engine it knows.
			"tgdl": map[string]any{"model": speech.ModelPrefix + s.config.Pack, "version": version.AppVersion},
		})
	}
}

// subtitles numbers the lines for srt; vtt needs no numbers.
func subtitles(segments []asr.Segment, head, point string) string {
	var out strings.Builder
	out.WriteString(head)
	for i, s := range segments {
		if head == "" {
			fmt.Fprintf(&out, "%d\n", i+1)
		}
		text := s.Text
		if head != "" {
			text = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(text)
		}
		fmt.Fprintf(&out, "%s --> %s\n%s\n\n", clock(s.Start, point), clock(s.End, point), text)
	}
	return out.String()
}

func clock(ms int64, point string) string {
	return fmt.Sprintf("%02d:%02d:%02d%s%03d", ms/3600000, ms/60000%60, ms/1000%60, point, ms%1000)
}

func answer(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	out := json.NewEncoder(w)
	out.SetEscapeHTML(false)
	_ = out.Encode(body)
}

func refuse(w http.ResponseWriter, status int, code, message string) {
	kind := "invalid_request_error"
	if status >= 500 {
		kind = "server_error"
	}
	answer(w, status, map[string]any{"error": map[string]any{"message": message, "type": kind, "param": nil, "code": code}})
}
