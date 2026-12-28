package faces

import (
	"encoding/json"
	"image"
	"image/color"
	_ "image/jpeg"
	"math"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/image/draw"
)

func TestNoFaceInNothing(t *testing.T) {
	e := &Engine{}
	defer e.Rest()
	img := image.NewRGBA(image.Rect(0, 0, 700, 40))
	for i := range img.Pix {
		img.Pix[i] = uint8(i % 251) // #nosec G115 -- below 251
	}
	for _, picture := range []image.Image{img, image.NewRGBA(image.Rect(0, 0, 0, 9)), image.NewUniform(color.White)} {
		if _, ok := picture.(*image.Uniform); ok {
			picture = image.NewGray(image.Rect(5, 5, 6, 6))
		}
		if found, err := e.Look(picture, 0.5, 10, 2); err != nil || len(found) != 0 {
			t.Errorf("%v: %v, %v", picture.Bounds(), found, err)
		}
	}
}

func TestAlign(t *testing.T) {
	const turn, scale, right, down = 0.4, 2.5, 30.0, -12.0
	var points [5]point
	for i, p := range places {
		x, y := p.x*scale, p.y*scale
		points[i] = point{x*math.Cos(turn) - y*math.Sin(turn) + right, x*math.Sin(turn) + y*math.Cos(turn) + down}
	}
	a, b, dx, dy := align(points)
	for _, v := range [][2]float64{{a, scale * math.Cos(turn)}, {b, scale * math.Sin(turn)}, {dx, right}, {dy, down}} {
		if math.Abs(v[0]-v[1]) > 1e-9 {
			t.Fatalf("%v %v %v %v", a, b, dx, dy)
		}
	}
}

func TestBestOfEachFace(t *testing.T) {
	got := best([]Face{{X: 0, W: 10, H: 10, Score: 0.6}, {X: 1, W: 10, H: 10, Score: 0.9}, {X: 50, W: 10, H: 10, Score: 0.7}})
	if len(got) != 2 || got[0].Score != 0.9 || got[1].X != 50 {
		t.Fatalf("%v", got)
	}
}

// TGDL_FACES_DIR holds pictures and, in ref.json, what OpenCV finds in them
// with the original models.
func TestSameAsOpenCV(t *testing.T) {
	dir := os.Getenv("TGDL_FACES_DIR")
	raw, err := os.ReadFile(filepath.Join(dir, "ref.json"))
	if dir == "" || err != nil {
		t.Skip("no pictures")
	}
	want := map[string]struct {
		Box   [4]float64
		Score float64
		Who   []float32
	}{}
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	apart := func(a, b []float32) float64 {
		sum := 0.0
		for i := range a {
			sum += float64(a[i]-b[i]) * float64(a[i]-b[i])
		}
		return math.Sqrt(sum)
	}
	e := &Engine{}
	missed, sum, most, sumLarge, mostLarge := 0, 0.0, 0.0, 0.0, 0.0
	for name, w := range want {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		img, _, err := image.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		large := image.NewRGBA(image.Rect(-7, 9, 1993, 2009)) // eight times, somewhere else
		draw.CatmullRom.Scale(large, large.Rect, img, img.Bounds(), draw.Src, nil)
		for by, picture := range map[float64]image.Image{1: img, 8: large} {
			found, err := e.Look(picture, 0.5, 20, 8)
			if err != nil {
				t.Fatal(err)
			}
			at := -1
			for i, f := range found {
				o := picture.Bounds().Min
				if Shared((f.X-float64(o.X))/by, (f.Y-float64(o.Y))/by, f.W/by, f.H/by, w.Box[0], w.Box[1], w.Box[2], w.Box[3]) > 0.6 {
					at = i
				}
			}
			if at < 0 {
				missed++
				t.Logf("%s, %v times: %d others", name, by, len(found))
				continue
			}
			if d := apart(found[at].Who, w.Who); by == 1 {
				sum, most = sum+d, max(most, d)
			} else {
				sumLarge, mostLarge = sumLarge+d, max(mostLarge, d)
			}
		}
	}
	n := float64(len(want))
	t.Logf("%v faces, %d missed; %.3f apart on average, %.3f at most; enlarged %.3f and %.3f", n, missed, sum/n, most, sumLarge/n, mostLarge)
	if missed > len(want)/50 || sum/n > 0.25 || sumLarge/n > 0.35 {
		t.Fail()
	}
}
