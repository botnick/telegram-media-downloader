package speech

import (
	"math"
	"runtime"
	"sync"
	"sync/atomic"
)

// matrix is a weight matrix from in to out values, cut into panels of 16
// outputs. Its numbers are float32, or int8 with a scale for each output and
// each group of inputs.
type matrix struct {
	in, out int
	floats  []float32 // [panel][in][16]
	bytes   []int8    // [panel][in][16]
	scales  []float32 // [panel][group][16]
	group   int       // inputs that share a scale
}

func panels(n int) int { return (n + lanes - 1) / lanes }

// newMatrix takes one row of in weights for each output.
func newMatrix(rows []float32, in, out int) *matrix {
	m := &matrix{in: in, out: out, floats: make([]float32, panels(out)*in*lanes)}
	for o := range out {
		at := o/lanes*in*lanes + o%lanes
		for i, v := range rows[o*in : (o+1)*in] {
			m.floats[at+i*lanes] = v
		}
	}
	return m
}

func newByteMatrix(in, out, group int) *matrix {
	return &matrix{in: in, out: out, group: group, bytes: make([]int8, panels(out)*in*lanes), scales: make([]float32, panels(out)*((in+group-1)/group)*lanes)}
}

// row reads the weights of one output back.
func (m *matrix) row(o int, to []float32) {
	at := o/lanes*m.in*lanes + o%lanes
	if m.floats != nil {
		for i := range to {
			to[i] = m.floats[at+i*lanes]
		}
		return
	}
	scales := m.scales[o/lanes*((m.in+m.group-1)/m.group)*lanes+o%lanes:]
	for i := range to {
		to[i] = float32(m.bytes[at+i*lanes]) * scales[i/m.group*lanes]
	}
}

// With this many rows, turning a panel into float32 first pays.
const unpackFrom = 64

