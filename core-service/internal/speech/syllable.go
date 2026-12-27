package speech

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/botnick/telegram-media-downloader/core-service/internal/neural"
)

// The model for Thai and English: PoopeyASR by Paxa Labs (CC BY-SA 4.0,
// https://github.com/paxalabs/paxa-poopeyasr, arXiv 2612.05198). A small
// network reads 50 frames a second and marks where each syllable ends; a
// larger one reads one vector for each syllable and writes its letters. This
// file follows infer.py of that project (Apache 2.0).

type block struct {
	before, after        neural.Norm
	qkv, out, wide, back neural.Linear
	heads                int
}

func (b *block) apply(n neural.Workers, x []float32) []float32 {
	d := len(b.before.Weight)
	rows := len(x) / d
	qkv := b.qkv.Apply(n, b.before.Apply(x), rows)
	memory, queries := neural.NewMemory(d, b.heads, rows), make([]float32, rows*d)
	for r := range rows {
		row := qkv[r*3*d:]
		copy(queries[r*d:][:d], row)
		memory.Add(row[d:2*d], row[2*d:3*d])
	}
	y := b.out.Apply(n, memory.Attend(n, queries, rows), rows)
	neural.Add(y, x)
	wide := b.wide.Apply(n, b.after.Apply(y), rows)
	neural.Gelu(n, wide)
	neural.Add(y, b.back.Apply(n, wide, rows))
	return y
}

// overTime is a convolution over rows in 16 groups of channels.
type overTime struct {
	groups      []neural.Linear
	size, ahead int // rows it reads, of them after the current one
}

// addTo is x + GELU(conv(x)).
func (c *overTime) addTo(n neural.Workers, x []float32) {
	width := c.groups[0].Out
	d := width * len(c.groups)
	rows := len(x) / d
	parts := make([][]float32, len(c.groups))
	n.Each(len(c.groups), func(g int) {
		in := make([]float32, rows*c.size*width)
		for r := range rows {
			for i := range c.size {
				if t := r + i - (c.size - 1 - c.ahead); t >= 0 && t < rows {
					copy(in[(r*c.size+i)*width:][:width], x[t*d+g*width:])
				}
			}
		}
		parts[g] = c.groups[g].Apply(1, in, rows)
		neural.Gelu(1, parts[g])
	})
	for g, part := range parts {
		for r := range rows {
			neural.Add(x[r*d+g*width:][:width], part[r*width:][:width])
		}
	}
}

type syllables struct {
	workers                      neural.Workers
	bands                        []band
	letters                      []string
	conv1, conv2                 neural.Linear
	front                        neural.Linear
	place, order                 overTime
	frames, words, chars         []block
	framesEnd, wordsEnd, charEnd neural.Norm
	cuts                         []neural.Linear
	pick, toWord, toChar, write  neural.Linear
	lengths, repeat              []float32
}

const (
	frameSeconds = 0.02
	melBands     = 128
	convChannels = 32
	mostFrames   = 63
	letterPlaces = 12
)

func blocksOf(t *neural.Tensors, name string, count, d, heads int) []block {
	out := make([]block, count)
	for i := range out {
		at := fmt.Sprintf("%s.%d.", name, i)
		out[i] = block{t.Norm(at+"n1", d), t.Norm(at+"n2", d), t.Linear(at+"qkv", d, 3*d), t.Linear(at+"o", d, d), t.Linear(at+"f1", d, 4*d), t.Linear(at+"f2", 4*d, d), heads}
	}
	return out
}

// overTime reads [channels][width of a group][size] weights.
func overTimeOf(t *neural.Tensors, name string, d, size, ahead int) overTime {
	const groups = 16
	width := d / groups
	weights, bias := t.Floats(name+".weight", d, width, size), t.Floats(name+".bias", d)
	c := overTime{size: size, ahead: ahead}
	for g := range groups {
		rows := make([]float32, width*width*size)
		for o := range width {
			for w := range width {
				for i := range size {
					rows[(o*size+i)*width+w] = weights[((g*width+o)*width+w)*size+i]
				}
			}
		}
		c.groups = append(c.groups, neural.Linear{Matrix: neural.NewMatrix(rows, width*size, width), Bias: bias[g*width : (g+1)*width]})
	}
	return c
}

