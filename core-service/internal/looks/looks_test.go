package looks

import (
	"fmt"
	"image"
	"image/color"
	"math/rand/v2"
	"testing"
)

// scene draws the same picture for the same seed at any size.
func scene(seed uint64, w, h int, mark bool) image.Image {
	r := rand.New(rand.NewPCG(seed, 7))
	type disc struct{ x, y, size, shade float64 }
	discs := make([]disc, 40)
	for i := range discs {
		discs[i] = disc{r.Float64(), r.Float64(), 0.03 + r.Float64()*0.15, r.Float64() * 255}
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			fx, fy, v := float64(x)/float64(w), float64(y)/float64(h), 128.0
			for _, d := range discs {
				if (fx-d.x)*(fx-d.x)+(fy-d.y)*(fy-d.y) < d.size*d.size {
					v = d.shade
				}
			}
			if mark && fx > 0.7 && fy > 0.92 {
				v = 255
			}
			img.Set(x, y, color.Gray{uint8(v)})
		}
	}
	return img
}

func mustPrint(t *testing.T, img image.Image) Print {
	t.Helper()
	p, ok := FromImage(img)
	if !ok {
		t.Fatal("no fingerprint")
	}
	return p
}

func TestCopiesMatchAndOthersDoNot(t *testing.T) {
	var originals []Print
	for seed := range uint64(12) {
		p := mustPrint(t, scene(seed, 320, 240, false))
		for name, copied := range map[string]image.Image{"smaller": scene(seed, 160, 120, false), "marked": scene(seed, 320, 240, true)} {
			if q := mustPrint(t, copied); !Same.alike(p, q) {
				t.Errorf("%d %s: %d", seed, name, p.Apart(q))
			}
		}
		for i, q := range originals {
			if Near.alike(p, q) {
				t.Errorf("%d and %d are different: %d", seed, i, p.Apart(q))
			}
		}
		originals = append(originals, p)
	}
	blank := image.NewGray(image.Rect(0, 0, 64, 64))
	if _, ok := FromImage(blank); ok {
		t.Error("a blank picture has a fingerprint")
	}
	if got := Prints(originals[1].Append(originals[0].Append(nil))); len(got) != 2 || got[0] != originals[0] || got[1] != originals[1] {
		t.Errorf("stored %v", got)
	}
}

func flip(p Print, from, n int) Print {
	for i := from; i < from+n; i++ {
		p[i%4] ^= 1 << (i / 4)
	}
	return p
}

func ids(groups [][]Item) string {
	var out [][]int64
	for _, g := range groups {
		var list []int64
		for _, it := range g {
			list = append(list, it.ID)
		}
		out = append(out, list)
	}
	return fmt.Sprint(out)
}

func TestGroup(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	random := func() Print { return Print{r.Uint64(), r.Uint64(), r.Uint64(), r.Uint64()} }
	photo := func(id int64, p Print, w, h int, size int64) Item {
		return Item{ID: id, Prints: []Print{p}, Width: w, Height: h, Size: size}
	}
	p, q := random(), random()
	tinted := p
	tinted[4] ^= 0x4000
	items := []Item{
		photo(1, flip(p, 0, 20), 800, 600, 50),
		photo(2, p, 1600, 1200, 300), // the best
		photo(3, flip(p, 100, 32), 800, 600, 60),
		photo(4, flip(p, 0, 40), 800, 600, 55), // 40 from the best, 20 from 1: no chain
		photo(5, flip(p, 0, 2), 600, 800, 10),  // another shape
		photo(6, q, 100, 100, 5),
		photo(7, q, 100, 100, 9),
		photo(8, q, 0, 0, 9), // size unknown
		{ID: 9, Width: 1, Height: 1},
		photo(10, tinted, 800, 600, 1), // the same drawing in another colour
	}
	if got := ids(Group(items, Same, nil)); got != "[[2 3 1] [7 6 8]]" {
		t.Error(got)
	}
	if got := ids(Group(items, Near, nil)); got != "[[2 3 4 1 10] [7 6 8]]" {
		t.Error(got)
	}
	if got := ids(Group(items, Same, map[[2]int64]bool{{2, 3}: true, {6, 7}: true})); got != "[[2 1] [7 8]]" {
		t.Error(got)
	}

	frames := func(change ...int) []Print {
		out := make([]Print, VideoFrames)
		for i := range out {
			out[i] = Print{uint64(i + 1), uint64(i+1) * 77, 5, 6}
			if len(change) > i {
				out[i] = flip(out[i], 0, change[i])
			}
		}
		return out
	}
	video := func(id, ms int64, prints []Print) Item {
		return Item{ID: id, Video: true, Prints: prints, DurationMs: ms, Width: 640, Height: 360, Size: 100 - id}
	}
	blank := frames()
	blank[0], blank[1], blank[2], blank[3] = Print{}, Print{}, Print{}, Print{}
	items = []Item{
		video(1, 60000, frames()), video(2, 60400, frames(48, 0, 90)), video(3, 60300, frames(90, 90)),
		video(4, 62000, frames()), video(5, 60000, blank), video(6, 60000, blank),
		photo(7, frames()[0], 640, 360, 1),
	}
	if got := ids(Group(items, Same, nil)); got != "[[1 2]]" {
		t.Error(got)
	}
}

// The index must find what comparing all pairs finds.
func TestIndexMissesNothing(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	var items []Item
	for i := range 3000 {
		p := Print{r.Uint64(), r.Uint64(), r.Uint64(), r.Uint64()}
		if i > 0 && i%3 == 0 {
			p = items[r.IntN(i)].Prints[0]
			for range r.IntN(Same.bits + 4) {
				p[r.IntN(4)] ^= 1 << r.IntN(64)
			}
		}
		items = append(items, Item{ID: int64(i), Prints: []Print{p}})
	}
	found := matches(items, Same)
	pairs := 0
	for i := range items {
		var want []int32
		for j := i + 1; j < len(items); j++ {
			if Same.alike(items[i].Prints[0], items[j].Prints[0]) {
				want = append(want, int32(j))
			}
		}
		pairs += len(want)
		if fmt.Sprint(found[i]) != fmt.Sprint(want) {
			t.Errorf("%d: %v, want %v", i, found[i], want)
		}
	}
	if pairs < 500 {
		t.Fatalf("only %d pairs", pairs)
	}
}
