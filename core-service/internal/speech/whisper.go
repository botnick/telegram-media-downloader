package speech

import (
	"bufio"
	"bytes"
	"compress/flate"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/botnick/telegram-media-downloader/core-service/internal/neural"
)

// The model for every other language: OpenAI's Whisper (MIT), read from the
// files of the whisper.cpp project. It hears 30 seconds at a time and writes
// text with times between its lines.

// whisperLanguages in the order of their tokens.
var whisperLanguages = strings.Fields(`en zh de es ru ko fr ja pt tr pl ca nl ar sv it id hi fi vi he uk el ms cs ro da hu ta no th ur hr bg lt la mi ml cy sk te fa lv bn sr az sl kn et mk br eu is hy ne mn bs kk sq sw gl mr pa si km sn yo so af oc ka be tg sd gu am yi lo uz fo ht ps tk nn mt sa lb my bo tl mg as tt haw ln ha ba jw su yue`)

type whisper struct {
	workers                                                     neural.Workers
	audioRows, width, heads, textRows, textHeads, vocabulary    int
	bands                                                       []band
	words                                                       [][]byte
	conv1, conv2                                                neural.Linear
	audioPlaces, textPlaces                                     []float32
	encoder                                                     []whisperLayer
	decoder                                                     []whisperLayer
	audioEnd, textEnd                                           neural.Norm
	letters                                                     *neural.Matrix // token to vector and back
	start, languages, transcribe, silent, untimed, times, ended int
	never                                                       []bool // tokens for sounds and signs, not speech
}

type whisperLayer struct {
	before, cross, after         neural.Norm
	query, key, value, out       neural.Linear
	query2, key2, value2, merged neural.Linear // to what was heard
	wide, back                   neural.Linear
}

const (
	whisperWindow = 30 * sampleRate
	timeStep      = 0.02 // seconds between two time tokens
)

type ggml struct {
	r   *bufio.Reader
	err error
}

func (g *ggml) read(to any) {
	if g.err == nil {
		g.err = binary.Read(g.r, binary.LittleEndian, to)
	}
}

func (g *ggml) int() int {
	var n int32
	g.read(&n)
	return int(n)
}

// count is a number from the file that sizes something.
func (g *ggml) count(most int) int {
	n := g.int()
	if n < 0 || n > most {
		if g.err == nil {
			g.err = errors.New("a size is out of range")
		}
		return 0
	}
	return n
}

func half(h uint16) float32 {
	sign, power, rest := uint32(h>>15)<<31, uint32(h>>10&31), uint32(h&1023)
	switch power {
	case 0:
		return math.Float32frombits(sign|0x3f800000) * float32(rest) / (1 << 24)
	case 31:
		return math.Float32frombits(sign | 0x7f800000 | rest<<13)
	}
	return math.Float32frombits(sign | (power+112)<<23 | rest<<13)
}

const (
	typeF32  = 0
	typeF16  = 1
	typeQ50  = 6
	typeQ51  = 7
	typeQ80  = 8
	perBlock = 32
)

// blockBytes is the size of 32 numbers.
var blockBytes = map[int]int{typeF32: 128, typeF16: 64, typeQ50: 22, typeQ51: 24, typeQ80: 34}

