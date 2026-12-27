package neural

import (
	"math"
	"math/rand/v2"
	"testing"
)

// Every form this processor runs gives what plain Go gives.
func TestKernels(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	floats := func(n int) []float32 {
		out := make([]float32, n)
		for i := range out {
			out[i] = random.Float32()*2 - 1
		}
		return out
	}
	const xs, ys = 71, 19
	for _, k := range available() {
		t.Run(k.name, func(t *testing.T) {
			for _, n := range []int{0, 1, 7, 64} {
				w, scale, x := floats(n*Lanes+1), floats(Lanes), floats(4*xs)
				bytes := make([]int8, n*Lanes+1)
				for i := range bytes {
					bytes[i] = int8(random.IntN(255) - 127)
				}
				check := func(name string, run func(k kernels, y []float32)) {
					got := floats(4 * ys)
					want := append([]float32(nil), got...)
					run(k, got)
					run(generic(), want)
					for i := range got {
						if math.Abs(float64(got[i]-want[i])) > 1e-3 {
							t.Fatalf("%s, n=%d: value %d is %v, want %v", name, n, i, got[i], want[i])
						}
					}
				}
				check("exps", func(k kernels, y []float32) {
					for i := range y {
						y[i] = 40 * (y[i] - 1)
					}
					sum := k.exps(len(y)/8, &y[0], 0.5)
					y[len(y)-1] = sum
				})
				check("float1", func(k kernels, y []float32) { k.float1(n, &w[0], &x[0], &y[0]) })
				check("float4", func(k kernels, y []float32) { k.float4(n, &w[0], &x[0], xs, &y[0], ys) })
				far := floats(n*23 + Lanes)
				check("each", func(k kernels, y []float32) { k.each(n, &w[0], &far[0], 23, &y[0]) })
				check("byte1", func(k kernels, y []float32) { k.byte1(n, &bytes[0], &scale[0], &x[0], &y[0]) })
				check("byte4", func(k kernels, y []float32) { k.byte4(n, &bytes[0], &scale[0], &x[0], xs, &y[0], ys) })
			}
		})
	}
}

func BenchmarkKernels(b *testing.B) {
	const n = 768
	w, x, y, scale := make([]float32, n*Lanes), make([]float32, 4*n), make([]float32, 4*Lanes), make([]float32, Lanes)
	bytes := make([]int8, n*Lanes)
	for _, k := range available() {
		b.Run(k.name+"/float", func(b *testing.B) {
			b.SetBytes(4 * n * Lanes) // MB/s reads as millions of multiplications a second
			for b.Loop() {
				k.float4(n, &w[0], &x[0], n, &y[0], Lanes)
			}
		})
		b.Run(k.name+"/byte", func(b *testing.B) {
			b.SetBytes(4 * n * Lanes)
			for b.Loop() {
				k.byte4(n, &bytes[0], &scale[0], &x[0], n, &y[0], Lanes)
			}
		})
	}
}
