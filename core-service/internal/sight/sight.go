// Package sight finds pictures by a description of them, without a graphics
// card or a program of its own. Pictures and sentences are turned into
// vectors that are close when they are about the same thing.
package sight

import (
	"context"
	"encoding/binary"
	"image"
	"io"
	"math"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/frames"
	"github.com/botnick/telegram-media-downloader/core-service/internal/neural"
)

// Engine keeps its networks in memory while there is work.
type Engine struct {
	dir     string
	threads int

	mu    sync.Mutex // guards what follows
	eye   *eye
	words *reader
	asked time.Time  // when words were last read
	one   sync.Mutex // picture at a time
}

func New(dir string) *Engine { return &Engine{dir: dir} }

// Use sets how many processor threads work at once; 0 leaves half free.
func (e *Engine) Use(threads int) {
	e.one.Lock()
	defer e.one.Unlock()
	e.threads = threads
}

// Someone who searches once often searches again.
const wordsStay = 10 * time.Minute

// Rest frees the memory of what is not in use.
func (e *Engine) Rest() {
	e.mu.Lock()
	defer e.mu.Unlock()
	old := e.words != nil && time.Since(e.asked) > wordsStay
	if e.eye == nil && !old {
		return
	}
	if e.eye = nil; old {
		e.words = nil
	}
	debug.FreeOSMemory()
}

func (e *Engine) loadEye() (*eye, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.eye != nil {
		return e.eye, nil
	}
	t, err := neural.ReadTensors(filepath.Join(e.dir, pictureFile.Name))
	if err != nil {
		return nil, err
	}
	eye, err := newEye(t)
	if err == nil {
		e.eye = eye
	}
	return eye, err
}

func (e *Engine) loadWords() (*reader, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.asked = time.Now()
	if e.words != nil {
		return e.words, nil
	}
	t, err := neural.ReadTensors(filepath.Join(e.dir, wordsFile.Name))
	if err != nil {
		return nil, err
	}
	words, err := newReader(t)
	if err == nil {
		e.words = words
	}
	return words, err
}

// Picture is what a picture shows.
func (e *Engine) Picture(img image.Image) ([]float32, error) {
	eye, err := e.loadEye()
	if err != nil {
		return nil, err
	}
	in := square(img)
	e.one.Lock()
	defer e.one.Unlock()
	return eye.see(neural.NewWorkers(e.threads), in), nil
}

// Words is what a sentence is about.
func (e *Engine) Words(text string) ([]float32, error) {
	words, err := e.loadWords()
	if err != nil {
		return nil, err
	}
	return words.read(neural.NewWorkers(0), text), nil
}

// Moment is something a video shows and when, in milliseconds.
type Moment struct {
	At     int64
	Vector []float32
}

const (
	mostMoments = 24  // kept of one video
	alike       = 0.9 // two frames of the same scene
)

var pick = frames.Pick{Side: 2 * side, Every: 4, Most: 100}

// Video returns the different scenes of a video. seconds is its length, 0 if
// unknown. progress hears the second it is at.
func (e *Engine) Video(ctx context.Context, ffmpeg, path string, seconds float64, progress func(second float64)) ([]Moment, error) {
	f, err := frames.Open(ctx, ffmpeg, path, seconds, pick)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var found []Moment
	var before []byte
	for {
		img, second, err := f.Next()
		if err == io.EOF {
			return fewer(found), nil
		}
		if err != nil {
			return nil, err
		}
		progress(second)
		small := frames.Thumb(img)
		if before != nil && frames.Same(before, small) {
			continue
		}
		before = small
		v, err := e.Picture(img)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(found, func(m Moment) bool { return dot(m.Vector, v) > alike }) {
			found = append(found, Moment{int64(second * 1000), v})
		}
	}
}

// fewer drops, one after the other, the scene that is most like another.
func fewer(all []Moment) []Moment {
	for len(all) > mostMoments {
		drop, most := 0, float32(-1)
		for i := range all {
			for k := range i {
				if d := dot(all[i].Vector, all[k].Vector); d > most {
					drop, most = i, d
				}
			}
		}
		all = slices.Delete(all, drop, drop+1)
	}
	return all
}

func dot(a, b []float32) (sum float32) {
	for i, v := range a {
		sum += v * b[i]
	}
	return sum
}

// A stored moment is its time and the scale of its values, 4 bytes each, and
// a byte for each value.
const stored = 8 + Size

// Pack is moments as they are stored.
func Pack(moments []Moment) []byte {
	out := make([]byte, 0, len(moments)*stored)
	for _, m := range moments {
		most := float32(1e-9)
		for _, v := range m.Vector {
			most = max(most, v, -v)
		}
		out = binary.LittleEndian.AppendUint32(out, uint32(min(max(m.At, 0), math.MaxUint32))) // #nosec G115 -- within bounds
		out = binary.LittleEndian.AppendUint32(out, math.Float32bits(most/127))
		for _, v := range m.Vector {
			out = append(out, byte(int8(math.Round(float64(v*127/most))))) // #nosec G115 -- -127 to 127
		}
	}
	return out
}

// Unpack reads stored moments back.
func Unpack(raw []byte) (moments []Moment) {
	for ; len(raw) >= stored; raw = raw[stored:] {
		m := Moment{At: int64(binary.LittleEndian.Uint32(raw)), Vector: make([]float32, Size)}
		by := math.Float32frombits(binary.LittleEndian.Uint32(raw[4:]))
		for i, v := range raw[8:stored] {
			m.Vector[i] = float32(int8(v)) * by // #nosec G115 -- the bits of an int8
		}
		moments = append(moments, m)
	}
	return moments
}

// Query is a vector ready to be compared with stored moments.
type Query [Size]int32

func NewQuery(v []float32) *Query {
	q := &Query{}
	for i := range q {
		q[i] = int32(math.Round(float64(v[i]) * (1 << 15)))
	}
	return q
}

// Best is how close the closest of the stored moments is, 1 at most, and when
// it is; -1 when there is none.
func (q *Query) Best(raw []byte) (score float32, at int64) {
	score = -1
	for ; len(raw) >= stored; raw = raw[stored:] {
		sum, values := int32(0), (*[Size]byte)(raw[8:])
		for i := 0; i < Size; i += 4 { // the sums of two unit vectors fit
			sum += q[i]*int32(int8(values[i])) + q[i+1]*int32(int8(values[i+1])) + q[i+2]*int32(int8(values[i+2])) + q[i+3]*int32(int8(values[i+3])) // #nosec G115 -- the bits of an int8
		}
		if s := float32(sum) / (1 << 15) * math.Float32frombits(binary.LittleEndian.Uint32(raw[4:])); s > score {
			score, at = s, int64(binary.LittleEndian.Uint32(raw))
		}
	}
	return score, at
}
