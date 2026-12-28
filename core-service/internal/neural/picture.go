package neural

import (
	"fmt"
	"image"

	"golang.org/x/image/draw"
)

// Layer is one step of a transformer whose rows all see each other.
type Layer struct {
	width, heads         int
	least                float64
	first, second        Norm
	qkv, out, wide, back Linear
}

// Layers reads layers.0, layers.1 and so on. least is what their norms add to
// the spread.
func Layers(t *Tensors, width, heads int, least float64) (all []Layer) {
	for i := 0; t.Has(fmt.Sprintf("layers.%d.qkv.weight", i)); i++ {
		at := fmt.Sprintf("layers.%d.", i)
		all = append(all, Layer{
			width: width, heads: heads, least: least,
			first: t.Norm(at+"first", width), second: t.Norm(at+"second", width),
			qkv: t.Linear(at+"qkv", width, 3*width), out: t.Linear(at+"out", width, width),
			wide: t.Linear(at+"wide", width, 4*width), back: t.Linear(at+"back", 4*width, width),
		})
	}
	return all
}

func (l *Layer) attend(n Workers, x []float32) []float32 {
	rows := len(x) / l.width
	qkv := l.qkv.Apply(n, x, rows)
	memory, queries := NewMemory(l.width, l.heads, rows), make([]float32, rows*l.width)
	for r := range rows {
		row := qkv[r*3*l.width:]
		copy(queries[r*l.width:][:l.width], row)
		memory.Add(row[l.width:2*l.width], row[2*l.width:3*l.width])
	}
	return l.out.Apply(n, memory.Attend(n, queries, rows), rows)
}

func (l *Layer) feed(n Workers, x []float32) []float32 {
	rows := len(x) / l.width
	wide := l.wide.Apply(n, x, rows)
	Gelu(n, wide)
	return l.back.Apply(n, wide, rows)
}

// Before levels what goes into each half of the layer, as networks for
// pictures do; After levels what comes out, as those for sentences do.
func (l *Layer) Before(n Workers, x []float32) []float32 {
	Add(x, l.attend(n, l.first.ApplyLeast(x, l.least)))
	Add(x, l.feed(n, l.second.ApplyLeast(x, l.least)))
	return x
}

func (l *Layer) After(n Workers, x []float32) []float32 {
	Add(x, l.attend(n, x))
	x = l.first.ApplyLeast(x, l.least)
	Add(x, l.feed(n, x))
	return l.second.ApplyLeast(x, l.least)
}

// Square is a part of a picture, side places wide and high. See-through
// places are white.
func Square(img image.Image, part image.Rectangle, side int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, side, side))
	draw.Draw(out, out.Rect, image.White, image.Point{}, draw.Src)
	draw.CatmullRom.Scale(out, out.Rect, img, part, draw.Over, nil)
	return out
}

// Patches cuts a square into smaller ones, a row for each: its reds, then its
// greens and blues. middle and spread are what these values were in the
// pictures the network learned from.
func Patches(img *image.RGBA, patch int, middle, spread [3]float32) []float32 {
	across := img.Rect.Dx() / patch
	in := make([]float32, across*across*3*patch*patch)
	for i := range across * across {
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
	return in
}
