package ocr

import (
	"cmp"
	"math"
	"slices"

	"github.com/botnick/telegram-media-downloader/core-service/internal/graph"
	"github.com/botnick/telegram-media-downloader/core-service/internal/neural"
)

type Point struct{ X, Y float64 }

// Box is the corners of a line of text, from the upper left one clockwise.
type Box [4]Point

const (
	// What these leave out is as good as unreadable; more than this side
	// found no more text in 600 Thai pictures.
	findSide = 960
	marked   = 0.2 // how sure a place is part of a text
	sure     = 0.4 // and a whole line on the average
	grow     = 1.4 // the net marks the middle of a line only
	mostText = 1000
)

var (
	average3 = [3]float32{0.485, 0.456, 0.406}
	spread3  = [3]float32{0.229, 0.224, 0.225}
)

// A picture longer than this many times its width is looked at in windows
// twice as long as wide, or the letters of a long screenshot would vanish.
const tooLong = 3

func findAll(n *graph.Net, workers neural.Workers, p *graph.Grid[uint8]) []Box {
	short, long, down := p.W, p.H, true
	if p.W > p.H {
		short, long, down = p.H, p.W, false
	}
	if long <= tooLong*short {
		return find(n, workers, p)
	}
	var boxes []Box
	size, shared := 2*short, short/4 // of two windows
	for from := 0; ; from += size - shared {
		to := min(from+size, long)
		window := &graph.Grid[uint8]{H: to - from, W: p.W, C: p.C}
		if down {
			window.V = p.V[from*p.W*p.C : to*p.W*p.C]
		} else {
			window.H, window.W = p.H, to-from
			window.V = make([]uint8, 0, window.H*window.W*p.C)
			for y := range p.H {
				window.V = append(window.V, p.Line(y)[from*p.C:to*p.C]...)
			}
		}
		for _, b := range find(n, workers, window) {
			middle := (b[0].Y + b[2].Y) / 2
			if !down {
				middle = (b[0].X + b[2].X) / 2
			}
			// Each window answers for its own half of what two share.
			if from > 0 && middle < float64(shared)/2 || to < long && middle >= float64(size-(shared+1)/2) {
				continue
			}
			for i := range b {
				if down {
					b[i].Y += float64(from)
				} else {
					b[i].X += float64(from)
				}
			}
			boxes = append(boxes, b)
		}
		if to == long {
			return boxes
		}
	}
}

// find returns where the lines of text are.
func find(n *graph.Net, workers neural.Workers, p *graph.Grid[uint8]) []Box {
	by := min(1, findSide/float64(max(p.H, p.W)))
	side := func(v int) int { return max(32, int(math.Round(float64(v)*by/32))*32) }
	in := resize(workers, p, side(p.H), side(p.W))
	for i := range in.V {
		in.V[i] = (in.V[i]/255 - average3[i%3]) / spread3[i%3]
	}
	m := n.Run(workers, in)
	boxes := marks(m)
	for i := range boxes {
		for k := range boxes[i] {
			boxes[i][k].X *= float64(p.W) / float64(m.W)
			boxes[i][k].Y *= float64(p.H) / float64(m.H)
		}
	}
	return boxes
}

// marks finds the patches of the map and puts a box around each.
func marks(m *graph.Picture) []Box {
	var boxes []Box
	seen := make([]bool, len(m.V))
	var todo []int
	for start, v := range m.V {
		if v <= marked || seen[start] {
			continue
		}
		seen[start], todo = true, append(todo[:0], start)
		sum := 0.0
		for i := 0; i < len(todo); i++ {
			at := todo[i]
			sum += float64(m.V[at])
			y, x := at/m.W, at%m.W
			for ny := max(0, y-1); ny <= min(m.H-1, y+1); ny++ {
				for nx := max(0, x-1); nx <= min(m.W-1, x+1); nx++ {
					if k := ny*m.W + nx; !seen[k] && m.V[k] > marked {
						seen[k], todo = true, append(todo, k)
					}
				}
			}
		}
		if len(todo) < 4 || sum/float64(len(todo)) < sure {
			continue
		}
		if b, ok := around(todo, m.W); ok {
			if boxes = append(boxes, b); len(boxes) == mostText {
				break
			}
		}
	}
	return boxes
}

// around is the smallest box, turned any way, that holds the places, grown
// to the size of the letters.
func around(places []int, w int) (Box, bool) {
	// Only the ends of each line of the patch can be corners.
	ends := map[int][2]int{}
	for _, at := range places {
		y, x := at/w, at%w
		if e, ok := ends[y]; ok {
			ends[y] = [2]int{min(e[0], x), max(e[1], x)}
		} else {
			ends[y] = [2]int{x, x}
		}
	}
	points := make([]Point, 0, 2*len(ends))
	for y, e := range ends {
		points = append(points, Point{float64(e[0]), float64(y)}, Point{float64(e[1]), float64(y)})
	}
	h := hull(points)
	best, area := Box{}, math.Inf(1)
	var ux, uy, left, right, top, bottom float64
	for i := range h {
		a, b := h[i], h[(i+1)%len(h)]
		size := math.Hypot(b.X-a.X, b.Y-a.Y)
		if size == 0 {
			continue
		}
		dx, dy := (b.X-a.X)/size, (b.Y-a.Y)/size
		l, r, t, o := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
		for _, p := range h {
			along, beside := p.X*dx+p.Y*dy, p.Y*dx-p.X*dy
			l, r, t, o = min(l, along), max(r, along), min(t, beside), max(o, beside)
		}
		if v := (r - l) * (o - t); v < area {
			area, ux, uy, left, right, top, bottom = v, dx, dy, l, r, t, o
		}
	}
	long, high := right-left, bottom-top
	if math.IsInf(area, 1) || min(long, high) < 3 {
		return best, false
	}
	more := long * high * grow / (2 * (long + high))
	left, right, top, bottom = left-more, right+more, top-more, bottom+more
	at := func(along, beside float64) Point { return Point{along*ux - beside*uy, along*uy + beside*ux} }
	return upright([4]Point{at(left, top), at(right, top), at(right, bottom), at(left, bottom)}), true
}

// upright starts a box at its upper left corner.
func upright(b Box) Box {
	slices.SortFunc(b[:], func(p, q Point) int { return cmp.Or(cmp.Compare(p.X, q.X), cmp.Compare(p.Y, q.Y)) })
	if b[0].Y > b[1].Y {
		b[0], b[1] = b[1], b[0]
	}
	if b[2].Y > b[3].Y {
		b[2], b[3] = b[3], b[2]
	}
	return Box{b[0], b[2], b[3], b[1]}
}

// hull is the points a string around all of them would touch.
func hull(points []Point) []Point {
	slices.SortFunc(points, func(p, q Point) int { return cmp.Or(cmp.Compare(p.X, q.X), cmp.Compare(p.Y, q.Y)) })
	points = slices.Compact(points)
	if len(points) < 3 {
		return points
	}
	var out []Point
	half := func(from []Point) {
		start := len(out)
		for _, p := range from {
			for len(out) >= start+2 {
				a, b := out[len(out)-2], out[len(out)-1]
				if (b.X-a.X)*(p.Y-a.Y)-(b.Y-a.Y)*(p.X-a.X) > 0 {
					break
				}
				out = out[:len(out)-1]
			}
			out = append(out, p)
		}
		out = out[:len(out)-1] // the other half begins with it
	}
	half(points)
	slices.Reverse(points)
	half(points)
	return out
}