// unpackBlock reads 32 numbers.
func unpackBlock(kind int, raw []byte, to *[perBlock]float32) {
	switch kind {
	case typeF32:
		for i := range to {
			to[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
		}
	case typeF16:
		for i := range to {
			to[i] = half(binary.LittleEndian.Uint16(raw[2*i:]))
		}
	case typeQ80:
		by := half(binary.LittleEndian.Uint16(raw))
		for i := range to {
			to[i] = by * float32(int8(raw[2+i])) // #nosec G115 -- the bits of an int8
		}
	case typeQ50, typeQ51:
		by, base := half(binary.LittleEndian.Uint16(raw)), float32(0)
		raw = raw[2:]
		if kind == typeQ51 {
			base = half(binary.LittleEndian.Uint16(raw))
			raw = raw[2:]
		} else {
			base = -16 * by
		}
		high := binary.LittleEndian.Uint32(raw)
		for i := range perBlock / 2 {
			low := raw[4+i]
			to[i] = base + by*float32(uint32(low&15)|high>>i&1<<4)
			to[16+i] = base + by*float32(uint32(low>>4)|high>>(16+i)&1<<4)
		}
	}
}

type ggmlTensor struct {
	kind  int
	shape []int // the length of a row first
	raw   []byte
}

func (t *ggmlTensor) floats() []float32 {
	n := 1
	for _, d := range t.shape {
		n *= d
	}
	out := make([]float32, 0, n+perBlock)
	var part [perBlock]float32
	size := blockBytes[t.kind]
	raw := append(slices.Clone(t.raw), make([]byte, size)...) // whole blocks
	for at := 0; len(out) < n; at += size {
		unpackBlock(t.kind, raw[at:], &part)
		out = append(out, part[:]...)
	}
	return out[:n]
}

// matrix keeps packed weights at one byte each.
func (t *ggmlTensor) matrix() *neural.Matrix {
	in, out := t.shape[0], t.shape[1]
	if t.kind == typeF32 || t.kind == typeF16 || in%perBlock != 0 {
		return neural.NewMatrix(t.floats(), in, out)
	}
	m := neural.NewByteMatrix(in, out, perBlock)
	size, groups := blockBytes[t.kind], in/perBlock
	var part [perBlock]float32
	for o := range out {
		at, scale := o/neural.Lanes*in*neural.Lanes+o%neural.Lanes, o/neural.Lanes*groups*neural.Lanes+o%neural.Lanes
		for g := range groups {
			unpackBlock(t.kind, t.raw[(o*groups+g)*size:], &part)
			top := float32(0)
			for _, v := range part {
				top = max(top, v, -v)
			}
			if top == 0 {
				continue
			}
			m.Scales[scale+g*neural.Lanes] = top / 127
			for i, v := range part {
				m.Bytes[at+(g*perBlock+i)*neural.Lanes] = int8(math.RoundToEven(float64(v / top * 127)))
			}
		}
	}
	return m
}

func loadWhisper(path string, n neural.Workers) (*whisper, error) {
	file, err := os.Open(path) // #nosec G304 -- a file of the app's own model directory
	if err != nil {
		return nil, err
	}
	defer file.Close()
	m, err := parseWhisper(&ggml{r: bufio.NewReaderSize(file, 1<<20)})
	if err != nil {
		return nil, fmt.Errorf("the model file is damaged: %w", err)
	}
	m.workers = n
	return m, nil
}

func parseWhisper(g *ggml) (*whisper, error) {
	if g.int() != 0x67676d6c {
		return nil, errors.New("not a model")
	}
	m := &whisper{}
	m.vocabulary = g.count(100000)
	m.audioRows, m.width, m.heads = g.count(1500), g.count(4096), g.count(64)
	audioLayers := g.count(64)
	m.textRows = g.count(4096)
	textWidth := g.count(4096)
	m.textHeads = g.count(64)
	textLayers := g.count(64)
	mels := g.count(128)
	_ = g.int() // the packing, said again for each tensor
	if rows := g.count(128); rows != mels {
		return nil, errors.New("sound filters do not fit")
	}
	if columns := g.count(bins); columns != bins {
		return nil, errors.New("sound filters do not fit")
	}
	filters := make([]float32, mels*bins)
	g.read(filters)
	m.bands = newBands(filters)
	m.words = make([][]byte, g.count(m.vocabulary))
	for i := range m.words {
		m.words[i] = make([]byte, g.count(1024))
		if g.err == nil {
			_, g.err = io.ReadFull(g.r, m.words[i])
		}
	}
	if g.err != nil {
		return nil, g.err
	}
	if m.width == 0 || m.width != textWidth || m.heads == 0 || m.width/m.heads%neural.Lanes != 0 || m.textHeads != m.heads || m.vocabulary < 51865 {
		return nil, errors.New("not a model for many languages")
	}
	tensors := map[string]*ggmlTensor{}
	for g.err == nil {
		if _, err := g.r.Peek(1); err == io.EOF {
			break
		}
		dims, length, kind := g.count(4), g.count(256), g.int()
		if blockBytes[kind] == 0 {
			return nil, errors.New("an unknown packing")
		}
		t := &ggmlTensor{kind: kind}
		size := 1
		for range dims {
			t.shape = append(t.shape, g.count(1<<20))
			size *= t.shape[len(t.shape)-1]
		}
		name := make([]byte, length)
		g.read(name)
		if size > 1<<30 {
			return nil, errors.New("a size is out of range")
		}
		t.raw = make([]byte, size*blockBytes[kind]/perBlock)
		if g.err == nil {
			_, g.err = io.ReadFull(g.r, t.raw)
		}
		tensors[string(name)] = t
	}
	if g.err != nil {
		return nil, g.err
	}
	return m, m.fill(tensors, mels, audioLayers, textLayers)
}

func (m *whisper) fill(tensors map[string]*ggmlTensor, mels, audioLayers, textLayers int) (err error) {
	get := func(name string, shape ...int) *ggmlTensor {
		t := tensors[name]
		if t == nil || !slices.Equal(t.shape, shape) {
			if err == nil {
				err = fmt.Errorf("%s", name)
			}
			size := 1
			for _, n := range shape {
				size *= n
			}
			return &ggmlTensor{kind: typeF32, shape: shape, raw: make([]byte, size*4)}
		}
		delete(tensors, name) // the packed form is not needed any more
		return t
	}
	d := m.width
	normed := func(name string) neural.Norm {
		return neural.Norm{Weight: get(name+".weight", d).floats(), Bias: get(name+".bias", d).floats()}
	}
	full := func(name string, in, out int) neural.Linear {
		return neural.Linear{Matrix: get(name+".weight", in, out).matrix(), Bias: get(name+".bias", out).floats()}
	}
	plain := func(name string) neural.Linear { return neural.Linear{Matrix: get(name+".weight", d, d).matrix()} }
	conv := func(name string, in int) neural.Linear {
		weights, rows := get(name+".weight", 3, in, d).floats(), make([]float32, d*3*in)
		for o := range d {
			for c := range in {
				for i := range 3 {
					rows[(o*3+i)*in+c] = weights[(o*in+c)*3+i]
				}
			}
		}
		return neural.Linear{Matrix: neural.NewMatrix(rows, 3*in, d), Bias: get(name+".bias", 1, d).floats()}
	}
	m.conv1, m.conv2 = conv("encoder.conv1", mels), conv("encoder.conv2", d)
	m.audioPlaces = get("encoder.positional_embedding", d, m.audioRows).floats()
	m.textPlaces = get("decoder.positional_embedding", d, m.textRows).floats()
	m.letters = get("decoder.token_embedding.weight", d, m.vocabulary).matrix()
	m.audioEnd, m.textEnd = normed("encoder.ln_post"), normed("decoder.ln")
	layer := func(at string) whisperLayer {
		return whisperLayer{
			before: normed(at + "attn_ln"), after: normed(at + "mlp_ln"),
			query: full(at+"attn.query", d, d), key: plain(at + "attn.key"), value: full(at+"attn.value", d, d), out: full(at+"attn.out", d, d),
			wide: full(at+"mlp.0", d, 4*d), back: full(at+"mlp.2", 4*d, d),
		}
	}
	for i := range audioLayers {
		m.encoder = append(m.encoder, layer(fmt.Sprintf("encoder.blocks.%d.", i)))
	}
	runtime.GC() // the packed forms so far
	for i := range textLayers {
		at := fmt.Sprintf("decoder.blocks.%d.", i)
		l := layer(at)
		l.cross = normed(at + "cross_attn_ln")
		l.query2, l.key2 = full(at+"cross_attn.query", d, d), plain(at+"cross_attn.key")
		l.value2, l.merged = full(at+"cross_attn.value", d, d), full(at+"cross_attn.out", d, d)
		m.decoder = append(m.decoder, l)
	}
	if err != nil {
		return err
	}
	count := m.vocabulary - 51766 // languages: 100 since version 3, 99 before
	m.ended, m.start, m.languages = 50257, 50258, 50259
	m.transcribe = m.languages + count + 1
	m.silent = m.transcribe + 3
	m.untimed = m.silent + 1
	m.times = m.untimed + 1
	m.never = make([]bool, m.vocabulary)
	for i := m.ended + 1; i < m.times; i++ {
		m.never[i] = true
	}
	for i, word := range m.words[:min(len(m.words), m.ended)] {
		if s := string(word); notSpeech[strings.TrimPrefix(s, " ")] || s == " -" || s == " '" {
			m.never[i] = true
		}
	}
	return nil
}

// notSpeech are signs that open descriptions of sounds.
var notSpeech = func() map[string]bool {
	signs := map[string]bool{}
	for _, s := range strings.Fields("\" # ( ) * + / : ; < = > @ [ \\ ] ^ _ ` { | } ~ 「 」 『 』 << >> <<< >>> -- --- -( -[ (' (\" (( )) ((( ))) [[ ]] {{ }} ♪♪ ♪♪♪ ♩ ♪ ♫ ♬ ♭ ♮ ♯") {
		signs[s] = true
	}
	return signs
}()

func (l *whisperLayer) feed(n neural.Workers, x []float32) []float32 {
	rows := len(x) / len(l.after.Weight)
	wide := l.wide.Apply(n, l.after.Apply(x), rows)
	neural.Gelu(n, wide)
	y := l.back.Apply(n, wide, rows)
	neural.Add(y, x)
	return y
}

// heard is a window of sound the way the decoder reads it.
type heard []*neural.Memory

// listen runs the encoder on up to 30 seconds.
func (m *whisper) listen(ctx context.Context, samples []float32) (heard, error) {
	sound := make([]float32, whisperWindow)
	copy(sound, samples)
	const frames = whisperWindow / hop
	mels, n := len(m.bands), m.workers
	mel := logMel(n, sound, frames, m.bands)
	level(mel)
	x := over(m.conv1, n, mel, mels, 1)
	x = over(m.conv2, n, x, m.width, 2)
	rows := frames / 2
	neural.Add(x, m.audioPlaces)
	for i := range m.encoder {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		l := &m.encoder[i]
		y := l.before.Apply(x)
		memory := remember(n, y, rows, l.key, l.value, m.heads)
		y = l.out.Apply(n, memory.Attend(n, l.query.Apply(n, y, rows), rows), rows)
		neural.Add(y, x)
		x = l.feed(n, y)
		// A layer leaves some 50 MB behind. Left alone, the collector waits
		// for as much garbage as there is model.
		runtime.GC()
	}
	x = m.audioEnd.Apply(x)
	out := make(heard, len(m.decoder))
	for i := range out {
		out[i] = remember(n, x, rows, m.decoder[i].key2, m.decoder[i].value2, m.textHeads)
		if i%4 == 3 {
			runtime.GC()
		}
	}
	return out, ctx.Err()
}

func remember(n neural.Workers, x []float32, rows int, key, value neural.Linear, heads int) *neural.Memory {
	d := key.Out
	keys, values, memory := key.Apply(n, x, rows), value.Apply(n, x, rows), neural.NewMemory(d, heads, rows)
	for r := range rows {
		memory.Add(keys[r*d:(r+1)*d], values[r*d:(r+1)*d])
	}
	return memory
}

// over is GELU of a convolution over three rows.
func over(l neural.Linear, n neural.Workers, x []float32, width, stride int) []float32 {
	rows := len(x) / width
	in := make([]float32, rows/stride*3*width)
	for r := range rows / stride {
		for i := range 3 {
			if t := r*stride + i - 1; t >= 0 && t < rows {
				copy(in[(r*3+i)*width:][:width], x[t*width:])
			}
		}
	}
	y := l.Apply(n, in, rows/stride)
	neural.Gelu(n, y)
	return y
}

// writer is a text under way: what was heard and what was written.
type writer struct {
	m     *whisper
	heard heard
	own   []*neural.Memory
	at    int
}

func (m *whisper) writer(h heard) *writer {
	w := &writer{m: m, heard: h}
	for range m.decoder {
		w.own = append(w.own, neural.NewMemory(m.width, m.textHeads, m.textRows))
	}
	return w
}

// next reads a token and gives the scores of the one after it.
func (w *writer) next(token int) []float32 {
	m, n := w.m, w.m.workers
	x := make([]float32, m.width)
	m.letters.Row(token, x)
	neural.Add(x, m.textPlaces[w.at*m.width:][:m.width])
	w.at++
	for i := range m.decoder {
		l := &m.decoder[i]
		y := l.before.Apply(x)
		w.own[i].Add(l.key.Apply(n, y, 1), l.value.Apply(n, y, 1))
		y = l.out.Apply(n, w.own[i].Attend(1, l.query.Apply(n, y, 1), 1), 1)
		neural.Add(y, x)
		x = y
		y = l.merged.Apply(n, w.heard[i].Attend(n, l.query2.Apply(n, l.cross.Apply(x), 1), 1), 1)
		neural.Add(y, x)
		x = l.feed(n, y)
	}
	return neural.Linear{Matrix: m.letters}.Apply(n, m.textEnd.Apply(x), 1)
}

// language gives how likely each language is, by code.
func (m *whisper) language(h heard) map[string]float32 {
	scores := m.writer(h).next(m.start)[m.languages : m.transcribe-1]
	neural.Softmax(scores)
	out := map[string]float32{}
	for i, p := range scores {
		if i < len(whisperLanguages) {
			out[whisperLanguages[i]] = p
		}
	}
	return out
}

type phrase struct {
	start, end float64 // seconds
	text       string
}

// attempt is one try to write a window down.
type attempt struct {
	tokens  []int
	sure    float64 // mean logarithm of the tokens' chances
	silence float64
	circles bool // says the same again and again
	phrases []phrase
	next    float64 // where to go on, seconds; 0: after the window
}

// write puts one window into words. When the text looks wrong it tries again,
// less strict about the likeliest word each time.
func (m *whisper) write(ctx context.Context, h heard, language string, seconds float64) (attempt, error) {
	var best attempt
	for i, heat := range []float64{0, 0.3, 0.6, 0.9} {
		one, err := m.attempt(ctx, h, language, seconds, heat)
		if err != nil {
			return one, err
		}
		if one.silence > 0.6 && one.sure < -1 {
			return attempt{}, nil
		}
		if i == 0 || best.circles && !one.circles || best.circles == one.circles && one.sure > best.sure {
			best = one
		}
		if !one.circles && one.sure >= -1 {
			break
		}
	}
	return best, nil
}

func (m *whisper) attempt(ctx context.Context, h heard, language string, seconds, heat float64) (attempt, error) {
	w, a := m.writer(h), attempt{}
	index := slices.Index(whisperLanguages, language)
	if index < 0 || m.languages+index >= m.transcribe-1 {
		return a, fmt.Errorf("the model does not know the language %q", language)
	}
	first := w.next(m.start)
	neural.Softmax(first)
	a.silence = float64(first[m.silent])
	w.next(m.languages + index)
	scores := w.next(m.transcribe)
	random := rand.New(rand.NewPCG(1, uint64(heat*10))) // #nosec G404 -- the same text each time, not a secret
	last := m.times + int(seconds/timeStep)
	for len(a.tokens) < m.textRows/2 {
		if ctx.Err() != nil {
			return a, ctx.Err()
		}
		m.rules(scores, a.tokens, last)
		token, chance := choose(scores, heat, random)
		a.sure += math.Log(max(chance, 1e-10))
		if token == m.ended {
			break
		}
		a.tokens = append(a.tokens, token)
		// Nothing good follows once it runs in circles.
		if len(a.tokens)%32 == 0 {
			if m.circles(a.tokens) {
				a.circles = true
				break
			}
			runtime.GC() // as in listen
		}
		scores = w.next(token)
	}
	a.sure /= float64(len(a.tokens) + 1)
	a.circles = a.circles || m.circles(a.tokens)
	m.lines(&a, seconds)
	return a, nil
}

// rules strikes out what may not come next: times go up, come in pairs
// around text, and the first is near the start.
func (m *whisper) rules(scores []float32, tokens []int, last int) {
	never := float32(math.Inf(-1))
	for i, no := range m.never {
		if no {
			scores[i] = never
		}
	}
	strike := func(from, to int) {
		for i := max(from, 0); i < min(to, len(scores)); i++ {
			scores[i] = never
		}
	}
	strike(last+1, len(scores))
	if len(tokens) == 0 {
		strike(0, m.times)
		strike(m.times+50, len(scores))
		return
	}
	isTime := func(back int) bool { return len(tokens) < back || tokens[len(tokens)-back] >= m.times }
	if isTime(1) {
		if isTime(2) {
			strike(m.times, len(scores))
		} else {
			strike(0, m.ended)
		}
	}
	for i := len(tokens) - 1; i >= 0; i-- {
		if tokens[i] >= m.times {
			from := tokens[i] + 1
			if i == len(tokens)-1 && !isTime(2) {
				from-- // the next line may start where this one ends
			}
			strike(m.times, from)
			break
		}
	}
	// A time comes when all of them together are likelier than any word.
	top, word, sum := never, never, 0.0
	for _, v := range scores {
		top = max(top, v)
	}
	for _, v := range scores[:m.times] {
		word = max(word, v)
	}
	for _, v := range scores[m.times:] {
		sum += math.Exp(float64(v - top))
	}
	if sum > math.Exp(float64(word-top)) {
		strike(0, m.times)
	}
}

func choose(scores []float32, heat float64, random *rand.Rand) (token int, chance float64) {
	for i, v := range scores {
		if v > scores[token] {
			token = i
		}
	}
	top, sum, spread := float64(scores[token]), 0.0, 0.0
	for _, v := range scores {
		sum += math.Exp(float64(v) - top)
	}
	if heat > 0 {
		for _, v := range scores {
			spread += math.Exp((float64(v) - top) / heat)
		}
		left := random.Float64() * spread
		for i, v := range scores {
			if left -= math.Exp((float64(v) - top) / heat); left < 0 {
				token = i
				break
			}
		}
	}
	return token, math.Exp(float64(scores[token])-top) / sum
}

func (m *whisper) text(tokens []int) string {
	var out []byte
	for _, t := range tokens {
		if t < len(m.words) && t < m.ended {
			out = append(out, m.words[t]...)
		}
	}
	return strings.ToValidUTF8(string(out), "")
}

// circles tells by how well a text can be packed.
func (m *whisper) circles(tokens []int) bool {
	text := m.text(tokens)
	if utf8.RuneCountInString(text) < 30 {
		return false
	}
	var packed bytes.Buffer
	z, err := flate.NewWriter(&packed, flate.DefaultCompression)
	if err != nil {
		return false
	}
	_, _ = z.Write([]byte(text))
	_ = z.Close()
	// Letters of three bytes pack better than those the limit was made for.
	limit := 2.4 * math.Sqrt(float64(len(text))/float64(utf8.RuneCountInString(text)))
	return float64(len(text))/float64(packed.Len()) > limit
}

// lines cuts the tokens at the times. Text after the last pair of times is
// cut off by the window: it is heard again in the next one.
func (m *whisper) lines(a *attempt, seconds float64) {
	at := func(token int) float64 { return min(float64(token-m.times)*timeStep, seconds) }
	from, start := 0, 0.0
	for i, t := range a.tokens {
		if t < m.times {
			continue
		}
		if text := strings.TrimSpace(m.text(a.tokens[from:i])); text != "" {
			a.phrases = append(a.phrases, phrase{start, at(t), text})
			a.next = at(t)
		}
		from, start = i+1, at(t)
	}
	rest := strings.TrimSpace(m.text(a.tokens[from:]))
	switch {
	case rest == "":
		// One time at the end: silence follows it.
		if n := len(a.tokens); n > 1 && a.tokens[n-1] >= m.times && a.tokens[n-2] < m.times {
			a.next = 0
		}
	case len(a.phrases) == 0 || a.next < seconds/2 || seconds < whisperWindow/sampleRate-1:
		a.phrases = append(a.phrases, phrase{start, seconds, rest})
		a.next = 0
	}
}

// read writes down a recording of any length, except what is less sure of
// itself than least.
func (m *whisper) read(ctx context.Context, samples []float32, first heard, language string, least float64) ([]phrase, error) {
	var all []phrase
	for at := 0; at < len(samples); {
		part := samples[at:min(at+whisperWindow, len(samples))]
		seconds := float64(len(part)) / sampleRate
		if seconds < 0.1 {
			break
		}
		h := first
		if first = nil; h == nil {
			var err error
			if h, err = m.listen(ctx, part); err != nil {
				return nil, err
			}
		}
		one, err := m.write(ctx, h, language, seconds)
		if err != nil {
			return nil, err
		}
		if one.circles || one.sure < least {
			one.phrases = nil
		}
		offset := float64(at) / sampleRate
		for _, p := range one.phrases {
			if n := len(all); n > 0 && all[n-1].text == p.text {
				all[n-1].end = p.end + offset
				continue
			}
			all = append(all, phrase{p.start + offset, p.end + offset, p.text})
		}
		if one.next > 1 && !one.circles {
			at += int(one.next * sampleRate)
		} else {
			at += len(part)
		}
	}
	return all, nil
}
