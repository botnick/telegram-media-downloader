package ocr

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"sync"

	"github.com/botnick/telegram-media-downloader/core-service/internal/neural"
)

// picture is a block of numbers: lines of places with their channels
// together.
type picture = grid[float32]

// A photo stays in bytes: it is much larger than what is computed of it.
type grid[T uint8 | float32] struct {
	h, w, c int
	v       []T
}

func (p *grid[T]) line(y int) []T { return p.v[y*p.w*p.c : (y+1)*p.w*p.c] }

// step is one computation of a net as tools/text-model/pack.py writes it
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

	linear neural.Linear
	depth  *neural.Depth
	norm   neural.Norm
	free   []int // results nobody needs after this step
}

type net struct {
	steps []step
	// kept is memory for the next run. Only for a net that has one run at a
	// time; nil otherwise.
	kept *spare
}

var errDamaged = errors.New("the model file is damaged")

// newNet reads the net called name. channels is what the picture has.
func newNet(t *neural.Tensors, name string, channels int) (*net, error) {
	n := &net{}
	if json.Unmarshal([]byte(t.About[name]), &n.steps) != nil || len(n.steps) == 0 {
		return nil, errDamaged
	}
	wide := []int{channels} // channels of each result
	last := make([]int, len(n.steps)+1)
	for i := range n.steps {
		s := &n.steps[i]
		if len(s.In) == 0 {
			return nil, errDamaged
		}
		for _, from := range s.In {
			if from < 0 || from > i {
				return nil, errDamaged
			}
			last[from] = i
		}
		in, out := wide[s.In[0]], wide[s.In[0]]
		at := name + "." + strconv.Itoa(i+1)
		places := s.Size[0] * s.Size[1]
		switch s.Op {
		case "conv":
			if places < 1 || s.Stride[0] < 1 || s.Stride[1] < 1 || s.Channels < 1 {
				return nil, errDamaged
			}
			out = s.Channels
			s.linear = neural.Linear{Matrix: neural.NewMatrix(t.Floats(at+".weight", out, s.Size[0], s.Size[1], in), places*in, out), Bias: t.Floats(at+".bias", out)}
		case "depth":
			if places < 1 || s.Stride[0] < 1 || s.Stride[1] < 1 || in < neural.Lanes {
				return nil, errDamaged
			}
			s.depth = neural.NewDepth(t.Floats(at+".weight", s.Size[0], s.Size[1], in), t.Floats(at+".bias", in), places, in)
		case "deconv":
			if s.Channels < 1 {
				return nil, errDamaged
			}
			out = s.Channels
			s.linear = neural.Linear{Matrix: neural.NewMatrix(t.Floats(at+".weight", 4*out, in), in, 4*out), Bias: t.Floats(at+".bias", 4*out)}
		case "norm":
			s.norm = neural.Norm{Weight: t.Floats(at+".weight", in), Bias: t.Floats(at+".bias", in)}
		case "attend":
			if s.Heads < 1 || in%(3*s.Heads) != 0 {
				return nil, errDamaged
			}
			out = in / 3
		case "join":
			out = 0
			for _, from := range s.In {
				out += wide[from]
			}
		case "add", "times":
			if len(s.In) != 2 || wide[s.In[1]] != in {
				return nil, errDamaged
			}
		case "average":
			if places < 1 {
				return nil, errDamaged
			}
		case "enlarge":
			if s.Times < 1 {
				return nil, errDamaged
			}
		case "relu", "gelu", "hardswish", "swish", "sigmoid", "gate", "scale", "mean", "max":
		default:
			return nil, errDamaged
		}
		if t.Err != nil {
			return nil, t.Err
		}
		wide = append(wide, out)
	}
	for from, i := range last[:len(last)-1] {
		n.steps[i].free = append(n.steps[i].free, from)
	}
	return n, nil
}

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

// run computes the net for one picture, on up to workers processors. The
// input is overwritten.
func (n *net) run(workers neural.Workers, input *picture) *picture {
	made := make([]*picture, len(n.steps)+1)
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
		var y *picture
		fresh := func(h, w, c int) { y = &picture{h, w, c, room.take(h * w * c)} }
		same := func() { // the result may take the place of x
			if y = x; !last {
				fresh(x.h, x.w, x.c)
				copy(y.v, x.v)
			}
		}
		switch s.Op {
		case "conv":
			fresh((x.h+s.Pad[0]+s.Pad[2]-s.Size[0])/s.Stride[0]+1, (x.w+s.Pad[1]+s.Pad[3]-s.Size[1])/s.Stride[1]+1, s.Channels)
			s.conv(workers, x, y)
		case "depth":
			fresh((x.h+s.Pad[0]+s.Pad[2]-s.Size[0])/s.Stride[0]+1, (x.w+s.Pad[1]+s.Pad[3]-s.Size[1])/s.Stride[1]+1, x.c)
			s.deep(workers, x, y)
		case "deconv":
			fresh(2*x.h, 2*x.w, s.Channels)
			s.deconv(workers, x, y)
		case "norm":
			y = &picture{x.h, x.w, x.c, s.norm.ApplyLeast(x.v, s.Least)}
		case "attend":
			fresh(x.h, x.w, x.c/3)
			attend(x, y, s.Heads)
		case "join":
			c := 0
			for _, from := range s.In {
				c += made[from].c
			}
			fresh(x.h, x.w, c)
			at := 0
			for _, from := range s.In {
				p := made[from]
				for k := range x.h * x.w {
					copy(y.v[k*c+at:][:p.c], p.v[k*p.c:])
				}
				at += p.c
			}
		case "add":
			same()
			other := made[s.In[1]]
			workers.Each(y.h, func(r int) { neural.Add(y.line(r), other.line(r)) })
		case "times":
			same()
			gate := made[s.In[1]].v
			workers.Each(y.h, func(r int) {
				line := y.line(r)
				for k := 0; k < len(line); k += len(gate) {
					part := line[k:][:len(gate)]
					for c, g := range gate {
						part[c] *= g
					}
				}
			})
		case "mean":
			fresh(1, 1, x.c)
			mean(x, y.v)
		case "average":
			fresh(x.h/s.Size[0], x.w/s.Size[1], x.c)
			average(x, y, s.Size)
		case "max":
			fresh(x.h, x.w, x.c)
			workers.Each(y.h, func(r int) {
				a, b, to := x.line(r), x.line(min(r+1, x.h-1)), y.line(r)
				for k := range to {
					beside := min(k+x.c, (x.w-1)*x.c+k%x.c)
					to[k] = max(a[k], a[beside], b[k], b[beside])
				}
			})
		case "enlarge":
			fresh(x.h*s.Times, x.w*s.Times, x.c)
			workers.Each(y.h, func(r int) {
				from, to := x.line(r/s.Times), y.line(r)
				for k := range y.w {
					copy(to[k*x.c:][:x.c], from[k/s.Times*x.c:])
				}
			})
		default:
			same()
			workers.Each(y.h, func(r int) { s.curve(y.line(r)) })
		}
		made[i+1] = y
		for _, f := range s.free {
			if p := made[f]; p != y && f > 0 {
				room = append(room, p.v)
			}
			made[f] = nil
		}
	}
	if n.kept != nil && room.size() < mostKept {
		*n.kept = room
	}
	return made[len(made)-1]
}

