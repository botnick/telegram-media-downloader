package speech

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"math/cmplx"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func randoms(n int) []float32 {
	random, out := rand.New(rand.NewPCG(3, uint64(n))), make([]float32, n)
	for i := range out {
		out[i] = random.Float32()*2 - 1
	}
	return out
}

func near(t *testing.T, what string, got, want []float32, by float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d values, want %d", what, len(got), len(want))
	}
	for i := range got {
		if !(math.Abs(float64(got[i]-want[i])) <= by) {
			t.Fatalf("%s: value %d is %v, want %v", what, i, got[i], want[i])
		}
	}
}

func TestLinear(t *testing.T) {
	const in, out = 64, 37 // the last panel is not full
	weights, bias := randoms(in*out), randoms(out)
	packed := newByteMatrix(in, out, perBlock)
	exact := make([]float32, in*out)
	for o := range out {
		for i := range in {
			at := o/lanes*in*lanes + o%lanes + i*lanes
			packed.bytes[at] = int8(math.Round(float64(weights[o*in+i]) * 127))
			packed.scales[o/lanes*2*lanes+i/perBlock*lanes+o%lanes] = 1.0 / 127
			exact[o*in+i] = float32(packed.bytes[at]) / 127
		}
	}
	row := make([]float32, in)
	packed.row(33, row)
	near(t, "row", row, exact[33*in:34*in], 1e-6)
	for _, rows := range []int{1, 6, unpackFrom + 1} {
		x := randoms(rows * in)
		for name, test := range map[string]struct {
			m       *matrix
			weights []float32
		}{"float": {newMatrix(weights, in, out), weights}, "byte": {packed, exact}} {
			want := make([]float32, rows*out)
			for r := range rows {
				for o := range out {
					want[r*out+o] = bias[o]
					for i := range in {
						want[r*out+o] += x[r*in+i] * test.weights[o*in+i]
					}
				}
			}
			near(t, name, linear{test.m, bias}.apply(4, x, rows), want, 1e-4)
		}
	}
}

func TestAttention(t *testing.T) {
	const d, heads, keys, queries = 64, 2, 21, 7
	k, v, q := randoms(keys*d), randoms(keys*d), randoms(queries*d)
	m := newMemory(d, heads, 40)
	for r := range keys {
		m.add(k[r*d:(r+1)*d], v[r*d:(r+1)*d])
	}
	want := make([]float32, queries*d)
	for r := range queries {
		for h := range heads {
			scores, sum := make([]float64, keys), 0.0
			for t := range scores {
				for i := h * 32; i < (h+1)*32; i++ {
					scores[t] += float64(q[r*d+i] * k[t*d+i])
				}
				scores[t] = math.Exp(scores[t] / math.Sqrt(32))
				sum += scores[t]
			}
			for t, s := range scores {
				for i := h * 32; i < (h+1)*32; i++ {
					want[r*d+i] += float32(s / sum * float64(v[t*d+i]))
				}
			}
		}
	}
	near(t, "attention", m.attend(4, q, queries), want, 1e-4)
}

func TestCurves(t *testing.T) {
	x := []float32{-100, -20, -5, -1, -0.1, 0, 0.1, 1, 5, 20}
	want, got := make([]float32, len(x)), slices.Clone(x)
	for i, v := range x {
		if e := math.Exp(float64(v)); math.Abs(float64(exp(v))/e-1) > 1e-5 && e > 1e-30 {
			t.Errorf("exp(%v) = %v, want %v", v, exp(v), e)
		}
		want[i] = float32(float64(v) * 0.5 * math.Erfc(-float64(v)/math.Sqrt2))
	}
	gelu(1, got)
	near(t, "gelu", got, want, 1e-5)
	y := randoms(21)
	softmax(y)
	sum := float32(0)
	for _, v := range y {
		sum += v
	}
	near(t, "softmax", []float32{sum}, []float32{1}, 1e-5)
}

func TestSpectrum(t *testing.T) {
	f, x := spectrum(), randoms(window)
	var got [bins]float32
	f.power(x, make([]complex128, window/2), make([]complex128, window/2), &got)
	want := make([]float32, bins)
	for k := range want {
		sum := complex(0, 0)
		for i, v := range x {
			sum += complex(float64(v)*f.hann[i], 0) * cmplx.Rect(1, -2*math.Pi*float64(i*k)/window)
		}
		want[k] = float32(real(sum)*real(sum) + imag(sum)*imag(sum))
	}
	near(t, "power", got[:], want, 1e-3)
}

func TestHalfAndBlocks(t *testing.T) {
	for bits, want := range map[uint16]float32{0: 0, 0x3c00: 1, 0xc000: -2, 0x3555: 0.33325195, 0x0001: 5.9604645e-08} {
		if got := half(bits); got != want {
			t.Errorf("half(%#x) = %v, want %v", bits, got, want)
		}
	}
	// Scale 1, base -2; the numbers are 0 to 31.
	raw := make([]byte, 24)
	copy(raw, []byte{0x00, 0x3c, 0x00, 0xc0, 0x00, 0x00, 0xff, 0xff})
	for i := range 16 {
		raw[8+i] = byte(i | i<<4)
	}
	var got [perBlock]float32
	unpackBlock(typeQ51, raw, &got)
	for i, v := range got {
		if v != float32(i-2) {
			t.Fatalf("number %d is %v", i, v)
		}
	}
}

