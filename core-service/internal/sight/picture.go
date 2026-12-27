package sight

import (
	"errors"
	"image"
	"math"

	"golang.org/x/image/draw"

	"github.com/botnick/telegram-media-downloader/core-service/internal/neural"
)

const (
	side  = 224 // of the square the network looks at
	patch = 32
	rows  = (side/patch)*(side/patch) + 1
)

// What the values of red, green and blue were in the pictures it learned from.
var (
	middle = [3]float32{0.48145466, 0.4578275, 0.40821073}
	spread = [3]float32{0.26862954, 0.26130258, 0.27577711}
)

type eye struct {
	patches       neural.Linear
	class, places []float32
	first, last   neural.Norm
	layers        []layer
	end           neural.Linear
}

func newEye(t *neural.Tensors) (*eye, error) {
	e := &eye{
		patches: t.Turn("patches", 3*patch*patch, width),
		class:   t.Floats("class", width), places: t.Floats("places", rows, width),
		first: t.Norm("first", width), last: t.Norm("last", width),
		layers: layersOf(t, "layers."), end: t.Turn("end", width, Size),
	}
	if t.Err == nil && len(e.layers) == 0 {
		t.Err = errors.New("the model file is damaged")
	}
	return e, t.Err
}

// square is the middle of a picture as the network sees it. See-through parts
// are white.
func square(img image.Image) *image.RGBA {
	b := img.Bounds()
	least := min(b.Dx(), b.Dy())
	x, y := b.Min.X+(b.Dx()-least)/2, b.Min.Y+(b.Dy()-least)/2
	out := image.NewRGBA(image.Rect(0, 0, side, side))
	draw.Draw(out, out.Rect, image.White, image.Point{}, draw.Src)
	draw.CatmullRom.Scale(out, out.Rect, img, image.Rect(x, y, x+least, y+least), draw.Over, nil)
	return out
}

func (e *eye) see(n neural.Workers, img *image.RGBA) []float32 {
	const across = side / patch
	in := make([]float32, (rows-1)*3*patch*patch)
	for i := range rows - 1 {
		to := in[i*3*patch*patch:]
		for y := range patch {
			line := img.Pix[(i/across*patch+y)*img.Stride+4*(i%across*patch):]
			for x := range patch {
				for c := range 3 {
					to[c*patch*patch+y*patch+x] = (float32(line[4*x+c])/255 - middle[c]) / spread[c]
				}
			}
		}
	}
	x := append(append(make([]float32, 0, rows*width), e.class...), e.patches.Apply(n, in, rows-1)...)
	neural.Add(x, e.places)
	x = e.first.Apply(x)
	for i := range e.layers {
		x = e.layers[i].before(n, x)
	}
	return unit(e.end.Apply(n, e.last.Apply(x[:width]), 1))
}

// unit gives a vector the length 1.
func unit(x []float32) []float32 {
	sum := 0.0
	for _, v := range x {
		sum += float64(v) * float64(v)
	}
	by := float32(1 / math.Sqrt(max(sum, 1e-12)))
	for i := range x {
		x[i] *= by
	}
	return x
}
