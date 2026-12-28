// Package graph runs small networks for pictures. A packer in tools writes each
// down as a list of steps, with its numbers beside it in a safetensors file.
package graph

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"sync"

	"github.com/botnick/telegram-media-downloader/core-service/internal/neural"
)

// Picture is a block of numbers: lines of places with their channels
// together.
type Picture = Grid[float32]

// A photo stays in bytes: it is much larger than what is computed of it.
type Grid[T uint8 | float32] struct {
	H, W, C int // height, width, channels
	V       []T
}

// Line is one line of places.
func (p *Grid[T]) Line(y int) []T { return p.V[y*p.W*p.C : (y+1)*p.W*p.C] }

// step is one computation of a net as a packer writes it
// down. Its result has the number of the step, counted from 1; 0 is the
// picture that goes in.
type step struct {
	Op       string  `json:"op"`
	In       []int   `json:"in"`
	Channels int     `json:"channels"`
	Size     [2]int  `json:"size"`
	Stride   [2]int  `json:"stride"`
	Pad      [4]int  `json:"pad"` // top, left, bottom, right
	By       float32 `json:"by"`
	Plus     float32 `json:"plus"`
	Least    float64 `json:"least"`
	Times    int     `json:"times"`
	Heads    int     `json:"heads"`
	Out      bool    `json:"out"` // a result RunAll hands out

	linear neural.Linear
	depth  *neural.Depth
	norm   neural.Norm
	slopes []float32
	free   []int // results nobody needs after this step
}

// Net is a network.
type Net struct {
	steps []step
	// kept is memory for the next run. Only for a net that has one run at a
	// time; nil otherwise.
	kept *spare
}

// ErrDamaged is that a file does not make sense.
var ErrDamaged = errors.New("the model file is damaged")

// New reads the net called name. channels is what the picture has.
func New(t *neural.Tensors, name string, channels int) (*Net, error) {
	n := &Net{}
	if json.Unmarshal([]byte(t.About[name]), &n.steps) != nil || len(n.steps) == 0 {
		return nil, ErrDamaged
	}
	wide := []int{channels} // channels of each result
	last := make([]int, len(n.steps)+1)
	for i := range n.steps {
		s := &n.steps[i]
		if len(s.In) == 0 {
			return nil, ErrDamaged
		}
		for _, from := range s.In {
			if from < 0 || from > i {
				return nil, ErrDamaged
			}
			last[from] = i
		}
		in, out := wide[s.In[0]], wide[s.In[0]]
		at := name + "." + strconv.Itoa(i+1)
		places := s.Size[0] * s.Size[1]
		switch s.Op {
		case "conv":
			if places < 1 || s.Stride[0] < 1 || s.Stride[1] < 1 || s.Channels < 1 {
				return nil, ErrDamaged
			}
			out = s.Channels
			s.linear = neural.Linear{Matrix: neural.NewMatrix(t.Numbers(at+".weight", out, s.Size[0], s.Size[1], in), places*in, out), Bias: t.Floats(at+".bias", out)}
		case "depth":
			if places < 1 || s.Stride[0] < 1 || s.Stride[1] < 1 || in < neural.Lanes {
				return nil, ErrDamaged
			}
			s.depth = neural.NewDepth(t.Floats(at+".weight", s.Size[0], s.Size[1], in), t.Floats(at+".bias", in), places, in)
		case "deconv":
			if s.Channels < 1 {
				return nil, ErrDamaged
			}
			out = s.Channels
			s.linear = neural.Linear{Matrix: neural.NewMatrix(t.Floats(at+".weight", 4*out, in), in, 4*out), Bias: t.Floats(at+".bias", 4*out)}
		case "norm":
			s.norm = neural.Norm{Weight: t.Floats(at+".weight", in), Bias: t.Floats(at+".bias", in)}
		case "attend":
			if s.Heads < 1 || in%(3*s.Heads) != 0 {
				return nil, ErrDamaged
			}
			out = in / 3
		case "join":
			out = 0
			for _, from := range s.In {
				out += wide[from]
			}
		case "add", "times":
			if len(s.In) != 2 || wide[s.In[1]] != in {
				return nil, ErrDamaged
			}
		case "average":
			if places < 1 {
				return nil, ErrDamaged
			}
		case "enlarge":
			if s.Times < 1 {
				return nil, ErrDamaged
			}
		case "prelu":
			s.slopes = t.Floats(at+".weight", in)
		case "pool", "relu", "gelu", "hardswish", "swish", "sigmoid", "gate", "scale", "mean", "max":
		default:
			return nil, ErrDamaged
		}
		if t.Err != nil {
			return nil, t.Err
		}
		wide = append(wide, out)
	}
	for from, i := range last[:len(last)-1] {
		if from > 0 && n.steps[from-1].Out {
			continue
		}
		n.steps[i].free = append(n.steps[i].free, from)
	}
	return n, nil
}

