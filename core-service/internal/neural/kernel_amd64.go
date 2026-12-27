package neural

import "golang.org/x/sys/cpu"

//go:noescape
func float1AVX2(n int, w, x, y *float32)

//go:noescape
func float4AVX2(n int, w, x *float32, xs int, y *float32, ys int)

//go:noescape
func byte1AVX2(n int, w *int8, scale, x, y *float32)

//go:noescape
func byte4AVX2(n int, w *int8, scale, x *float32, xs int, y *float32, ys int)

//go:noescape
func float1SSE(n int, w, x, y *float32)

//go:noescape
func byte1SSE(n int, w *int8, scale, x, y *float32)

//go:noescape
func expsAVX2(n int, x *float32, top float32) float32

//go:noescape
func expsSSE(n int, x *float32, top float32) float32

//go:noescape
func eachAVX2(n int, w, x *float32, xs int, y *float32)

//go:noescape
func eachSSE(n int, w, x *float32, xs int, y *float32)

// available lists what this processor can run, the fastest first.
func available() []kernels {
	var all []kernels
	if cpu.X86.HasAVX2 && cpu.X86.HasFMA {
		all = append(all, kernels{"avx2", float1AVX2, float4AVX2, byte1AVX2, byte4AVX2, expsAVX2, eachAVX2})
	}
	if cpu.X86.HasSSE41 { // small NAS processors have no AVX
		all = append(all, kernels{name: "sse4.1", float1: float1SSE, byte1: byte1SSE, exps: expsSSE, each: eachSSE}.fourTimes())
	}
	return append(all, generic())
}

func pick() kernels { return available()[0] }
