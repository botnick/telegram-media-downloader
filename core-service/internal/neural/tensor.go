package neural

import (
	"math"
	"runtime"
	"sync"
	"sync/atomic"
)

// Matrix is a weight Matrix from in to out values, cut into panels of 16
// outputs. Its numbers are float32, or int8 with a scale for each output and
// each group of inputs.
type Matrix struct {
	In, Out int
	Floats  []float32 // [panel][in][16]
	Bytes   []int8    // [panel][in][16]
	Scales  []float32 // [panel][group][16]
	Group   int       // inputs that share a scale
}

func Panels(n int) int { return (n + Lanes - 1) / Lanes }

// NewMatrix takes one row of in weights for each output.
func NewMatrix(rows []float32, in, out int) *Matrix {
	m := &Matrix{In: in, Out: out, Floats: make([]float32, Panels(out)*in*Lanes)}
	for o := range out {
		at := o/Lanes*in*Lanes + o%Lanes
		for i, v := range rows[o*in : (o+1)*in] {
			m.Floats[at+i*Lanes] = v
		}
	}
	return m
}

func NewByteMatrix(in, out, group int) *Matrix {
	return &Matrix{In: in, Out: out, Group: group, Bytes: make([]int8, Panels(out)*in*Lanes), Scales: make([]float32, Panels(out)*((in+group-1)/group)*Lanes)}
}

// Row reads the weights of one output back.
func (m *Matrix) Row(o int, to []float32) {
	at := o/Lanes*m.In*Lanes + o%Lanes
	if m.Floats != nil {
		for i := range to {
			to[i] = m.Floats[at+i*Lanes]
		}
		return
	}
	scales := m.Scales[o/Lanes*((m.In+m.Group-1)/m.Group)*Lanes+o%Lanes:]
	for i := range to {
		to[i] = float32(m.Bytes[at+i*Lanes]) * scales[i/m.Group*Lanes]
	}
}

// With this many rows, turning a panel into float32 first pays.
const unpackFrom = 64

// times adds x·W to y for the outputs of panel p; y holds whole panels, ys
// apart. room is scratch of in*16 values.
func (m *Matrix) times(p int, x []float32, rows int, y []float32, ys int, room []float32) {
	floats := m.Floats
	if floats != nil {
		floats = floats[p*m.In*Lanes:]
	}
	groups := 0
	if floats == nil {
		groups = (m.In + m.Group - 1) / m.Group
		if rows >= unpackFrom {
			m.unpack(p, room)
			floats = room
		}
	}
	for r := 0; r < rows; {
		four := rows-r >= 4
		if floats != nil {
			if four {
				kernel.float4(m.In, &floats[0], &x[r*m.In], m.In, &y[r*ys], ys)
			} else {
				kernel.float1(m.In, &floats[0], &x[r*m.In], &y[r*ys])
			}
		} else {
			w, scale := m.Bytes[p*m.In*Lanes:], m.Scales[p*groups*Lanes:]
			for g := range groups {
				from := g * m.Group
				n := min(m.Group, m.In-from)
				if four {
					kernel.byte4(n, &w[from*Lanes], &scale[g*Lanes], &x[r*m.In+from], m.In, &y[r*ys], ys)
				} else {
					kernel.byte1(n, &w[from*Lanes], &scale[g*Lanes], &x[r*m.In+from], &y[r*ys])
				}
			}
		}
		if four {
			r += 4
		} else {
			r++
		}
	}
}

func (m *Matrix) unpack(p int, to []float32) {
	groups := (m.In + m.Group - 1) / m.Group
	w, scale := m.Bytes[p*m.In*Lanes:(p+1)*m.In*Lanes], m.Scales[p*groups*Lanes:]
	for i := range m.In {
		by := (*[Lanes]float32)(scale[i/m.Group*Lanes:])
		from, into := (*[Lanes]int8)(w[i*Lanes:]), (*[Lanes]float32)(to[i*Lanes:])
		for c := range by {
			into[c] = float32(from[c]) * by[c]
		}
	}
}

type Linear struct {
	*Matrix
	Bias []float32 // nil: none
}

// Workers runs work on several processors; it leaves some to the rest of the
// app and of the machine.
type Workers int

func NewWorkers(threads int) Workers {
	if threads > 0 {
		return Workers(threads)
	}
	return Workers(min(8, max(1, (runtime.GOMAXPROCS(0)+1)/2)))
}