// Channels is how many the last step gives, 0 when it keeps those it gets.
func (n *Net) Channels() int { return n.steps[len(n.steps)-1].Channels }

// KeepRoom has the net keep its memory for the next run, for a net that has one
// run at a time.
func (n *Net) KeepRoom() { n.kept = &spare{} }

// spare holds memory that is free again.
type spare [][]float32

func (s *spare) take(size int) []float32 {
	best := -1
	for i, v := range *s {
		if cap(v) >= size && (best < 0 || cap(v) < cap((*s)[best])) {
			best = i
		}
	}
	if best < 0 {
		return make([]float32, size)
	}
	v := (*s)[best]
	(*s)[best] = (*s)[len(*s)-1]
	*s = (*s)[:len(*s)-1]
	return v[:size]
}

// mostKept is in numbers of four bytes.
const mostKept = 32 << 20

func (s spare) size() (total int) {
	for _, v := range s {
		total += cap(v)
	}
	return total
}

// Run computes the net for one picture, on up to workers processors. The
// input is overwritten.
func (n *Net) Run(workers neural.Workers, input *Picture) *Picture {
	made := n.compute(workers, input)
	return made[len(made)-1]
}

// RunAll is Run for a net with several results.
func (n *Net) RunAll(workers neural.Workers, input *Picture) (results []*Picture) {
	made := n.compute(workers, input)
	for i, s := range n.steps {
		if s.Out {
			results = append(results, made[i+1])
		}
	}
	return results
}

func (n *Net) compute(workers neural.Workers, input *Picture) []*Picture {
	made := make([]*Picture, len(n.steps)+1)
	made[0] = input
	var room spare
	if n.kept != nil {
		room, *n.kept = *n.kept, nil
	}
	for i := range n.steps {
		s := &n.steps[i]
		x := made[s.In[0]]
		last := false // x is nobody else's any more
		for _, f := range s.free {
			last = last || f == s.In[0]
		}
		var y *Picture
		fresh := func(h, w, c int) { y = &Picture{h, w, c, room.take(h * w * c)} }
		same := func() { // the result may take the place of x
			if y = x; !last {
				fresh(x.H, x.W, x.C)
				copy(y.V, x.V)
			}
		}
		switch s.Op {
		case "conv":
			fresh((x.H+s.Pad[0]+s.Pad[2]-s.Size[0])/s.Stride[0]+1, (x.W+s.Pad[1]+s.Pad[3]-s.Size[1])/s.Stride[1]+1, s.Channels)
			s.conv(workers, x, y)
		case "depth":
			fresh((x.H+s.Pad[0]+s.Pad[2]-s.Size[0])/s.Stride[0]+1, (x.W+s.Pad[1]+s.Pad[3]-s.Size[1])/s.Stride[1]+1, x.C)
			s.deep(workers, x, y)
		case "deconv":
			fresh(2*x.H, 2*x.W, s.Channels)
			s.deconv(workers, x, y)
		case "norm":
			y = &Picture{x.H, x.W, x.C, s.norm.ApplyLeast(x.V, s.Least)}
		case "attend":
			fresh(x.H, x.W, x.C/3)
			attend(x, y, s.Heads)
		case "join":
			c := 0
			for _, from := range s.In {
				c += made[from].C
			}
			fresh(x.H, x.W, c)
			at := 0
			for _, from := range s.In {
				p := made[from]
				for k := range x.H * x.W {
					copy(y.V[k*c+at:][:p.C], p.V[k*p.C:])
				}
				at += p.C
			}
		case "add":
			same()
			other := made[s.In[1]]
			workers.Each(y.H, func(r int) { neural.Add(y.Line(r), other.Line(r)) })
		case "times":
			same()
			gate := made[s.In[1]].V
			workers.Each(y.H, func(r int) {
				line := y.Line(r)
				for k := 0; k < len(line); k += len(gate) {
					part := line[k:][:len(gate)]
					for c, g := range gate {
						part[c] *= g
					}
				}
			})
		case "mean":
			fresh(1, 1, x.C)
			mean(x, y.V)
		case "average":
			fresh(x.H/s.Size[0], x.W/s.Size[1], x.C)
			average(x, y, s.Size)
		case "max":
			fresh(x.H, x.W, x.C)
			workers.Each(y.H, func(r int) {
				a, b, to := x.Line(r), x.Line(min(r+1, x.H-1)), y.Line(r)
				for k := range to {
					beside := min(k+x.C, (x.W-1)*x.C+k%x.C)
					to[k] = max(a[k], a[beside], b[k], b[beside])
				}
			})
		case "pool":
			fresh(x.H/2, x.W/2, x.C)
			workers.Each(y.H, func(r int) {
				a, b, to := x.Line(2*r), x.Line(2*r+1), y.Line(r)
				for k := range y.W {
					for c := range x.C {
						at := 2*k*x.C + c
						to[k*x.C+c] = max(a[at], a[at+x.C], b[at], b[at+x.C])
					}
				}
			})
		case "prelu":
			same()
			workers.Each(y.H, func(r int) {
				line := y.Line(r)
				for k := 0; k < len(line); k += len(s.slopes) {
					for c, v := range line[k:][:len(s.slopes)] {
						if v < 0 {
							line[k+c] = v * s.slopes[c]
						}
					}
				}
			})
		case "enlarge":
			fresh(x.H*s.Times, x.W*s.Times, x.C)
			workers.Each(y.H, func(r int) {
				from, to := x.Line(r/s.Times), y.Line(r)
				for k := range y.W {
					copy(to[k*x.C:][:x.C], from[k/s.Times*x.C:])
				}
			})
		default:
			same()
			workers.Each(y.H, func(r int) { s.curve(y.Line(r)) })
		}
		made[i+1] = y
		for _, f := range s.free {
			if p := made[f]; p != y && f > 0 {
				room = append(room, p.V)
			}
			made[f] = nil
		}
	}
	if n.kept != nil && room.size() < mostKept {
		*n.kept = room
	}
	return made
}

