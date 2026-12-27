package neural

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

func randoms(n int) []float32 {
	random, out := rand.New(rand.NewPCG(3, uint64(n))), make([]float32, n)
	for i := range out {
		out[i] = random.Float32()*2 - 1
	}
	return out
}

func near(t *testing.T, what string, got, want []float32, by float64) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: %d values, want %d", what, len(got), len(want))
	}
	for i := range got {
		if !(math.Abs(float64(got[i]-want[i])) <= by) {
			t.Fatalf("%s: value %d is %v, want %v", what, i, got[i], want[i])
		}
	}
}

func TestLinear(t *testing.T) {
	const in, out = 64, 37 // the last panel is not full
	weights, bias := randoms(in*out), randoms(out)
	packed := NewByteMatrix(in, out, 32)
	exact := make([]float32, in*out)
	for o := range out {
		for i := range in {
			at := o/Lanes*in*Lanes + o%Lanes + i*Lanes
			packed.Bytes[at] = int8(math.Round(float64(weights[o*in+i]) * 127))
			packed.Scales[o/Lanes*2*Lanes+i/32*Lanes+o%Lanes] = 1.0 / 127
			exact[o*in+i] = float32(packed.Bytes[at]) / 127
		}
	}
	row := make([]float32, in)
	packed.Row(33, row)
	near(t, "row", row, exact[33*in:34*in], 1e-6)
	for _, rows := range []int{1, 6, unpackFrom + 1} {
		x := randoms(rows * in)
		for name, test := range map[string]struct {
			m       *Matrix
			weights []float32
		}{"float": {NewMatrix(weights, in, out), weights}, "byte": {packed, exact}} {
			want := make([]float32, rows*out)
			for r := range rows {
				for o := range out {
					want[r*out+o] = bias[o]
					for i := range in {
						want[r*out+o] += x[r*in+i] * test.weights[o*in+i]
					}
				}
			}
			near(t, name, Linear{test.m, bias}.Apply(4, x, rows), want, 1e-4)
		}
	}
}

func TestAttention(t *testing.T) {
	const d, heads, keys, queries = 64, 2, 21, 7
	k, v, q := randoms(keys*d), randoms(keys*d), randoms(queries*d)
	m := NewMemory(d, heads, 40)
	for r := range keys {
		m.Add(k[r*d:(r+1)*d], v[r*d:(r+1)*d])
	}
	want := make([]float32, queries*d)
	for r := range queries {
		for h := range heads {
			scores, sum := make([]float64, keys), 0.0
			for t := range scores {
				for i := h * 32; i < (h+1)*32; i++ {
					scores[t] += float64(q[r*d+i] * k[t*d+i])
				}
				scores[t] = math.Exp(scores[t] / math.Sqrt(32))
				sum += scores[t]
			}
			for t, s := range scores {
				for i := h * 32; i < (h+1)*32; i++ {
					want[r*d+i] += float32(s / sum * float64(v[t*d+i]))
				}
			}
		}
	}
	near(t, "attention", m.Attend(4, q, queries), want, 1e-4)
}

func TestCurves(t *testing.T) {
	x := []float32{-100, -20, -5, -1, -0.1, 0, 0.1, 1, 5, 20}
	want, got := make([]float32, len(x)), slices.Clone(x)
	for i, v := range x {
		if e := math.Exp(float64(v)); math.Abs(float64(Exp(v))/e-1) > 1e-5 && e > 1e-30 {
			t.Errorf("exp(%v) = %v, want %v", v, Exp(v), e)
		}
		want[i] = float32(float64(v) * 0.5 * math.Erfc(-float64(v)/math.Sqrt2))
	}
	Gelu(1, got)
	near(t, "gelu", got, want, 1e-5)
	y := randoms(21)
	Softmax(y)
	sum := float32(0)
	for _, v := range y {
		sum += v
	}
	near(t, "softmax", []float32{sum}, []float32{1}, 1e-5)
}