func (n Workers) Each(count int, work func(i int)) {
	if n <= 1 || count <= 1 {
		for i := range count {
			work(i)
		}
		return
	}
	var next atomic.Int64
	var wait sync.WaitGroup
	for range min(int(n), count) {
		wait.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= count {
					return
				}
				work(i)
			}
		})
	}
	wait.Wait()
}

// Apply is x·W + b for rows of x.
func (l Linear) Apply(n Workers, x []float32, rows int) []float32 {
	y := make([]float32, rows*l.Out)
	if rows*l.In*l.Out < 1<<18 {
		n = 1
	}
	n.Each(Panels(l.Out), func(p int) {
		var room []float32
		if l.Floats == nil && rows >= unpackFrom {
			room = make([]float32, l.In*Lanes)
		}
		from := p * Lanes
		width := min(Lanes, l.Out-from)
		if l.Bias != nil {
			for r := range rows {
				copy(y[r*l.Out+from:][:width], l.Bias[from:])
			}
		}
		if width == Lanes {
			l.times(p, x, rows, y[from:], l.Out, room)
			return
		}
		part := make([]float32, rows*Lanes)
		l.times(p, x, rows, part, Lanes, room)
		for r := range rows {
			for c := range width {
				y[r*l.Out+from+c] += part[r*Lanes+c]
			}
		}
	})
	return y
}

// Into is Apply on one processor, for a few rows at a time and into y.
func (l Linear) Into(x []float32, rows int, y []float32) {
	for r := range rows {
		if l.Bias != nil {
			copy(y[r*l.Out:][:l.Out], l.Bias)
		} else {
			clear(y[r*l.Out:][:l.Out])
		}
	}
	whole := l.Out / Lanes
	for p := range whole {
		l.times(p, x, rows, y[p*Lanes:], l.Out, nil)
	}
	if width := l.Out % Lanes; width > 0 {
		part := make([]float32, rows*Lanes)
		l.times(whole, x, rows, part, Lanes, nil)
		for r := range rows {
			Add(y[r*l.Out+whole*Lanes:], part[r*Lanes:][:width])
		}
	}
}

// Depth multiplies each channel by weights of its own: size places of the
// picture, all of its channels at each.
type Depth struct {
	Channels, Size int
	Bias           []float32
	weights        []float32 // [panel][place][16]; the last panel starts 16 before the end
}

// NewDepth takes the channels of each place. There are at least 16.
func NewDepth(weights, bias []float32, size, channels int) *Depth {
	d := &Depth{Channels: channels, Size: size, Bias: bias, weights: make([]float32, 0, Panels(channels)*size*Lanes)}
	for p := range Panels(channels) {
		for i := range size {
			d.weights = append(d.weights, weights[i*channels+d.from(p):][:Lanes]...)
		}
	}
	return d
}

func (d *Depth) from(panel int) int { return min(panel*Lanes, d.Channels-Lanes) }

// At computes one place of the result. x starts at the first of the places,
// which come in lines of across, apart from line to line.
func (d *Depth) At(x []float32, across, apart int, y []float32) {
	for p := range Panels(d.Channels) {
		from := d.from(p)
		sum := y[from:][:Lanes]
		copy(sum, d.Bias[from:])
		w := d.weights[p*d.Size*Lanes:]
		for line := range d.Size / across {
			kernel.each(across, &w[line*across*Lanes], &x[line*apart+from], d.Channels, &sum[0])
		}
	}
}

type Norm struct{ Weight, Bias []float32 }

func (l Norm) Apply(x []float32) []float32 { return l.ApplyLeast(x, 1e-5) }

// ApplyLeast is Apply with least added to the spread.
func (l Norm) ApplyLeast(x []float32, least float64) []float32 {
	y, d := make([]float32, len(x)), len(l.Weight)
	for at := 0; at < len(x); at += d {
		row, out := x[at:at+d], y[at:at+d]
		mean, spread := 0.0, 0.0
		for _, v := range row {
			mean += float64(v)
		}
		mean /= float64(d)
		for _, v := range row {
			spread += (float64(v) - mean) * (float64(v) - mean)
		}
		by, middle := float32(1/math.Sqrt(spread/float64(d)+least)), float32(mean)
		for i, v := range row {
			out[i] = (v-middle)*by*l.Weight[i] + l.Bias[i]
		}
	}
	return y
}

func Add(x, y []float32) {
	for i, v := range y {
		x[i] += v
	}
}

