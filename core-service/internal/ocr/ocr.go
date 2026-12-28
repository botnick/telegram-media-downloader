// Package ocr is the built-in engine that reads the text in pictures: small
// models, computed on the processor in plain Go and a little assembly. Nothing
// has to be installed and no picture leaves the machine.
package ocr

import (
	"cmp"
	"context"
	"encoding/json"
	"image"
	"math"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/botnick/telegram-media-downloader/core-service/internal/graph"
	"github.com/botnick/telegram-media-downloader/core-service/internal/neural"
)

// The packs somebody can choose.
const (
	ThaiEnglish = "th-en"
	Every       = "all" // and every script below
)

// Line is one line of text and where it is, in places of the picture.
type Line struct {
	Text string
	Box  Box
	// What another reader made of the line: no text to show, but one of the
	// two is often right where the other is not, so a search looks here, too.
	Also string
	Sure float64
}

// Engine keeps the models in memory while there is work.
type Engine struct {
	dir     string
	threads int

	one    sync.Mutex // picture at a time
	mu     sync.Mutex
	finder *graph.Net
	photo  *reader // signs, memes, handwriting
	print  *reader // Thai print, also in letters without loops
	many   *reader // Chinese, Japanese and the languages in Latin letters

	scripts []*reader // the others, see findScripts
}

func New(dir string) *Engine { return &Engine{dir: dir} }

// Use sets how many processor threads work at once; 0 leaves half free. Not
// while a picture is read.
func (e *Engine) Use(threads int) { e.threads = threads }

// Rest frees the memory of the models until the next picture.
func (e *Engine) Rest() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.finder == nil {
		return
	}
	e.finder, e.photo, e.print, e.many, e.scripts = nil, nil, nil, nil, nil
	debug.FreeOSMemory()
}

func (e *Engine) load(pack string) (*graph.Net, []*reader, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.finder == nil {
		t, err := neural.ReadTensors(filepath.Join(e.dir, thaiFile.Name))
		if err != nil {
			return nil, nil, err
		}
		finder, err := graph.New(t, "find", 3)
		if err != nil {
			return nil, nil, err
		}
		if e.photo, err = newReader(t, "photo"); err != nil {
			return nil, nil, err
		}
		if e.print, err = newReader(t, "print"); err != nil {
			return nil, nil, err
		}
		finder.KeepRoom()
		e.finder = finder
	}
	if pack != Every {
		return e.finder, []*reader{e.photo, e.print}, nil
	}
	if e.many == nil {
		t, err := neural.ReadTensors(filepath.Join(e.dir, manyFile.Name))
		if err != nil {
			return nil, nil, err
		}
		many, err := newReader(t, "many")
		if err != nil {
			return nil, nil, err
		}
		if t, err = neural.ReadTensors(filepath.Join(e.dir, scriptsFile.Name)); err != nil {
			return nil, nil, err
		}
		var scripts []*reader
		for _, s := range otherScripts {
			r, err := newReader(t, s.name)
			if err != nil {
				return nil, nil, err
			}
			r.script = s.letters
			scripts = append(scripts, r)
		}
		e.many, e.scripts = many, scripts
	}
	return e.finder, []*reader{e.photo, e.print, e.many}, nil
}

// readable is how sure a reader is of the letters of a line worth keeping.
const readable = 0.5

// Read returns the lines of text in a picture, in the order one reads them,
// and the size of the picture their boxes are in.
func (e *Engine) Read(ctx context.Context, pack string, img image.Image) (lines []Line, w, h int, err error) {
	e.one.Lock()
	defer e.one.Unlock()
	finder, readers, err := e.load(pack)
	if err != nil {
		return nil, 0, 0, err
	}
	if b := img.Bounds(); b.Dx() < 8 || b.Dy() < 8 {
		return nil, b.Dx(), b.Dy(), nil
	}
	workers := neural.NewWorkers(e.threads)
	p := photo(img)
	boxes := findAll(finder, workers, p)
	lines = make([]Line, len(boxes))
	pieces := make([]*graph.Picture, len(boxes))
	workers.Each(len(boxes), func(i int) {
		if ctx.Err() != nil {
			return
		}
		piece := cut(p, boxes[i])
		if float64(piece.H) >= 1.5*float64(piece.W) {
			piece = turned(piece)
		}
		piece = resize(1, piece, lineHeight, min(widest, max(16, (lineHeight*piece.W+piece.H-1)/piece.H)))
		lines[i], pieces[i] = readLine(readers, piece), piece
	})
	if pack == Every && ctx.Err() == nil {
		if found := findScripts(workers, e.scripts, lines, pieces); len(found) > 0 {
			readers = append(slices.Clone(readers), found...)
			workers.Each(len(boxes), func(i int) {
				if ctx.Err() == nil {
					lines[i] = readLine(readers, pieces[i])
				}
			})
		}
	}
	for i := range lines {
		lines[i].Box = boxes[i]
	}
	if ctx.Err() != nil {
		return nil, 0, 0, ctx.Err()
	}
	return inOrder(slices.DeleteFunc(lines, func(l Line) bool { return l.Text == "" })), p.W, p.H, nil
}

