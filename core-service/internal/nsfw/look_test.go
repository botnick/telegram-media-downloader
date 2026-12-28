package nsfw

import (
	"encoding/json"
	"image"
	"image/color"
	_ "image/jpeg"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// The scores are those of the published model, before its weights were rounded.
func TestScoreIsThatOfTheOriginal(t *testing.T) {
	eye := &Eye{}
	defer eye.Rest()
	for k, want := range map[int]float64{1: 0.04977, 2: 0.03544, 5: 0.02156, 8: 0.02627} {
		img := image.NewRGBA(image.Rect(0, 0, side, side))
		for y := range side {
			for x := range side {
				img.Set(x, y, color.RGBA{uint8(x*k + y), uint8((x + y*k) / 3), uint8(x * y / (40 * k)), 255}) // #nosec G115 -- meant to wrap
			}
		}
		got, err := eye.Score(img, 2)
		if err != nil || math.Abs(got-want) > 0.005 {
			t.Errorf("picture %d: %v instead of %v, %v", k, got, want, err)
		}
	}
}

func TestLongPicturesAreLookedAtFromEndToEnd(t *testing.T) {
	for _, test := range []struct {
		in   image.Rectangle
		want []image.Rectangle
	}{
		{image.Rect(0, 0, 0, 5), nil},
		{image.Rect(10, 20, 110, 120), []image.Rectangle{image.Rect(10, 20, 110, 120)}},
		{image.Rect(0, 0, 110, 100), []image.Rectangle{image.Rect(5, 0, 105, 100)}},
		{image.Rect(0, 0, 90, 160), []image.Rectangle{image.Rect(0, 0, 90, 90), image.Rect(0, 70, 90, 160)}},
		{image.Rect(0, 0, 1000, 100), []image.Rectangle{image.Rect(0, 0, 100, 100), image.Rect(450, 0, 550, 100), image.Rect(900, 0, 1000, 100)}},
	} {
		got := squares(test.in)
		if len(got) != len(test.want) {
			t.Fatalf("%v: %v", test.in, got)
		}
		for i := range got {
			if got[i] != test.want[i] {
				t.Fatalf("%v: %v", test.in, got)
			}
		}
	}
}

// TGDL_NSFW_DIR holds pictures and the scores of the original for them:
// scores.json, {"file": score}.
func TestRealPictures(t *testing.T) {
	dir := os.Getenv("TGDL_NSFW_DIR")
	raw, err := os.ReadFile(filepath.Join(dir, "scores.json"))
	if dir == "" || err != nil {
		t.Skip("no pictures")
	}
	want := map[string]float64{}
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	eye, sum, most, other := &Eye{}, 0.0, 0.0, 0
	for name, score := range want {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		img, _, err := image.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(name, err)
		}
		got, err := eye.Score(img, 8)
		if err != nil {
			t.Fatal(err)
		}
		sum, most = sum+math.Abs(got-score), max(most, math.Abs(got-score))
		if (got >= 0.6) != (score >= 0.6) {
			other++
		}
	}
	t.Logf("%d pictures: %.4f off on average, %.3f at most, %d on the other side of 0.6", len(want), sum/float64(len(want)), most, other)
	if sum/float64(len(want)) > 0.02 {
		t.Fail()
	}
}