// Exp is e^x to about seven digits (Cephes expf).
func Exp(x float32) float32 {
	if x < -87 {
		return 0
	}
	x = min(x, 88)
	z := x*1.44269504 + 0.5
	n := int32(z)
	if z < 0 {
		n--
	}
	k := float32(n)
	r := x - k*0.693359375 + k*2.12194440e-4
	p := ((((1.9875691500e-4*r+1.3981999507e-3)*r+8.3334519073e-3)*r+4.1665795894e-2)*r+1.6666665459e-1)*r + 5.0000001201e-1
	return (p*r*r + r + 1) * math.Float32frombits(uint32(n+127)<<23) // #nosec G115 -- -126 to 127
}

// Gelu with erf from Abramowitz and Stegun 7.1.26.
func Gelu(n Workers, x []float32) {
	const chunk = 1 << 14
	n.Each((len(x)+chunk-1)/chunk, func(i int) {
		part := x[i*chunk : min((i+1)*chunk, len(x))]
		for i, v := range part {
			if v > 6 {
				continue
			}
			if v < -6 {
				part[i] = 0
				continue
			}
			a := max(v, -v) * 0.70710678
			t := 1 / (1 + 0.3275911*a)
			tail := ((((1.061405429*t-1.453152027)*t+1.421413741)*t-0.284496736)*t + 0.254829592) * t * Exp(-a*a) // 1 - erf(a)
			if v < 0 {
				part[i] = 0.5 * v * tail
			} else {
				part[i] = v * (1 - 0.5*tail)
			}
		}
	})
}

// Softmax over a row.
func Softmax(x []float32) {
	top := x[0]
	for _, v := range x {
		top = max(top, v)
	}
	eights := len(x) / 8
	sum := float32(0)
	if eights > 0 {
		sum = kernel.exps(eights, &x[0], top)
	}
	for i, v := range x[8*eights:] {
		x[8*eights+i] = Exp(v - top)
		sum += x[8*eights+i]
	}
	by := 1 / sum
	for i := range x {
		x[i] *= by
	}
}

// Memory holds the keys and values attention reads, packed for the kernels:
// for each head, keys as [panel of rows][head width][16] and values as
// [panel of the width][row][16].
type Memory struct {
	d, heads, room, rows int
	keys, values         []float32
}

func NewMemory(d, heads, rows int) *Memory {
	room := Panels(rows) * Lanes
	return &Memory{d: d, heads: heads, room: room, keys: make([]float32, room*d), values: make([]float32, room*d)}
}

// Add packs one more row of keys and values.
func (m *Memory) Add(key, value []float32) {
	t, width := m.rows, m.d/m.heads
	for h := range m.heads {
		base := h * m.room * width
		at := base + t/Lanes*Lanes*width + t%Lanes
		for i, v := range key[h*width : (h+1)*width] {
			m.keys[at+i*Lanes] = v
		}
		for p := range width / Lanes {
			copy(m.values[base+p*m.room*Lanes+t*Lanes:][:Lanes], value[h*width+p*Lanes:])
		}
	}
	m.rows++
}

// Attend answers rows of queries from the memory.
func (m *Memory) Attend(n Workers, queries []float32, rows int) []float32 {
	const block = 64
	out := make([]float32, rows*m.d)
	width := m.d / m.heads
	by := float32(1 / math.Sqrt(float64(width)))
	blocks := (rows + block - 1) / block
	if rows*m.rows*m.d < 1<<17 {
		n = 1
	}
	n.Each(m.heads*blocks, func(job int) {
		h, r := job/blocks, job%blocks*block
		last := min(r+block, rows)
		base := h * m.room * width
		used := Panels(m.rows)
		scores := make([]float32, 4*used*Lanes)
		for r < last {
			count := 1
			if last-r >= 4 {
				count = 4
			}
			clear(scores)
			q, y := queries[r*m.d+h*width:], out[r*m.d+h*width:]
			for p := range used {
				keys := &m.keys[base+p*Lanes*width]
				if count == 4 {
					kernel.float4(width, keys, &q[0], m.d, &scores[p*Lanes], used*Lanes)
				} else {
					kernel.float1(width, keys, &q[0], &scores[p*Lanes])
				}
			}
			for i := range count {
				row := scores[i*used*Lanes:][:m.rows]
				for t := range row {
					row[t] *= by
				}
				Softmax(row)
			}
			for p := range width / Lanes {
				values := &m.values[base+p*m.room*Lanes]
				if count == 4 {
					kernel.float4(m.rows, values, &scores[0], used*Lanes, &y[p*Lanes], m.d)
				} else {
					kernel.float1(m.rows, values, &scores[0], &y[p*Lanes])
				}
			}
			r += count
		}
	})
	return out
}