func loadSyllables(path string, n neural.Workers) (*syllables, error) {
	t, err := neural.ReadTensors(path)
	if err != nil {
		return nil, err
	}
	m := &syllables{workers: n, bands: slaneyBands(melBands)}
	if json.Unmarshal([]byte(t.About["chars"]), &m.letters) != nil || len(m.letters) == 0 {
		return nil, errors.New("the model file is damaged: letters")
	}
	const frame, word, char = 384, 512, 256
	m.conv1 = neural.Linear{Matrix: neural.NewMatrix(t.Floats("c1.weight", convChannels, 9), 9, convChannels), Bias: t.Floats("c1.bias", convChannels)}
	m.conv2 = neural.Linear{Matrix: neural.NewMatrix(t.Floats("c2.weight", convChannels, convChannels*9), convChannels*9, convChannels), Bias: t.Floats("c2.bias", convChannels)}
	m.front = t.Linear("proj", convChannels*melBands/4, frame)
	m.place, m.order = overTimeOf(t, "pos", frame, 31, 0), overTimeOf(t, "bpos", word, 15, 7)
	m.frames, m.words, m.chars = blocksOf(t, "fblocks", 8, frame, 4), blocksOf(t, "bblocks", 10, word, 8), blocksOf(t, "cblocks", 2, char, 4)
	m.framesEnd, m.wordsEnd, m.charEnd = t.Norm("fnorm", frame), t.Norm("bnorm", word), t.Norm("cnorm", char)
	m.cuts = []neural.Linear{t.Linear("cut.l1", 2*frame, 1024), t.Linear("cut.l2", 1024, 512), t.Linear("cut.l3", 512, 2)}
	m.pick, m.toWord, m.toChar = t.Linear("q", frame, 4), t.Linear("to_b", 4*frame, word), t.Linear("cproj", word, char)
	m.write = t.Linear("ch", char, len(m.letters))
	m.lengths, m.repeat = t.Floats("dur.weight", mostFrames+1, word), t.Floats("rep", letterPlaces, char)
	return m, t.Err
}

func relu(x []float32) {
	for i, v := range x {
		x[i] = max(v, 0)
	}
}

// hear is the convolutions before the frame network, for count frames.
func (m *syllables) hear(mel []float32, count int) []float32 {
	const high, half = melBands / 2, melBands / 4
	rows := len(mel) / melBands
	// Halves time and pitch. One frame more, for the second convolution.
	one := make([]float32, (count+1)*high*convChannels)
	m.workers.Each(count, func(t int) { // the last stays zero: past the sound
		in := make([]float32, high*9)
		for b := range high {
			for i := range 3 {
				for j := range 3 {
					if y, x := 2*t+i-1, 2*b+j-1; y >= 0 && y < rows && x >= 0 && x < melBands {
						in[b*9+i*3+j] = mel[y*melBands+x]
					}
				}
			}
		}
		out := m.conv1.Apply(1, in, high)
		relu(out)
		copy(one[t*high*convChannels:], out)
	})
	flat := make([]float32, count*convChannels*half)
	m.workers.Each(count, func(t int) {
		in := make([]float32, half*convChannels*9)
		for b := range half {
			for i := range 3 {
				for j := range 3 {
					y, x := t+i-1, 2*b+j-1
					if y < 0 || x < 0 || x >= high {
						continue
					}
					for c, v := range one[(y*high+x)*convChannels:][:convChannels] {
						in[(b*convChannels+c)*9+i*3+j] = v
					}
				}
			}
		}
		out := m.conv2.Apply(1, in, half)
		relu(out)
		for b := range half {
			for c := range convChannels {
				flat[(t*convChannels+c)*half+b] = out[b*convChannels+c]
			}
		}
	})
	return m.front.Apply(m.workers, flat, count)
}

type syllable struct {
	start, end float64 // seconds
	text       string
	dip        float64 // how loud the quietest moment before it is, 0 to 1
	word       bool    // a word starts here
}

// read turns up to 30 seconds into syllables.
func (m *syllables) read(samples []float32) []syllable {
	n := len(samples) / hop
	if n < 2 {
		return nil
	}
	rows := max(100, (n+99)/100*100)
	sound := samples
	if len(sound) < rows*hop {
		sound = make([]float32, rows*hop)
		copy(sound, samples)
	}
	mel := logMel(m.workers, sound, n, m.bands)
	level(mel)
	count := (n-1)/2 + 1
	x := m.hear(mel, count)
	m.place.addTo(m.workers, x)
	for i := range m.frames {
		x = m.frames[i].apply(m.workers, x)
	}
	x = m.framesEnd.Apply(x)
	spans := m.cut(x, count)
	letters, slots := m.spell(x, spans)

	texts := make([]strings.Builder, len(spans))
	before := 0
	for i, letter := range letters {
		if letter != before && letter > 1 {
			texts[slots[i]].WriteString(m.letters[letter])
		}
		before = letter
	}
	var out []syllable
	for i, span := range spans {
		if texts[i].Len() > 0 {
			out = append(out, syllable{start: float64(span[0]) * frameSeconds, end: float64(span[1]) * frameSeconds, text: texts[i].String()})
		}
	}
	return out
}

// cut finds the frames of each syllable.
func (m *syllables) cut(x []float32, count int) [][2]int {
	d := len(x) / count
	pairs := make([]float32, count*2*d)
	for t := range count {
		copy(pairs[t*2*d:(t+1)*2*d], x[t*d:])
	}
	for i, layer := range m.cuts {
		if i > 0 {
			neural.Gelu(m.workers, pairs)
		}
		pairs = layer.Apply(m.workers, pairs, count)
	}
	var spans [][2]int
	from := 0
	for t := range count {
		if pairs[2*t] > 0 {
			spans = append(spans, [2]int{from, t + 1})
			from = t + 1
		}
	}
	if len(spans) == 0 {
		return [][2]int{{0, count}}
	}
	spans[len(spans)-1][1] = count // what follows the last end belongs to it
	return spans
}