// small is a model without weights: enough for the rules about tokens.
func small() *whisper {
	m := &whisper{vocabulary: 51865, textRows: 448, ended: 50257, times: 50364}
	m.never, m.words = make([]bool, m.vocabulary), make([][]byte, m.ended)
	for i := range m.words {
		m.words[i] = []byte{' ', byte('a' + i%26), byte('a' + i/26%26)}
	}
	return m
}

func TestTimesFollowRules(t *testing.T) {
	m := small()
	at := func(seconds float64) int { return m.times + int(seconds/timeStep+0.5) }
	allowed := func(tokens []int, token int) bool {
		scores := make([]float32, m.vocabulary)
		scores[5] = 20 // a word is likely
		if token >= m.times {
			scores[5] = 0
		}
		m.rules(scores, tokens, at(10))
		return !math.IsInf(float64(scores[token]), -1)
	}
	for _, test := range []struct {
		name   string
		tokens []int
		token  int
		want   bool
	}{
		{"starts with a time", nil, 5, false},
		{"starts near the beginning", nil, at(0.5), true},
		{"does not start late", nil, at(2), false},
		{"a word after the start", []int{at(0)}, 5, true},
		{"no second start", []int{at(0)}, at(1), false},
		{"an end after words", []int{at(1), 5}, at(3), true},
		{"time does not go back", []int{at(1), 5}, at(0.5), false},
		{"a start follows an end", []int{at(1), 5, at(3)}, at(3), true},
		{"no word right after an end", []int{at(1), 5, at(3)}, 5, false},
		{"nothing after the sound", []int{at(1), 5}, at(11), false},
	} {
		if got := allowed(test.tokens, test.token); got != test.want {
			t.Errorf("%s: %v", test.name, got)
		}
	}
}

func TestLinesOfAWindow(t *testing.T) {
	m := small()
	at := func(seconds float64) int { return m.times + int(seconds/timeStep+0.5) }
	cut := attempt{tokens: []int{at(0), 1, at(20), at(20), 2, 3}}
	m.lines(&cut, 30)
	if len(cut.phrases) != 1 || cut.phrases[0] != (phrase{0, 20, "ba"}) || cut.next != 20 {
		t.Errorf("text cut off by the window: %+v", cut)
	}
	whole := attempt{tokens: []int{at(0), 1, at(4), at(5), 2, at(9)}}
	m.lines(&whole, 30)
	if len(whole.phrases) != 2 || whole.phrases[1] != (phrase{5, 9, "ca"}) || whole.next != 0 {
		t.Errorf("silence after the text: %+v", whole)
	}
	last := attempt{tokens: []int{at(0), 1, at(4), at(4), 2}}
	m.lines(&last, 12)
	if len(last.phrases) != 2 || last.phrases[1] != (phrase{4, 12, "ca"}) || last.next != 0 {
		t.Errorf("the end of the recording: %+v", last)
	}
	if !m.circles(slices.Repeat([]int{7, 8}, 40)) || m.circles([]int{1, 30, 700, 5, 90, 1200, 44, 300, 15, 260, 77, 999}) {
		t.Error("text that runs in circles is not told from text that does not")
	}
}

func TestLinesBreakAtPauses(t *testing.T) {
	var all []syllable
	for i := range 40 { // 12 seconds, a word every fourth syllable
		text := "ka"
		if i%4 == 3 {
			text = "ka "
		}
		all = append(all, syllable{start: float64(i) * 0.3, end: float64(i)*0.3 + 0.3, text: text})
	}
	all = append(all, syllable{start: 13, end: 13.3, text: "later"})
	markWords(all)
	got := lines(all)
	if len(got) < 3 || len(got[len(got)-1]) != 1 {
		t.Fatalf("%d lines", len(got))
	}
	count := 0
	for _, line := range got[:len(got)-1] {
		count += len(line)
		if line[len(line)-1].end-line[0].start > longestLine || !strings.HasSuffix(line[len(line)-1].text, " ") {
			t.Errorf("a line is too long or ends inside a word: %v", line)
		}
	}
	if count != 40 || lines(nil) != nil {
		t.Errorf("%d syllables", count)
	}
}

func TestThaiWords(t *testing.T) {
	text := []rune("ภายในเวลาสองสัปดาห์เท่านั้นok goฬฬฬน้ำ")
	starts, words, from := betweenWords(text), []string{}, 0
	for i := 1; i <= len(text); i++ {
		if starts[i] {
			words = append(words, string(text[from:i]))
			from = i
		}
	}
	if got := strings.Join(words, "|"); got != "ภายใน|เวลา|สอง|สัปดาห์|เท่านั้น|ok| |go|ฬฬฬ|น้ำ" {
		t.Error(got)
	}
	if got := spaced("ค่าphของสาร is 5 บาท"); got != "ค่า ph ของสาร is 5 บาท" {
		t.Error(got)
	}
}

