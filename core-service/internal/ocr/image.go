package ocr

import (
	"image"
	"image/color"
	"math"

	"github.com/botnick/telegram-media-downloader/core-service/internal/graph"
	"github.com/botnick/telegram-media-downloader/core-service/internal/neural"
)

// mostPlaces keeps a photo under 75 MB of memory. What is larger loses
// nothing one could read.
const mostPlaces = 25e6

// smaller is a picture whose places are the mean of by times by others.
type smaller struct {
	image.Image
	by int
}

func (s smaller) Bounds() image.Rectangle {
	b := s.Image.Bounds()
	return image.Rect(0, 0, max(1, b.Dx()/s.by), max(1, b.Dy()/s.by))
}

func (s smaller) At(x, y int) color.Color {
	b := s.Image.Bounds()
	var r, g, bl, al, count uint32
	for py := b.Min.Y + y*s.by; py < min(b.Min.Y+(y+1)*s.by, b.Max.Y); py++ {
		for px := b.Min.X + x*s.by; px < min(b.Min.X+(x+1)*s.by, b.Max.X); px++ {
			cr, cg, cb, ca := s.Image.At(px, py).RGBA()
			r, g, bl, al, count = r+cr, g+cg, bl+cb, al+ca, count+1
		}
	}
	return color.RGBA64{uint16(r / count), uint16(g / count), uint16(bl / count), uint16(al / count)} // #nosec G115 -- means of 16 bits
}

// photo is an image as three bytes for each place, blue first: that is what
// the models learned from.
func photo(img image.Image) *graph.Grid[uint8] {
	b := img.Bounds()
	if places := float64(b.Dx()) * float64(b.Dy()); places > mostPlaces {
		img = smaller{img, int(math.Ceil(math.Sqrt(places / mostPlaces)))}
		b = img.Bounds()
	}
	p := &graph.Grid[uint8]{H: b.Dy(), W: b.Dx(), C: 3}
	p.V = make([]uint8, p.H*p.W*3)
	set := func(at int, r, g, b uint8) { p.V[at], p.V[at+1], p.V[at+2] = b, g, r }
	switch img := img.(type) {
	case *image.YCbCr:
		for y := range p.H {
			for x := range p.W {
				at, chroma := img.YOffset(b.Min.X+x, b.Min.Y+y), img.COffset(b.Min.X+x, b.Min.Y+y)
				red, green, blue := color.YCbCrToRGB(img.Y[at], img.Cb[chroma], img.Cr[chroma])
				set((y*p.W+x)*3, red, green, blue)
			}
		}
	case *image.RGBA: // what ffmpeg frames are made of; nothing see-through
		for y := range p.H {
			line := img.Pix[img.PixOffset(b.Min.X, b.Min.Y+y):]
			for x := range p.W {
				set((y*p.W+x)*3, line[4*x], line[4*x+1], line[4*x+2])
			}
		}
	default:
		for y := range p.H {
			for x := range p.W {
				red, green, blue, alpha := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
				white := 0xffff - alpha                                                                  // see-through pictures lie on white
				set((y*p.W+x)*3, uint8((red+white)>>8), uint8((green+white)>>8), uint8((blue+white)>>8)) // #nosec G115 -- 16 bits
			}
		}
	}
	return p
}

// resize gives p another size. Shrinking takes the mean of the area behind
// each place, enlarging the straight line between neighbours.
func resize[T uint8 | float32](workers neural.Workers, p *graph.Grid[T], h, w int) *graph.Picture {
	across, down := shares(p.W, w), shares(p.H, h)
	out := &graph.Picture{H: h, W: w, C: p.C, V: make([]float32, h*w*p.C)}
	workers.Each(h, func(y int) {
		sum := make([]float32, p.W*p.C)
		for _, s := range down[y] {
			for i, v := range p.Line(s.from) {
				sum[i] += float32(v) * s.part
			}
		}
		line := out.Line(y)
		for x, all := range across {
			to := line[x*p.C:][:p.C]
			for _, s := range all {
				for c, v := range sum[s.from*p.C:][:p.C] {
					to[c] += v * s.part
				}
			}
		}
	})
	return out
}

type share struct {
	from int
	part float32
}

func shares(from, to int) [][]share {
	out, by := make([][]share, to), float64(from)/float64(to)
	for i := range out {
		if by > 1 {
			begin, end := float64(i)*by, min(float64(i+1)*by, float64(from))
			for k := int(begin); float64(k) < end; k++ {
				out[i] = append(out[i], share{k, float32((min(end, float64(k+1)) - max(begin, float64(k))) / by)})
			}
			continue
		}
		at := (float64(i)+0.5)*by - 0.5
		low := math.Floor(at)
		first := min(max(int(low), 0), from-1)
		second := min(max(int(low)+1, 0), from-1)
		out[i] = []share{{first, float32(1 - (at - low))}, {second, float32(at - low)}}
	}
	return out
}

// cut takes a box out of the picture and lays it straight.
func cut(p *graph.Grid[uint8], b Box) *graph.Picture {
	length := func(i, k int) float64 { return math.Hypot(b[i].X-b[k].X, b[i].Y-b[k].Y) }
	w, h := max(2, int(max(length(0, 1), length(3, 2)))), max(2, int(max(length(0, 3), length(1, 2))))
	out := &graph.Picture{H: h, W: w, C: p.C, V: make([]float32, h*w*p.C)}
	for y := range h {
		line, down := out.Line(y), float64(y)/float64(h)
		for x := range w {
			across := float64(x) / float64(w)
			at := func(a, b, c, d float64) float64 {
				return (a*(1-across)+b*across)*(1-down) + (d*(1-across)+c*across)*down
			}
			px := min(max(at(b[0].X, b[1].X, b[2].X, b[3].X), 0), float64(p.W-1))
			py := min(max(at(b[0].Y, b[1].Y, b[2].Y, b[3].Y), 0), float64(p.H-1))
			x0, y0 := int(px), int(py)
			fx, fy := float32(px-float64(x0)), float32(py-float64(y0))
			x1 := min(x0+1, p.W-1)
			upper, lower := p.Line(y0), p.Line(min(y0+1, p.H-1))
			for c := range p.C {
				top := float32(upper[x0*p.C+c])*(1-fx) + float32(upper[x1*p.C+c])*fx
				bottom := float32(lower[x0*p.C+c])*(1-fx) + float32(lower[x1*p.C+c])*fx
				line[x*p.C+c] = top*(1-fy) + bottom*fy
			}
		}
	}
	return out
}

// turned lays a line that runs from the bottom to the top flat.
func turned(p *graph.Picture) *graph.Picture {
	out := &graph.Picture{H: p.W, W: p.H, C: p.C, V: make([]float32, len(p.V))}
	for y := range out.H {
		for x := range out.W {
			copy(out.V[(y*out.W+x)*p.C:][:p.C], p.V[(x*p.W+p.W-1-y)*p.C:])
		}
	}
	return out
}