// spell writes the letters: the likeliest one for each place, and the
// syllable the place is in.
func (m *syllables) spell(x []float32, spans [][2]int) (letters, slots []int) {
	const picks = 4
	d := len(m.framesEnd.Weight)
	weights := m.pick.Apply(m.workers, x, len(x)/d)
	pooled := make([]float32, len(spans)*picks*d)
	for s, span := range spans {
		share := make([]float32, span[1]-span[0])
		for q := range picks {
			for i := range share {
				share[i] = weights[(span[0]+i)*picks+q]
			}
			neural.Softmax(share)
			to := pooled[(s*picks+q)*d:][:d]
			for i, w := range share {
				for c, v := range x[(span[0]+i)*d:][:d] {
					to[c] += w * v
				}
			}
		}
	}
	z := m.toWord.Apply(m.workers, pooled, len(spans))
	wide := len(z) / len(spans)
	for s, span := range spans {
		neural.Add(z[s*wide:][:wide], m.lengths[min(span[1]-span[0], mostFrames)*wide:][:wide])
	}
	m.order.addTo(m.workers, z)
	for i := range m.words {
		z = m.words[i].apply(m.workers, z)
	}
	base := m.toChar.Apply(m.workers, m.wordsEnd.Apply(z), len(spans))
	narrow := len(base) / len(spans)
	var p []float32
	for s, span := range spans {
		for place := range min(6+2*((span[1]-span[0])/12), letterPlaces) {
			p = append(p, base[s*narrow:][:narrow]...)
			neural.Add(p[len(p)-narrow:], m.repeat[place*narrow:][:narrow])
			slots = append(slots, s)
		}
	}
	for i := range m.chars {
		p = m.chars[i].apply(m.workers, p)
	}
	logits := m.write.Apply(m.workers, m.charEnd.Apply(p), len(slots))
	for i := range slots {
		row, best := logits[i*len(m.letters):][:len(m.letters)], 0
		for c, v := range row {
			if v > row[best] {
				best = c
			}
		}
		letters = append(letters, best)
	}
	return letters, slots
}

const (
	pauseSeconds = 0.6
	longestLine  = 7.0
)

// trim takes the silence out of the syllables, which the model lets follow
// each other without a gap, and notes the dips between them.
func trim(samples []float32, all []syllable) {
	const step = sampleRate / 50
	levels := make([]float64, len(samples)/step)
	if len(levels) == 0 {
		return
	}
	for i := range levels {
		for _, v := range samples[i*step : (i+1)*step] {
			levels[i] += float64(v) * float64(v)
		}
		levels[i] = math.Sqrt(levels[i] / step)
	}
	sorted := slices.Sorted(slices.Values(levels))
	quiet, loud := sorted[len(sorted)/10], sorted[len(sorted)*9/10]
	if loud == 0 {
		return
	}
	// Between the two, nearer to the quiet.
	bar := max(loud*0.03, min(2*quiet, loud*0.3))
	at := func(seconds float64) int { return min(max(int(math.Round(seconds*50)), 0), len(levels)) }
	for i := range all {
		s := &all[i]
		from, to := at(s.start), at(s.end)
		s.dip = 1
		for _, v := range levels[max(from-3, 0):min(from+3, len(levels))] {
			s.dip = min(s.dip, v/loud)
		}
		first, last := from, to
		for first < to && levels[first] < bar {
			first++
		}
		if first == to {
			continue // all of it is quiet: leave it alone
		}
		for levels[last-1] < bar {
			last--
		}
		s.start = max(s.start, float64(first)/50-0.04)
		s.end = min(s.end, float64(last)/50+0.06)
	}
}

// markWords finds the syllables a word starts with.
func markWords(all []syllable) {
	var text []rune
	for _, s := range all {
		text = append(text, []rune(s.text)...)
	}
	starts, at := betweenWords(text), 0
	for i := range all {
		all[i].word = starts[at] || strings.HasPrefix(all[i].text, " ") || i > 0 && strings.HasSuffix(all[i-1].text, " ")
		at += utf8.RuneCountInString(all[i].text)
	}
}

// lines joins syllables to lines the length of a subtitle, ended at pauses.
func lines(all []syllable) [][]syllable {
	if len(all) == 0 {
		return nil
	}
	length := all[len(all)-1].end - all[0].start
	best, where := math.Inf(-1), 0
	for i := 1; i < len(all); i++ {
		gap := all[i].start - all[i-1].end
		middle := (all[i].start - all[0].start) / length
		score := gap - all[i].dip
		switch {
		case gap >= pauseSeconds:
			score += 100
		case length <= longestLine || middle < 0.2 || middle > 0.8:
			continue
		case all[i].word:
			score += 2
		}
		if score > best {
			best, where = score, i
		}
	}
	if where == 0 {
		return [][]syllable{all}
	}
	return append(lines(all[:where:where]), lines(all[where:])...)
}