// rows are places under a filter, used again and again.
var rows = sync.Pool{New: func() any { return new([]float32) }}

func (s *step) conv(workers neural.Workers, x, y *picture) {
	if s.Size == [2]int{1, 1} && s.Stride == [2]int{1, 1} {
		workers.Each(y.h, func(r int) { s.linear.Into(x.line(r), x.w, y.line(r)) })
		return
	}
	width := s.linear.In // all places under the filter, line by line
	across := s.Size[1] * x.c
	workers.Each(y.h, func(r int) {
		places := rows.Get().(*[]float32)
		defer rows.Put(places)
		*places = slices.Grow((*places)[:0], y.w*width)[:y.w*width]
		clear(*places)
		for ky := range s.Size[0] {
			from := r*s.Stride[0] - s.Pad[0] + ky
			if from < 0 || from >= x.h {
				continue
			}
			line := x.line(from)
			for k := range y.w {
				left := (k*s.Stride[1] - s.Pad[1]) * x.c
				begin, end := max(left, 0), min(left+across, len(line))
				if begin < end {
					copy((*places)[k*width+ky*across+begin-left:], line[begin:end])
				}
			}
		}
		s.linear.Into(*places, y.w, y.line(r))
	})
}

func (s *step) deep(workers neural.Workers, x, y *picture) {
	across := s.Size[1] * x.c
	workers.Each(y.h, func(r int) {
		to, top := y.line(r), r*s.Stride[0]-s.Pad[0]
		inside := top >= 0 && top+s.Size[0] <= x.h
		var edge []float32
		for k := range y.w {
			left := (k*s.Stride[1] - s.Pad[1]) * x.c
			if inside && left >= 0 && left+across <= x.w*x.c {
				s.depth.At(x.v[top*x.w*x.c+left:], s.Size[1], x.w*x.c, to[k*x.c:][:x.c])
				continue
			}
			if edge == nil {
				edge = make([]float32, s.Size[0]*across)
			}
			clear(edge)
			for ky := max(0, -top); ky < s.Size[0] && top+ky < x.h; ky++ {
				line := x.line(top + ky)
				if begin, end := max(left, 0), min(left+across, len(line)); begin < end {
					copy(edge[ky*across+begin-left:], line[begin:end])
				}
			}
			s.depth.At(edge, s.Size[1], across, to[k*x.c:][:x.c])
		}
	})
}

// deconv makes four places of each.
func (s *step) deconv(workers neural.Workers, x, y *picture) {
	workers.Each(x.h, func(r int) {
		four := make([]float32, x.w*4*y.c)
		s.linear.Into(x.line(r), x.w, four)
		upper, lower := y.line(2*r), y.line(2*r+1)
		for k := range x.w {
			copy(upper[2*k*y.c:][:2*y.c], four[4*k*y.c:])
			copy(lower[2*k*y.c:][:2*y.c], four[(4*k+2)*y.c:])
		}
	})
}

func mean(x *picture, to []float32) {
	sums := make([]float64, x.c)
	line := make([]float32, x.c) // enough digits for one line
	for r := range x.h {
		clear(line)
		for from := x.line(r); len(from) > 0; from = from[x.c:] {
			for c, v := range from[:x.c] {
				line[c] += v
			}
		}
		for c, v := range line {
			sums[c] += float64(v)
		}
	}
	for c, v := range sums {
		to[c] = float32(v / float64(x.h*x.w))
	}
}

func average(x, y *picture, size [2]int) {
	by := 1 / float32(size[0]*size[1])
	clear(y.v)
	for r := range y.h * size[0] {
		from, to := x.line(r), y.line(r/size[0])
		for k := range y.w * size[1] {
			neural.Add(to[k/size[1]*x.c:][:x.c], from[k*x.c:][:x.c])
		}
	}
	for i := range y.v {
		y.v[i] *= by
	}
}

// attend mixes the places by how well their queries and keys agree. Each
// place of x has its query, key and value side by side.
func attend(x, y *picture, heads int) {
	d, rows := y.c, x.h*x.w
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
		row := x.v[r*3*d:][:3*d]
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
			copy(y.v[r*d+h*width:][:width], out[(r*heads+h)*wide:])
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