// otherScripts have a reader each, which knows Latin letters as well.
var otherScripts = []struct {
	name    string
	letters *unicode.RangeTable
}{
	{"cyrillic", unicode.Cyrillic}, {"korean", unicode.Hangul}, {"arabic", unicode.Arabic}, {"devanagari", unicode.Devanagari},
	{"ta", unicode.Tamil}, {"te", unicode.Telugu}, {"el", unicode.Greek},
}

const (
	doubtful  = 0.95 // lines a reader is less sure of may be of another script
	doubtsMet = 6    // so many are shown to every reader
)

// findScripts are the readers of the scripts in a picture that the others do
// not know: those surer of a line than anybody, in letters of their own.
func findScripts(workers neural.Workers, scripts []*reader, lines []Line, pieces []*graph.Picture) []*reader {
	var ask []int
	for i, l := range lines {
		if l.Sure < doubtful && pieces[i].W > lineHeight {
			ask = append(ask, i)
		}
	}
	// The longest say the most.
	slices.SortStableFunc(ask, func(a, b int) int { return cmp.Compare(pieces[b].W, pieces[a].W) })
	ask = ask[:min(len(ask), doubtsMet)]
	sure := make([]float64, len(ask)*len(scripts))
	workers.Each(len(sure), func(i int) {
		r := scripts[i%len(scripts)]
		if text, s := r.read(pieces[ask[i/len(scripts)]]); own(text, r.script) {
			sure[i] = s
		}
	})
	found := map[int]bool{}
	for i, line := range ask {
		row := sure[i*len(scripts):][:len(scripts)]
		best := 0
		for j, s := range row {
			if s > row[best] {
				best = j
			}
		}
		if row[best] > max(lines[line].Sure, readable) {
			found[best] = true
		}
	}
	var out []*reader
	for i, r := range scripts {
		if found[i] {
			out = append(out, r)
		}
	}
	return out
}

// own tells whether at least half of the letters are of a script, and more
// than two.
func own(text string, script *unicode.RangeTable) bool {
	letters, theirs := 0, 0
	for _, c := range text {
		if unicode.IsLetter(c) {
			letters++
			if unicode.Is(script, c) {
				theirs++
			}
		}
	}
	return theirs > 2 && theirs*2 >= letters
}

const surelyThai = 0.9

// readLine takes the reading of the surest reader and keeps the next one.
func readLine(readers []*reader, piece *graph.Picture) (line Line) {
	second := readable
	line.Sure = readable
	for i, r := range readers {
		// Other letters look like Thai to the first two, but not surely so. The
		// others know no Thai and make something of it, too.
		thai := i >= 2 && own(line.Text, unicode.Thai)
		if thai && line.Sure > surelyThai {
			break
		}
		text, sure := r.read(piece)
		if thai && sure < line.Sure+0.1 {
			continue
		}
		// A script found in this picture goes before Latin letters that look like
		// it, however sure somebody is of those.
		if r.script != nil && sure > 0.8 && own(text, r.script) && !own(line.Text, r.script) {
			line.Also, second = line.Text, line.Sure
			line.Text, line.Sure = text, sure
			continue
		}
		switch {
		case text == "" || sure < readable:
		case sure > line.Sure:
			line.Also, second = line.Text, line.Sure
			line.Text, line.Sure = text, sure
		case sure > second:
			line.Also, second = text, sure
		}
	}
	if !worth(line) {
		return Line{}
	}
	if line.Also == line.Text {
		line.Also = ""
	}
	return line
}