func TestTrim(t *testing.T) {
	sound := randoms(3 * sampleRate)
	for i := range sound {
		if i > sampleRate && i < 2*sampleRate {
			sound[i] *= 0.001
		}
	}
	all := []syllable{{start: 0, end: 0.5}, {start: 0.5, end: 1.8}, {start: 1.8, end: 3}}
	trim(sound, all)
	if all[0].end != 0.5 || all[1].end < 1 || all[1].end > 1.1 || all[2].start < 1.9 || all[2].start > 2 || all[2].dip > 0.1 || all[1].dip < 0.5 {
		t.Errorf("%+v", all)
	}
	trim(make([]float32, sampleRate), all)
	trim(nil, all)
}

func TestFetch(t *testing.T) {
	content := bytes.Repeat([]byte("0123456789"), 100000)
	sum := sha256.Sum256(content)
	var ranges []string
	served := content
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/model" { // releases answer with a redirect
			http.Redirect(w, r, "/file", http.StatusFound)
			return
		}
		ranges = append(ranges, r.Header.Get("Range"))
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(served))
	}))
	defer server.Close()
	e := New(filepath.Join(t.TempDir(), "speech"))
	f := File{Name: "m.bin", URL: server.URL + "/model", Size: int64(len(content)), SHA256: hex.EncodeToString(sum[:])}
	if got := e.Missing([]File{f}); len(got) != 1 {
		t.Fatal("not missing")
	}
	last := int64(0)
	progress := func(n int64) { last = n }

	served = bytes.Repeat([]byte("x"), len(content))
	if err := e.Fetch(t.Context(), server.Client(), f, progress); err == nil || len(e.Missing([]File{f})) != 1 {
		t.Fatalf("a wrong file was taken: %v", err)
	}
	served = content
	part := filepath.Join(e.dir, "m.bin.part")
	if _, err := os.Stat(part); err == nil {
		t.Fatal("the wrong file was kept")
	}
	if err := os.WriteFile(part, content[:400000], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.Fetch(t.Context(), server.Client(), f, progress); err != nil {
		t.Fatal(err)
	}
	if last != f.Size || ranges[len(ranges)-1] != "bytes=400000-" || len(e.Missing([]File{f})) != 0 {
		t.Errorf("%d bytes, asked for %v", last, ranges)
	}
	if err := e.Remove(); err != nil || len(e.Missing([]File{f})) != 1 {
		t.Errorf("not removed: %v", err)
	}
	f.URL = server.URL + "/file"
	server.Close()
	if err := e.Fetch(t.Context(), server.Client(), f, progress); err == nil {
		t.Error("no error without a server")
	}
}

func TestDamagedModels(t *testing.T) {
	path := filepath.Join(t.TempDir(), "model")
	for _, content := range [][]byte{nil, []byte("text"), []byte("lmgg\xff\xff\xff\xff\xff\xff\xff\xff"), append([]byte{2, 0, 0, 0, 0, 0, 0, 0}, "{}"...), append([]byte{255, 255, 255, 255, 255, 255, 255, 255}, "{}"...)} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadWhisper(path, 1); err == nil {
			t.Errorf("%q is a Whisper model", content)
		}
		if _, err := loadSyllables(path, 1); err == nil {
			t.Errorf("%q is a syllable model", content)
		}
	}
}

// With the real models: TGDL_SPEECH_MODELS is the folder they are in. Sound of
// any length and kind has to pass.
func TestRealModels(t *testing.T) {
	dir := os.Getenv("TGDL_SPEECH_MODELS")
	if dir == "" {
		t.Skip("TGDL_SPEECH_MODELS is not set")
	}
	e := New(dir)
	if missing := e.Missing(Files(Every)); len(missing) > 0 {
		t.Fatalf("missing: %v", missing)
	}
	random := rand.New(rand.NewPCG(5, 6))
	for _, count := range []int{0, 1, 100, 159, 320, 1599, 1601, 15999, 16001, 31 * sampleRate} {
		samples := make([]int16, count)
		for i := range samples {
			samples[i] = int16(random.IntN(8000) - 4000)
		}
		for _, r := range []*Recording{e.Recording(ThaiEnglish, ""), e.Recording(Every, ""), e.Recording(Every, "ja")} {
			result, _, err := r.TranscribeAll(t.Context(), samples)
			if err != nil {
				t.Fatalf("%d samples: %v", count, err)
			}
			for _, s := range result.Segments {
				if s.Start < 0 || s.End < s.Start || s.End > int64(count)*1000/sampleRate+20 {
					t.Errorf("%d samples: %+v", count, s)
				}
			}
		}
	}
	e.Rest()
}
