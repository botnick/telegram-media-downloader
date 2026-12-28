package sight

import (
	"errors"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/botnick/telegram-media-downloader/core-service/internal/neural"
)

const (
	sentenceStart = 0
	sentenceEnd   = 2
	unknown       = 3
	firstPiece    = 4  // before it are signs that are no text
	firstPlace    = 2  // rows of places before it are not used
	most          = 77 // pieces of a sentence, as when it learned
	middleWidth   = 640
)

// reader turns a sentence into a vector.
type reader struct {
	pieces  map[string]int32
	scores  []float32
	longest int     // letters of a piece
	least   float32 // the score of what is in no piece

	words      []byte // 4 bits for each value, a row for each piece
	wordsScale []float32
	places     []float32
	first      neural.Norm
	layers     []neural.Layer
	end        [2]neural.Linear
}

func newReader(t *neural.Tensors) (*reader, error) {
	shape := t.Shape("pieces")
	if len(shape) != 1 {
		return nil, errors.New("the model file is damaged")
	}
	all := strings.Split(string(t.Raw("pieces", shape[0])), "\n")
	r := &reader{
		pieces: make(map[string]int32, len(all)), scores: t.Floats("pieces_score", len(all)),
		words: t.Raw("words", len(all), width/2), wordsScale: t.Floats("words_scale", len(all)),
		places: t.Floats("places", 514, width), first: t.Norm("first", width), layers: neural.Layers(t, width, heads, least),
		end: [2]neural.Linear{t.Turn("end.0", width, middleWidth), t.Turn("end.1", middleWidth, Size)},
	}
	if t.Err != nil {
		return nil, t.Err
	}
	if len(r.layers) == 0 || len(all) <= firstPiece {
		return nil, errors.New("the model file is damaged")
	}
	for i, piece := range all[:len(all)-1] { // the last one is a sign, too
		if i < firstPiece {
			continue
		}
		r.pieces[piece] = int32(i) // #nosec G115 -- a quarter of a million
		r.longest = max(r.longest, utf8.RuneCountInString(piece))
	}
	r.least = slices.Min(r.scores) - 10
	return r, nil
}

// cut splits a text into the pieces that are together the likeliest.
func (r *reader) cut(text string) []int32 {
	text = strings.Map(func(c rune) rune {
		switch {
		case c == 0x200b || c == 0xfeff || c == 0x200e || c == 0x200f || c == 0x2581:
			return ' '
		case unicode.IsControl(c) && !unicode.IsSpace(c):
			return -1
		}
		return c
	}, norm.NFKC.String(text))
	out := []int32{sentenceStart}
	for _, word := range strings.Fields(text) {
		letters := []rune("\u2581" + word)
		type step struct {
			score float64
			piece int32
			from  int
		}
		best := make([]step, len(letters)+1)
		for i := range best[1:] {
			best[i+1].score = math.Inf(-1)
		}
		for from := range letters {
			known := false
			for to := from + 1; to <= min(len(letters), from+r.longest); to++ {
				piece, ok := r.pieces[string(letters[from:to])]
				if !ok {
					continue
				}
				known = known || to == from+1
				if score := best[from].score + float64(r.scores[piece]); score > best[to].score {
					best[to] = step{score, piece, from}
				}
			}
			if score := best[from].score + float64(r.least); !known && score > best[from+1].score {
				best[from+1] = step{score, unknown, from}
			}
		}
		var pieces []int32
		for at := len(letters); at > 0; at = best[at].from {
			if n := len(pieces); best[at].piece != unknown || n == 0 || pieces[n-1] != unknown {
				pieces = append(pieces, best[at].piece)
			}
		}
		slices.Reverse(pieces)
		out = append(out, pieces...)
	}
	if len(out) >= most {
		out = out[:most-1]
	}
	return append(out, sentenceEnd)
}

func (r *reader) read(n neural.Workers, text string) []float32 {
	pieces := r.cut(text)
	x := make([]float32, len(pieces)*width)
	for i, piece := range pieces {
		row, by := x[i*width:][:width], r.wordsScale[piece]
		for k, two := range r.words[int(piece)*width/2:][:width/2] {
			row[2*k] = float32(int8(two<<4)>>4) * by // #nosec G115 -- 4 bits with a sign
			row[2*k+1] = float32(int8(two)>>4) * by  // #nosec G115 -- 4 bits with a sign
		}
		neural.Add(row, r.places[(firstPlace+i)*width:][:width])
	}
	x = r.first.Apply(x)
	for i := range r.layers {
		x = r.layers[i].After(n, x)
	}
	mean := make([]float32, width)
	for i := range pieces {
		neural.Add(mean, x[i*width:][:width])
	}
	for i := range mean {
		mean[i] /= float32(len(pieces))
	}
	between := r.end[0].Apply(n, mean, 1)
	neural.Gelu(n, between)
	return unit(r.end[1].Apply(n, between, 1))
}
