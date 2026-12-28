// Package speech is the built-in engine that turns speech into text: two small
// models, computed on the processor in plain Go and a little assembly. Nothing
// has to be installed and no sound leaves the machine.
package speech

import (
	"context"
	"math"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"

	"github.com/botnick/telegram-media-downloader/core-service/internal/asr"
	"github.com/botnick/telegram-media-downloader/core-service/internal/neural"
)

// The packs somebody can choose.
const (
	ThaiEnglish = "th-en" // PoopeyASR
	Every       = "all"   // and Whisper for the other languages
)

// ModelPrefix and the pack is what a text made by this engine is filed under.
const ModelPrefix = "built-in/"

// Languages can be fixed; everything else is found out.
func Languages(pack string) []string {
	if pack == ThaiEnglish {
		return []string{"th", "en"}
	}
	return slices.DeleteFunc(slices.Clone(whisperLanguages), func(code string) bool { return hopeless[code] })
}

// hopeless are languages Whisper small finds but writes nothing readable in.
var hopeless = map[string]bool{"my": true, "lo": true}

// Engine keeps the models in memory while there is work.
type Engine struct {
	// Threads is how many processor threads work at once; 0 leaves half free.
	Threads int

	dir string

	mu        sync.Mutex
	syllables *syllables
	whisper   *whisper
}

func New(dir string) *Engine { return &Engine{dir: dir} }

// Rest frees the memory of the models until the next recording.
func (e *Engine) Rest() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.syllables == nil && e.whisper == nil {
		return
	}
	e.syllables, e.whisper = nil, nil
	debug.FreeOSMemory()
}

func (e *Engine) load(file File) (*syllables, *whisper, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var err error
	path := filepath.Join(e.dir, file.Name)
	if file.Name == syllableFile.Name && e.syllables == nil {
		e.syllables, err = loadSyllables(path, neural.NewWorkers(e.Threads))
	} else if file.Name == whisperFile.Name && e.whisper == nil {
		e.whisper, err = loadWhisper(path, neural.NewWorkers(e.Threads))
	}
	return e.syllables, e.whisper, err
}

// Recording is one file on its way through the engine.
type Recording struct {
	engine   *Engine
	pack     string
	language string // empty: find out
	found    string // the language of the parts so far
	agreed   int    // parts in a row that had it
	trusted  int    // parts it is believed without listening for it
}

func (e *Engine) Recording(pack, language string) *Recording {
	return &Recording{engine: e, pack: pack, language: language}
}

const (
	agreeAfter = 3 // parts, then only every
	askEvery   = 5 // parts the language is asked for again
	// Whisper takes much Thai for something else, often for English.
	thaiFrom = 0.1

	// Whisper writes "Thank you." under music, wind and an empty room. It does
	// not know their language well either: of 55 clips from public chats, those
	// with speech had 0.63 and more, those without mostly less.
	speechFrom    = 0.6
	speechClearly = 0.9
	// How sure a text has to be of itself, as in attempt.
	leastSure        = -1.5
	leastSureInDoubt = -1
)

// TranscribeAll writes down one part of the recording. It has the shape of
// asr.Engine's method.
func (r *Recording) TranscribeAll(ctx context.Context, samples []int16) (asr.Result, bool, error) {
	language := r.language
	if r.pack == ThaiEnglish {
		result, err := r.thaiEnglish(ctx, samples)
		if language != "" {
			result.Language = language
		}
		return result, false, err
	}
	if language == "th" {
		result, err := r.thaiEnglish(ctx, samples)
		return result, false, err
	}
	_, whisper, err := r.engine.load(whisperFile)
	if err != nil {
		return asr.Result{}, false, err
	}
	var first heard
	sound, least := floats(samples), leastSure
	if language == "" {
		var known float32
		if language, known, first, err = r.listen(ctx, whisper, sound); err != nil {
			return asr.Result{}, false, err
		}
		if language == "" {
			return asr.Result{Timed: true}, false, nil
		}
		if known < speechClearly {
			least = leastSureInDoubt
		}
		if language == "th" {
			result, err := r.thaiEnglish(ctx, samples)
			return result, false, err
		}
	}
	if hopeless[language] {
		return asr.Result{Language: language, Timed: true}, false, nil
	}
	phrases, err := whisper.read(ctx, sound, first, language, least)
	if err != nil {
		return asr.Result{}, false, err
	}
	result := asr.Result{Language: language, Timed: true}
	for _, p := range phrases {
		result.Segments = append(result.Segments, segment(p.start, p.end, p.text))
	}
	return result, false, nil
}

// listen finds the language by the first half minute of a part, and how likely
// it is. It is empty when nobody seems to speak.
func (r *Recording) listen(ctx context.Context, m *whisper, sound []float32) (string, float32, heard, error) {
	if r.trusted > 0 {
		r.trusted--
		return r.found, 1, nil, nil
	}
	h, err := m.listen(ctx, sound[:min(len(sound), whisperWindow)])
	if err != nil {
		return "", 0, nil, err
	}
	likely, language := m.language(h), "en"
	for code, p := range likely {
		if p > likely[language] {
			language = code
		}
	}
	known := likely[language]
	if likely["th"] >= thaiFrom {
		language, known = "th", 1
	}
	if known < speechFrom {
		return r.found, known, h, nil // what was spoken before, if anything
	}
	if language != r.found {
		r.found, r.agreed = language, 0
	}
	if r.agreed++; r.agreed >= agreeAfter {
		r.trusted = askEvery - 1
	}
	return language, known, h, nil
}

func (r *Recording) thaiEnglish(ctx context.Context, samples []int16) (asr.Result, error) {
	m, _, err := r.engine.load(syllableFile)
	if err != nil {
		return asr.Result{}, err
	}
	result, latin, letters := asr.Result{Timed: true}, 0, 0
	for _, piece := range asr.Pieces(samples, 30*sampleRate, 15*sampleRate) {
		if ctx.Err() != nil {
			return asr.Result{}, ctx.Err()
		}
		if asr.Silent(samples[piece[0]:piece[1]]) {
			continue
		}
		sound := floats(samples[piece[0]:piece[1]])
		all := m.read(sound)
		if len(all) == 0 {
			continue
		}
		trim(sound, all)
		markWords(all)
		offset := float64(piece[0]) / sampleRate
		for _, line := range lines(all) {
			var text strings.Builder
			for _, s := range line {
				text.WriteString(s.text)
			}
			if s := segment(line[0].start+offset, line[len(line)-1].end+offset, spaced(text.String())); s.Text != "" {
				result.Segments = append(result.Segments, s)
				for _, c := range s.Text {
					if letters++; c < 0x80 {
						latin++
					}
				}
			}
		}
	}
	if letters > 0 {
		if result.Language = "th"; latin > letters*3/4 {
			result.Language = "en"
		}
	}
	return result, nil
}

func segment(start, end float64, text string) asr.Segment {
	return asr.Segment{Start: int64(math.Round(start * 1000)), End: int64(math.Round(end * 1000)), Text: strings.Join(strings.Fields(text), " ")}
}

func floats(samples []int16) []float32 {
	out := make([]float32, len(samples))
	for i, s := range samples {
		out[i] = float32(s) / 32768
	}
	return out
}
