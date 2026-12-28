// Package faces finds the faces in a picture and turns each into numbers that
// are close for the same person, without a graphics card or a program of its
// own.
package faces

import (
	_ "embed"
	"image"
	"math"
	"runtime/debug"
	"slices"
	"sync"

	"golang.org/x/image/draw"

	"github.com/botnick/telegram-media-downloader/core-service/internal/graph"
	"github.com/botnick/telegram-media-downloader/core-service/internal/neural"
)

const (
	// Model names what is built in.
	Model = "YuNet + SFace"
	// Size is how many numbers a face becomes.
	Size = 128
)

// Packed by tools/face-model/pack.py.
//
//go:embed model.safetensors
var packed []byte

// Face is where a face is, in places of the picture, and whose it may be.
type Face struct {
	X, Y, W, H float64
	Score      float64 // how sure it is a face, 0 to 1
	Who        []float32

	points [5]point // eyes, nose and corners of the mouth
}

type point struct{ x, y float64 }

// Engine keeps its networks in memory while there is work.
type Engine struct {
	mu         sync.Mutex // guards the networks
	find, know *graph.Net
	one        sync.Mutex // picture at a time
}

func (e *Engine) load() (find, know *graph.Net, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.find == nil {
		t, err := neural.ParseTensors(packed)
		if err != nil {
			return nil, nil, err
		}
		if find, err = graph.New(t, "find", 3); err != nil {
			return nil, nil, err
		}
		if know, err = graph.New(t, "know", 3); err != nil {
			return nil, nil, err
		}
		find.KeepRoom()
		know.KeepRoom()
		e.find, e.know = find, know
	}
	return e.find, e.know, nil
}

// Rest frees the memory of the networks.
func (e *Engine) Rest() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.find != nil {
		e.find, e.know = nil, nil
		debug.FreeOSMemory()
	}
}

// The network knows faces of 10 to 300 places. Small ones are looked for in
// the larger of two copies of a picture, large ones in the smaller.
const (
	large, little = 1280, 320
	overlap       = 0.3 // two boxes of the same face share this much, at the least
)

// Look returns the faces it is at least that sure of, the surest first, whose
// shorter side has at least smallest places. threads is how many processor
// threads work on it; 0 leaves half free.
func (e *Engine) Look(img image.Image, sure, smallest float64, threads int) ([]Face, error) {
	find, know, err := e.load()
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	if b.Dx() < 1 || b.Dy() < 1 {
		return nil, nil
	}
	e.one.Lock()
	defer e.one.Unlock()
	workers := neural.NewWorkers(threads)
	var all []Face
	longest := max(b.Dx(), b.Dy())
	copied, by := shrunk(img, min(1, large/float64(longest)))
	all = append(all, detect(find, workers, copied, by, sure)...)
	if longest > little {
		tiny, by := shrunk(copied, by*little/float64(max(copied.Rect.Dx(), copied.Rect.Dy()))/by)
		all = append(all, detect(find, workers, tiny, by*float64(max(copied.Rect.Dx(), copied.Rect.Dy()))/float64(longest), sure)...)
	}
	all = slices.DeleteFunc(best(all), func(f Face) bool { return min(f.W, f.H) < smallest })
	for i := range all {
		all[i].Who = whose(know, workers, img, copied, by, all[i].points)
		all[i].X, all[i].Y = all[i].X+float64(b.Min.X), all[i].Y+float64(b.Min.Y)
	}
	return all, nil
}

// shrunk is a copy of a picture by times as large. See-through places are white.
func shrunk(img image.Image, by float64) (*image.RGBA, float64) {
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, max(1, int(math.Round(float64(b.Dx())*by))), max(1, int(math.Round(float64(b.Dy())*by)))))
	draw.Draw(out, out.Rect, image.White, image.Point{}, draw.Src)
	draw.BiLinear.Scale(out, out.Rect, img, b, draw.Over, nil)
	return out, by
}

// detect looks at a copy that is by times as large as the picture.
func detect(net *graph.Net, workers neural.Workers, img *image.RGBA, by, sure float64) (all []Face) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	in := &graph.Picture{H: (h + 31) / 32 * 32, W: (w + 31) / 32 * 32, C: 3}
	in.V = make([]float32, in.H*in.W*3)
	for y := range h {
		line, from := in.Line(y), img.Pix[y*img.Stride:]
		for x := range w { // blue comes first
			line[3*x], line[3*x+1], line[3*x+2] = float32(from[4*x+2]), float32(from[4*x+1]), float32(from[4*x])
		}
	}
	for level, m := range net.RunAll(workers, in) {
		step := float64(int(8) << level)
		for i := range m.H * m.W {
			v := m.V[i*m.C:][:16] // face, thing, box, points
			score := math.Sqrt(sigmoid(v[0]) * sigmoid(v[1]))
			if score < sure {
				continue
			}
			x, y := float64(i%m.W), float64(i/m.W)
			f := Face{W: math.Exp(float64(v[4])) * step / by, H: math.Exp(float64(v[5])) * step / by, Score: score}
			f.X, f.Y = (x+float64(v[2]))*step/by-f.W/2, (y+float64(v[3]))*step/by-f.H/2
			for k := range f.points {
				f.points[k] = point{(x + float64(v[6+2*k])) * step / by, (y + float64(v[7+2*k])) * step / by}
			}
			all = append(all, f)
		}
	}
	return all
}