// times adds x·W to y for the outputs of panel p; y holds whole panels, ys
// apart. room is scratch of in*16 values.
func (m *matrix) times(p int, x []float32, rows int, y []float32, ys int, room []float32) {
	floats := m.floats
	if floats != nil {
		floats = floats[p*m.in*lanes:]
	}
	groups := 0
	if floats == nil {
		groups = (m.in + m.group - 1) / m.group
		if rows >= unpackFrom {
			m.unpack(p, room)
			floats = room
		}
	}
	for r := 0; r < rows; {
		four := rows-r >= 4
		if floats != nil {
			if four {
				kernel.float4(m.in, &floats[0], &x[r*m.in], m.in, &y[r*ys], ys)
			} else {
				kernel.float1(m.in, &floats[0], &x[r*m.in], &y[r*ys])
			}
		} else {
			w, scale := m.bytes[p*m.in*lanes:], m.scales[p*groups*lanes:]
			for g := range groups {
				from := g * m.group
				n := min(m.group, m.in-from)
				if four {
					kernel.byte4(n, &w[from*lanes], &scale[g*lanes], &x[r*m.in+from], m.in, &y[r*ys], ys)
				} else {
					kernel.byte1(n, &w[from*lanes], &scale[g*lanes], &x[r*m.in+from], &y[r*ys])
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

func (m *matrix) unpack(p int, to []float32) {
	groups := (m.in + m.group - 1) / m.group
	w, scale := m.bytes[p*m.in*lanes:(p+1)*m.in*lanes], m.scales[p*groups*lanes:]
	for i := range m.in {
		by := (*[lanes]float32)(scale[i/m.group*lanes:])
		from, into := (*[lanes]int8)(w[i*lanes:]), (*[lanes]float32)(to[i*lanes:])
		for c := range by {
			into[c] = float32(from[c]) * by[c]
		}
	}
}

type linear struct {
	*matrix
	bias []float32 // nil: none
}

// workers runs work on several processors; it leaves some to the rest of the
// app and of the machine.
type workers int

func newWorkers(threads int) workers {
	if threads > 0 {
		return workers(threads)
	}
	return workers(min(8, max(1, (runtime.GOMAXPROCS(0)+1)/2)))
}

func (n workers) each(count int, work func(i int)) {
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

// apply is x·W + b for rows of x.
func (l linear) apply(n workers, x []float32, rows int) []float32 {
	y := make([]float32, rows*l.out)
	if rows*l.in*l.out < 1<<18 {
		n = 1
	}
	n.each(panels(l.out), func(p int) {
		var room []float32
		if l.floats == nil && rows >= unpackFrom {
			room = make([]float32, l.in*lanes)
		}
		from := p * lanes
		width := min(lanes, l.out-from)
		if l.bias != nil {
			for r := range rows {
				copy(y[r*l.out+from:][:width], l.bias[from:])
			}
		}
		if width == lanes {
			l.times(p, x, rows, y[from:], l.out, room)
			return
		}
		part := make([]float32, rows*lanes)
		l.times(p, x, rows, part, lanes, room)
		for r := range rows {
			for c := range width {
				y[r*l.out+from+c] += part[r*lanes+c]
			}
		}
	})
	return y
}

type norm struct{ weight, bias []float32 }

func (l norm) apply(x []float32) []float32 {
	y, d := make([]float32, len(x)), len(l.weight)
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
		by, middle := float32(1/math.Sqrt(spread/float64(d)+1e-5)), float32(mean)
		for i, v := range row {
			out[i] = (v-middle)*by*l.weight[i] + l.bias[i]
		}
	}
	return y
}

func add(x, y []float32) {
	for i, v := range y {
		x[i] += v
	}
}

// exp is e^x to about seven digits (Cephes expf).
func exp(x float32) float32 {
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

// gelu with erf from Abramowitz and Stegun 7.1.26.
func gelu(n workers, x []float32) {
	const chunk = 1 << 14
	n.each((len(x)+chunk-1)/chunk, func(i int) {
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
			tail := ((((1.061405429*t-1.453152027)*t+1.421413741)*t-0.284496736)*t + 0.254829592) * t * exp(-a*a) // 1 - erf(a)
			if v < 0 {
				part[i] = 0.5 * v * tail
			} else {
				part[i] = v * (1 - 0.5*tail)
			}
		}
	})
}

// softmax over a row.
func softmax(x []float32) {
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
		x[8*eights+i] = exp(v - top)
		sum += x[8*eights+i]
	}
	by := 1 / sum
	for i := range x {
		x[i] *= by
	}
}

// memory holds the keys and values attention reads, packed for the kernels:
// for each head, keys as [panel of rows][head width][16] and values as
// [panel of the width][row][16].
type memory struct {
	d, heads, room, rows int
	keys, values         []float32
}

func newMemory(d, heads, rows int) *memory {
	room := panels(rows) * lanes
	return &memory{d: d, heads: heads, room: room, keys: make([]float32, room*d), values: make([]float32, room*d)}
}

// add packs one more row of keys and values.
func (m *memory) add(key, value []float32) {
	t, width := m.rows, m.d/m.heads
	for h := range m.heads {
		base := h * m.room * width
		at := base + t/lanes*lanes*width + t%lanes
		for i, v := range key[h*width : (h+1)*width] {
			m.keys[at+i*lanes] = v
		}
		for p := range width / lanes {
			copy(m.values[base+p*m.room*lanes+t*lanes:][:lanes], value[h*width+p*lanes:])
		}
	}
	m.rows++
}

// attend answers rows of queries from the memory.
func (m *memory) attend(n workers, queries []float32, rows int) []float32 {
	const block = 64
	out := make([]float32, rows*m.d)
	width := m.d / m.heads
	by := float32(1 / math.Sqrt(float64(width)))
	blocks := (rows + block - 1) / block
	if rows*m.rows*m.d < 1<<17 {
		n = 1
	}
	n.each(m.heads*blocks, func(job int) {
		h, r := job/blocks, job%blocks*block
		last := min(r+block, rows)
		base := h * m.room * width
		used := panels(m.rows)
		scores := make([]float32, 4*used*lanes)
		for r < last {
			count := 1
			if last-r >= 4 {
				count = 4
			}
			clear(scores)
			q, y := queries[r*m.d+h*width:], out[r*m.d+h*width:]
			for p := range used {
				keys := &m.keys[base+p*lanes*width]
				if count == 4 {
					kernel.float4(width, keys, &q[0], m.d, &scores[p*lanes], used*lanes)
				} else {
					kernel.float1(width, keys, &q[0], &scores[p*lanes])
				}
			}
			for i := range count {
				row := scores[i*used*lanes:][:m.rows]
				for t := range row {
					row[t] *= by
				}
				softmax(row)
			}
			for p := range width / lanes {
				values := &m.values[base+p*m.room*lanes]
				if count == 4 {
					kernel.float4(m.rows, values, &scores[0], used*lanes, &y[p*lanes], m.d)
				} else {
					kernel.float1(m.rows, values, &scores[0], &y[p*lanes])
				}
			}
			r += count
		}
	})
	return out
}