// rows are places under a filter, used again and again.
var rows = sync.Pool{New: func() any { return new([]float32) }}

func (s *step) conv(workers neural.Workers, x, y *Picture) {
	if s.Size == [2]int{1, 1} && s.Stride == [2]int{1, 1} {
		workers.Each(y.H, func(r int) { s.linear.Into(x.Line(r), x.W, y.Line(r)) })
		return
	}
	width := s.linear.In // all places under the filter, line by line
	across := s.Size[1] * x.C
	workers.Each(y.H, func(r int) {
		places := rows.Get().(*[]float32)
		defer rows.Put(places)
		*places = slices.Grow((*places)[:0], y.W*width)[:y.W*width]
		clear(*places)
		for ky := range s.Size[0] {
			from := r*s.Stride[0] - s.Pad[0] + ky
			if from < 0 || from >= x.H {
				continue
			}
			line := x.Line(from)
			for k := range y.W {
				left := (k*s.Stride[1] - s.Pad[1]) * x.C
				begin, end := max(left, 0), min(left+across, len(line))
				if begin < end {
					copy((*places)[k*width+ky*across+begin-left:], line[begin:end])
				}
			}
		}
		s.linear.Into(*places, y.W, y.Line(r))
	})
}

func (s *step) deep(workers neural.Workers, x, y *Picture) {
	across := s.Size[1] * x.C
	workers.Each(y.H, func(r int) {
		to, top := y.Line(r), r*s.Stride[0]-s.Pad[0]
		inside := top >= 0 && top+s.Size[0] <= x.H
		var edge []float32
		for k := range y.W {
			left := (k*s.Stride[1] - s.Pad[1]) * x.C
			if inside && left >= 0 && left+across <= x.W*x.C {
				s.depth.At(x.V[top*x.W*x.C+left:], s.Size[1], x.W*x.C, to[k*x.C:][:x.C])
				continue
			}
			if edge == nil {
				edge = make([]float32, s.Size[0]*across)
			}
			clear(edge)
			for ky := max(0, -top); ky < s.Size[0] && top+ky < x.H; ky++ {
				line := x.Line(top + ky)
				if begin, end := max(left, 0), min(left+across, len(line)); begin < end {
					copy(edge[ky*across+begin-left:], line[begin:end])
				}
			}
			s.depth.At(edge, s.Size[1], across, to[k*x.C:][:x.C])
		}
	})
}