// worth leaves out what a pattern or an edge was taken for: that is short,
// and no reader is sure of it.
func worth(line Line) bool {
	count := 0
	for _, c := range line.Text {
		if unicode.IsLetter(c) || unicode.IsDigit(c) {
			count++
		}
	}
	return count > 3 || count > 1 && line.Sure > 0.9
}

// inOrder sorts lines from top to bottom, and from left to right where they
// stand side by side.
func inOrder(lines []Line) []Line {
	middle := func(l Line) float64 { return (l.Box[0].Y + l.Box[1].Y + l.Box[2].Y + l.Box[3].Y) / 4 }
	high := func(l Line) float64 {
		return math.Hypot(l.Box[0].X-l.Box[3].X, l.Box[0].Y-l.Box[3].Y)
	}
	slices.SortStableFunc(lines, func(a, b Line) int { return cmp.Compare(middle(a), middle(b)) })
	for at := 0; at < len(lines); {
		end := at + 1
		for end < len(lines) && middle(lines[end])-middle(lines[at]) < min(high(lines[at]), high(lines[end]))/2 {
			end++
		}
		slices.SortStableFunc(lines[at:end], func(a, b Line) int { return cmp.Compare(a.Box[0].X, b.Box[0].X) })
		at = end
	}
	return lines
}

// reader turns the picture of one line into letters.
type reader struct {
	*graph.Net
	letters []string // 0 is none
	script  *unicode.RangeTable
}

func newReader(t *neural.Tensors, name string) (*reader, error) {
	n, err := graph.New(t, name, 3)
	if err != nil {
		return nil, err
	}
	r := &reader{Net: n}
	if json.Unmarshal([]byte(t.About[name+".characters"]), &r.letters) != nil {
		return nil, graph.ErrDamaged
	}
	r.letters = append(append([]string{""}, r.letters...), " ")
	if len(r.letters) != n.Channels() {
		return nil, graph.ErrDamaged
	}
	return r, nil
}

const (
	lineHeight = 48
	widest     = 3200
)

// read returns the text of a line of the right height and how sure its
// letters are on the average.
func (r *reader) read(p *graph.Picture) (string, float64) {
	in := &graph.Picture{H: p.H, W: p.W, C: p.C, V: slices.Clone(p.V)}
	for i, v := range in.V {
		in.V[i] = v/127.5 - 1
	}
	out := r.Run(1, in)
	var text strings.Builder
	sum, count, last := 0.0, 0, 0
	for row := out.V; len(row) > 0; row = row[out.C:] {
		best := 0
		for i, v := range row[:out.C] {
			if v > row[best] {
				best = i
			}
		}
		if best != 0 && best != last {
			neural.Softmax(row[:out.C])
			text.WriteString(r.letters[best])
			sum, count = sum+float64(row[best]), count+1
		}
		last = best
	}
	if count == 0 {
		return "", 0
	}
	line := text.String()
	if r.script == unicode.Arabic {
		line = fromTheRight(line)
	}
	return clean(line), sum / float64(count)
}

// fromTheRight puts a line of Arabic, which is read from left to right like any
// other, into the order one writes it. Numbers and Latin words in it have that
// already.
func fromTheRight(s string) string {
	if !strings.ContainsFunc(s, func(c rune) bool { return unicode.Is(unicode.Arabic, c) && unicode.IsLetter(c) }) {
		return s
	}
	runes := []rune(s)
	slices.Reverse(runes)
	left := func(c rune) bool { return unicode.IsDigit(c) || unicode.Is(unicode.Latin, c) }
	for at := 0; at < len(runes); at++ {
		if !left(runes[at]) {
			if other := strings.IndexRune("()[]{}<>«»", runes[at]); other >= 0 {
				runes[at] = []rune("()[]{}<>«»")[other^1]
			}
			continue
		}
		end := at + 1
		for i := at + 1; i < len(runes) && (left(runes[i]) || strings.ContainsRune(" .,:/-_@%'", runes[i])); i++ {
			if left(runes[i]) {
				end = i + 1
			}
		}
		slices.Reverse(runes[at:end])
		at = end - 1
	}
	return string(runes)
}

// spelling writes letters that look the same one way.
var spelling = strings.NewReplacer("เเ", "แ", "ํา", "ำ")

func clean(s string) string { return strings.Join(strings.Fields(spelling.Replace(s)), " ") }
