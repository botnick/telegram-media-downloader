package sight

import (
	"encoding/json"
	"image"
	_ "image/png"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/neural"
)

func some(r *rand.Rand) []float32 {
	v := make([]float32, Size)
	for i := range v {
		v[i] = float32(r.NormFloat64())
	}
	return unit(v)
}

func TestPackAndBest(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	a, b, q := some(r), some(r), some(r)
	raw := Pack([]Moment{{0, a}, {90_000, b}})
	if len(raw) != 2*stored {
		t.Fatal(len(raw))
	}
	back := Unpack(raw)
	if len(back) != 2 || back[1].At != 90_000 || dot(back[0].Vector, a) < 0.9995 {
		t.Fatalf("%v", dot(back[0].Vector, a))
	}
	want, at := dot(q, a), int64(0)
	if d := dot(q, b); d > want {
		want, at = d, 90_000
	}
	if score, when := NewQuery(q).Best(raw); math.Abs(float64(score-want)) > 0.005 || when != at {
		t.Errorf("%v at %d, want %v at %d", score, when, want, at)
	}
	if score, _ := NewQuery(a).Best(raw); score < 0.995 {
		t.Errorf("itself: %v", score)
	}
	if score, _ := NewQuery(a).Best(nil); score != -1 || Unpack([]byte("short")) != nil {
		t.Error("found something in nothing")
	}
}

func TestFewerKeepsWhatIsDifferent(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	same := some(r)
	var all []Moment
	for i := range mostMoments {
		all = append(all, Moment{int64(i), some(r)})
	}
	for i := range 5 {
		all = append(all, Moment{int64(100 + i), same})
	}
	left := fewer(all)
	copies := 0
	for _, m := range left {
		if m.At >= 100 {
			copies++
		}
	}
	if len(left) != mostMoments || copies != 1 {
		t.Errorf("%d left, %d of them alike", len(left), copies)
	}
}

func TestCut(t *testing.T) {
	r := &reader{pieces: map[string]int32{"▁": 4, "▁a": 5, "b": 6, "ab": 7, "▁ab": 8, "c": 9}, scores: []float32{0, 0, 0, 0, -2, -3, -3, -5, -9, -3}, longest: 3, least: -19}
	for text, want := range map[string][]int32{
		"":         {0, 2},
		"ab":       {0, 5, 6, 2}, // -6 beats -7 and -9
		"  c  ＡB ": {0, 4, 9, 4, 3, 2},
		"cxyc":     {0, 4, 9, 3, 9, 2},
	} {
		if got := r.cut(text); !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
	long := ""
	for range 200 {
		long += "c "
	}
	if got := r.cut(long); len(got) != most || got[most-1] != sentenceEnd {
		t.Errorf("%d pieces", len(got))
	}
}

func TestDamagedModels(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m")
	if err := os.WriteFile(path, []byte("\x02\x00\x00\x00\x00\x00\x00\x00{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	tensors, err := neural.ReadTensors(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newEye(tensors); err == nil {
		t.Error("took an empty file for pictures")
	}
	if _, err := newReader(tensors); err == nil {
		t.Error("took an empty file for words")
	}
}

// With the real models: TGDL_SIGHT_DIR has them and ref.json, which says what
// the original program makes of the same texts and pictures.
func TestRealModels(t *testing.T) {
	dir := os.Getenv("TGDL_SIGHT_DIR")
	if dir == "" {
		t.Skip("TGDL_SIGHT_DIR is not set")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "ref.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ref struct {
		Texts, Many  []string
		IDs, ManyIDs [][]int32
		Vectors      [][]float32
		Pictures     map[string][]float32
	}
	if err := json.Unmarshal(raw, &ref); err != nil {
		t.Fatal(err)
	}
	e := New(dir)
	start := time.Now()
	words, err := e.loadWords()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("words loaded in %v", time.Since(start))
	for i, text := range ref.Texts {
		if got := words.cut(text); !slices.Equal(got, ref.IDs[i]) {
			t.Errorf("%q: %v, want %v", text, got, ref.IDs[i])
		}
		start := time.Now()
		v, err := e.Words(text)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%q: %.4f in %v", text, dot(v, ref.Vectors[i]), time.Since(start))
		if dot(v, ref.Vectors[i]) < 0.995 {
			t.Errorf("%q: %v", text, dot(v, ref.Vectors[i]))
		}
	}
	wrong := 0
	for i, text := range ref.Many {
		if got := words.cut(text); !slices.Equal(got, ref.ManyIDs[i]) {
			if wrong++; wrong < 8 {
				t.Logf("%q: %v, want %v", text, got, ref.ManyIDs[i])
			}
		}
	}
	if t.Logf("%d of %d texts cut otherwise", wrong, len(ref.Many)); wrong*200 > len(ref.Many) {
		t.Error("too many")
	}
	for name, want := range ref.Pictures {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		img, _, err := image.Decode(f)
		_ = f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.Picture(img); err != nil { // loads
			t.Fatal(err)
		}
		for _, threads := range []int{1, 0} {
			e.Use(threads)
			start := time.Now()
			v, _ := e.Picture(img)
			t.Logf("%s: %.4f in %v with %d", name, dot(v, want), time.Since(start), threads)
			if dot(v, want) < 0.99 {
				t.Errorf("%s: %v", name, dot(v, want))
			}
		}
	}
}