// deconv makes four places of each.
func (s *step) deconv(workers neural.Workers, x, y *Picture) {
	workers.Each(x.H, func(r int) {
		four := make([]float32, x.W*4*y.C)
		s.linear.Into(x.Line(r), x.W, four)
		upper, lower := y.Line(2*r), y.Line(2*r+1)
		for k := range x.W {
			copy(upper[2*k*y.C:][:2*y.C], four[4*k*y.C:])
			copy(lower[2*k*y.C:][:2*y.C], four[(4*k+2)*y.C:])
		}
	})
}

func mean(x *Picture, to []float32) {
	sums := make([]float64, x.C)
	line := make([]float32, x.C) // enough digits for one line
	for r := range x.H {
		clear(line)
		for from := x.Line(r); len(from) > 0; from = from[x.C:] {
			for c, v := range from[:x.C] {
				line[c] += v
			}
		}
		for c, v := range line {
			sums[c] += float64(v)
		}
	}
	for c, v := range sums {
		to[c] = float32(v / float64(x.H*x.W))
	}
}

func average(x, y *Picture, size [2]int) {
	by := 1 / float32(size[0]*size[1])
	clear(y.V)
	for r := range y.H * size[0] {
		from, to := x.Line(r), y.Line(r/size[0])
		for k := range y.W * size[1] {
			neural.Add(to[k/size[1]*x.C:][:x.C], from[k*x.C:][:x.C])
		}
	}
	for i := range y.V {
		y.V[i] *= by
	}
}

// attend mixes the places by how well their queries and keys agree. Each
// place of x has its query, key and value side by side.
func attend(x, y *Picture, heads int) {
	d, rows := y.C, x.H*x.W
	width := d / heads
	// The shared code wants heads as wide as its panels.
	wide := neural.Panels(width) * neural.Lanes
	stretch := func(from, to []float32) {
		for h := range heads {
			copy(to[h*wide:], from[h*width:(h+1)*width])
		}
	}
	memory := neural.NewMemory(heads*wide, heads, rows)
	queries := make([]float32, rows*heads*wide)
	key, value := make([]float32, heads*wide), make([]float32, heads*wide)
	by := float32(math.Sqrt(float64(wide) / float64(width))) // it divides by the root of wide
	for r := range rows {
		row := x.V[r*3*d:][:3*d]
		stretch(row[:d], queries[r*heads*wide:])
		stretch(row[d:2*d], key)
		stretch(row[2*d:], value)
		memory.Add(key, value)
	}
	for i := range queries {
		queries[i] *= by
	}
	out := memory.Attend(1, queries, rows)
	for r := range rows {
		for h := range heads {
			copy(y.V[r*d+h*width:][:width], out[(r*heads+h)*wide:])
		}
	}
}

// gelus is the curve from -8 to 8, straight between 256 points for each 1.
var gelus = func() (points [16*256 + 2]float32) {
	for i := range points {
		x := float64(i)/256 - 8
		points[i] = float32(x / 2 * math.Erfc(-x/math.Sqrt2))
	}
	return points
}()

func (s *step) curve(line []float32) {
	switch s.Op {
	case "relu":
		for i, v := range line {
			line[i] = max(v, 0)
		}
	case "gelu":
		for i, v := range line {
			switch at := (v + 8) * 256; {
			case at >= 16*256:
			case at > 0:
				k := int(at)
				line[i] = gelus[k] + (at-float32(k))*(gelus[k+1]-gelus[k])
			default:
				line[i] = 0
			}
		}
	case "hardswish":
		for i, v := range line {
			line[i] = v * min(max(v/6+0.5, 0), 1)
		}
	case "swish":
		for i, v := range line {
			line[i] = v / (1 + neural.Exp(-v))
		}
	case "sigmoid":
		for i, v := range line {
			line[i] = 1 / (1 + neural.Exp(-v))
		}
	case "gate":
		for i, v := range line {
			line[i] = min(max(v*s.By+s.Plus, 0), 1)
		}
	case "scale":
		for i, v := range line {
			line[i] = v*s.By + s.Plus
		}
	}
}
