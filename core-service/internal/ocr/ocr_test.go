package ocr

import (
	"image"
	"image/color"
	"math"
	"testing"
	"unicode"

	"github.com/botnick/telegram-media-downloader/core-service/internal/graph"
)

// A slanted bar gives a box around it that is as slanted.
func TestMarks(t *testing.T) {
	m := &graph.Picture{H: 120, W: 200, C: 1, V: make([]float32, 120*200)}
	for x := 40; x < 160; x++ {
		middle := 50 + (x-40)/6
		for y := middle - 5; y <= middle+5; y++ {
			m.V[y*200+x] = 0.9
		}
	}
	m.V[5*200+5] = 0.9 // a speck
	boxes := marks(m)
	if len(boxes) != 1 {
		t.Fatalf("%d boxes", len(boxes))
	}
	b := boxes[0]
	if slant := (b[1].Y - b[0].Y) / (b[1].X - b[0].X); math.Abs(slant-1.0/6) > 0.03 {
		t.Errorf("slant %v in %v", slant, b)
	}
	if b[0].X > 40 || b[0].X < 25 || b[1].X < 159 || b[2].Y < b[1].Y || b[3].Y < b[0].Y || b[3].X > b[2].X {
		t.Errorf("box %v", b)
	}
}

func TestCutAndResize(t *testing.T) {
	p := &graph.Grid[uint8]{H: 20, W: 40, C: 3, V: make([]uint8, 20*40*3)}
	for i := range p.V {
		p.V[i] = uint8(i / 3 % 40) // brighter to the right
	}
	piece := cut(p, Box{{10, 5}, {30, 5}, {30, 15}, {10, 15}})
	if piece.H != 10 || piece.W != 20 || math.Abs(float64(piece.V[0]-10)) > 0.01 || math.Abs(float64(piece.V[19*3]-29)) > 0.01 {
		t.Errorf("%dx%d from %v to %v", piece.H, piece.W, piece.V[0], piece.V[19*3])
	}
	flat := turned(piece)
	if flat.H != 20 || flat.W != 10 || flat.V[0] != piece.V[19*3] {
		t.Errorf("turned: %dx%d, %v", flat.H, flat.W, flat.V[0])
	}
	small, large := resize(2, p, 5, 10), resize(2, p, 40, 80)
	if math.Abs(float64(small.V[0]-1.5)) > 1e-4 || math.Abs(float64(small.V[9*3]-37.5)) > 1e-4 {
		t.Errorf("smaller: %v to %v", small.V[0], small.V[9*3])
	}
	if large.V[0] != 0 || large.V[79*3] != 39 || math.Abs(float64(large.V[40*3]-19.75)) > 1e-4 {
		t.Errorf("larger: %v, %v, %v", large.V[0], large.V[40*3], large.V[79*3])
	}
}

func TestOrder(t *testing.T) {
	at := func(text string, x, y float64) Line {
		return Line{Text: text, Box: Box{{x, y}, {x + 50, y}, {x + 50, y + 20}, {x, y + 20}}}
	}
	lines := inOrder([]Line{at("4", 100, 63), at("1", 10, 5), at("3", 10, 60), at("2", 100, 0)})
	for i, l := range lines {
		if l.Text != string(rune('1'+i)) {
			t.Fatalf("%d is %q", i, l.Text)
		}
	}
}

func TestText(t *testing.T) {
	if got := clean("เเม่  นํา "); got != "แม่ นำ" {
		t.Errorf("clean: %q", got)
	}
	if a, b := Fold("ลำบาก ที่ Shop"), Fold("ลาบากที shop"); a != b || a != "ลาบากทshop" {
		t.Errorf("fold: %q, %q", a, b)
	}
	if a, b := Fold("كتاب ٢٠٢٤ مدرسة أحمد"), Fold("کتاب 2024 مدرسه احمد"); a != b {
		t.Errorf("fold: %q, %q", a, b)
	}
	// As the picture shows it from left to right, and as one writes it.
	if got := fromTheRight(".(2024) (TlH3) يبرع صن"); got != "نص عربي (TlH3) (2024)." {
		t.Errorf("from the right: %q", got)
	}
	if got := fromTheRight("Hello 12"); got != "Hello 12" {
		t.Errorf("not Arabic: %q", got)
	}
	if !own("Привет", unicode.Cyrillic) || own("Hi Привет everybody", unicode.Cyrillic) || own("да", unicode.Cyrillic) {
		t.Error("own letters")
	}
	for text, want := range map[string]bool{"ก": false, "--": false, "中文": false, "abcd": true, "ab": false} {
		if got := worth(Line{Text: text, Sure: 0.6}); got != want {
			t.Errorf("worth %q: %v", text, got)
		}
	}
	if !worth(Line{Text: "50", Sure: 0.95}) {
		t.Error("a sure number is worth keeping")
	}
	for _, c := range []struct {
		a, b string
		want bool
	}{{"โรงเรียนหมอนทอง", "โรงเรยนหมอนทอง", true}, {"abcd", "abxy", false}, {"", "a", false}, {"สวัสดี", "ลดราคา", false}} {
		if got := agree(c.a, c.b); got != c.want {
			t.Errorf("agree(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

// With the real models: nothing in an empty picture, a long picture and a
// tiny one, and the same text in both packs.
func TestRealModels(t *testing.T) {
	e := New(models(t))
	for _, size := range [][2]int{{1, 1}, {8, 8}, {30, 2000}, {2000, 30}, {640, 480}, {4000, 3000}} {
		img := image.NewRGBA(image.Rect(0, 0, size[0], size[1]))
		for i := range img.Pix {
			img.Pix[i] = 255
		}
		img.Set(0, 0, color.Black)
		for _, pack := range []string{ThaiEnglish, Every} {
			lines, _, _, err := e.Read(t.Context(), pack, img)
			if err != nil || len(lines) > 0 {
				t.Errorf("%v %s: %v %v", size, pack, lines, err)
			}
		}
	}
	e.Rest()
}