func sigmoid(v float32) float64 { return 1 / (1 + math.Exp(-float64(v))) }

// best leaves the surest box of each face.
func best(all []Face) (kept []Face) {
	slices.SortStableFunc(all, func(a, b Face) int {
		switch {
		case a.Score > b.Score:
			return -1
		case a.Score < b.Score:
			return 1
		}
		return 0
	})
	for _, f := range all {
		if !slices.ContainsFunc(kept, func(k Face) bool { return Shared(f.X, f.Y, f.W, f.H, k.X, k.Y, k.W, k.H) > overlap }) {
			kept = append(kept, f)
		}
	}
	return kept
}

// Shared is how much of two boxes together is in both, 0 to 1.
func Shared(ax, ay, aw, ah, bx, by, bw, bh float64) float64 {
	both := max(0, min(ax+aw, bx+bw)-max(ax, bx)) * max(0, min(ay+ah, by+bh)-max(ay, by))
	if all := aw*ah + bw*bh - both; all > 0 {
		return both / all
	}
	return 0
}

// Where the points are in the pictures of faces the network learned from.
const known = 112

var places = [5]point{{38.2946, 51.6963}, {73.5318, 51.5014}, {56.0252, 71.7366}, {41.5493, 92.3655}, {70.7299, 92.2041}}

// whose turns the face upright and has the network look at it. It is taken
// from the picture itself, or from its smaller copy, by times as large, when
// that has enough of it.
func whose(net *graph.Net, workers neural.Workers, img image.Image, copied *image.RGBA, by float64, points [5]point) []float32 {
	a, b, dx, dy := align(points)
	offset := img.Bounds().Min
	at := func(x, y int) (r, g, b float32) {
		p := image.Pt(x, y).Add(offset)
		if !p.In(img.Bounds()) {
			return 0, 0, 0
		}
		cr, cg, cb, ca := img.At(p.X, p.Y).RGBA()
		white := 0xffff - ca
		return float32(cr+white) / 257, float32(cg+white) / 257, float32(cb+white) / 257
	}
	if scale := math.Hypot(a, b); scale*by >= 1 { // the copy is still finer than what is needed
		a, b, dx, dy = a*by, b*by, dx*by, dy*by
		at = func(x, y int) (r, g, b float32) {
			if !image.Pt(x, y).In(copied.Rect) {
				return 0, 0, 0
			}
			p := copied.Pix[y*copied.Stride+4*x:]
			return float32(p[0]), float32(p[1]), float32(p[2])
		}
	}
	// A place of the result may cover several: take the mean of as many.
	each := min(8, max(1, int(math.Round(math.Hypot(a, b)))))
	in := &graph.Picture{H: known, W: known, C: 3, V: make([]float32, known*known*3)}
	workers.Each(known, func(y int) {
		line := in.Line(y)
		for x := range known {
			var sum [3]float32
			for part := range each * each {
				u := float64(x) + (float64(part%each)+0.5)/float64(each) - 0.5
				v := float64(y) + (float64(part/each)+0.5)/float64(each) - 0.5
				px, py := a*u-b*v+dx, b*u+a*v+dy
				x0, y0 := math.Floor(px), math.Floor(py)
				fx, fy := float32(px-x0), float32(py-y0)
				for k, share := range [4]float32{(1 - fx) * (1 - fy), fx * (1 - fy), (1 - fx) * fy, fx * fy} {
					if share == 0 {
						continue
					}
					cr, cg, cb := at(int(x0)+k%2, int(y0)+k/2)
					sum[0], sum[1], sum[2] = sum[0]+share*cr, sum[1]+share*cg, sum[2]+share*cb
				}
			}
			for c := range sum {
				line[3*x+c] = sum[c] / float32(each*each)
			}
		}
	})
	who := slices.Clone(net.Run(workers, in).V)
	length := 0.0
	for _, v := range who {
		length += float64(v) * float64(v)
	}
	for i := range who {
		who[i] /= float32(math.Sqrt(max(length, 1e-12)))
	}
	return who
}

// align is the turn, scale and shift from the places of the known points to
// those of a face: x' = ax - by + dx, y' = bx + ay + dy. It is the way back from
// what best takes the face to the known places, as the network learned it; for
// a face seen from the side the two are not the same.
func align(points [5]point) (a, b, dx, dy float64) {
	var from, to point
	for i, p := range points {
		from.x, from.y = from.x+places[i].x/5, from.y+places[i].y/5
		to.x, to.y = to.x+p.x/5, to.y+p.y/5
	}
	size := 1e-9
	for i, p := range points {
		fx, fy, tx, ty := places[i].x-from.x, places[i].y-from.y, p.x-to.x, p.y-to.y
		a, b, size = a+fx*tx+fy*ty, b+fx*ty-fy*tx, size+tx*tx+ty*ty
	}
	back := max(1e-9, (a*a+b*b)/size) // the scale there, times the scale here
	a, b = a/back, b/back
	return a, b, to.x - a*from.x + b*from.y, to.y - b*from.x - a*from.y
}
