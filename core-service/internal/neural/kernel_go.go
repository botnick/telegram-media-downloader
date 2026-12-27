package neural

import "unsafe"

func offset(p *float32, n int) *float32 {
	return (*float32)(unsafe.Add(unsafe.Pointer(p), n*4)) // #nosec G103 -- callers stay inside their matrices
}

func genericFloat(n int, w, x, y *float32) {
	ws, xs, out := unsafe.Slice(w, n*Lanes), unsafe.Slice(x, n), (*[Lanes]float32)(unsafe.Pointer(y)) // #nosec G103 -- sizes as documented
	var sum [Lanes]float32
	for i, v := range xs {
		row := (*[Lanes]float32)(ws[i*Lanes:])
		for c := range sum {
			sum[c] += v * row[c]
		}
	}
	for c := range sum {
		out[c] += sum[c]
	}
}

func genericByte(n int, w *int8, scale, x, y *float32) {
	ws, xs := unsafe.Slice(w, n*Lanes), unsafe.Slice(x, n)                                    // #nosec G103 -- sizes as documented
	out, by := (*[Lanes]float32)(unsafe.Pointer(y)), (*[Lanes]float32)(unsafe.Pointer(scale)) // #nosec G103 -- sizes as documented
	var sum [Lanes]float32
	for i, v := range xs {
		row := (*[Lanes]int8)(ws[i*Lanes:])
		for c := range sum {
			sum[c] += v * float32(row[c])
		}
	}
	for c := range sum {
		out[c] += sum[c] * by[c]
	}
}

func genericExps(n int, x *float32, top float32) float32 {
	sum := float32(0)
	values := unsafe.Slice(x, 8*n) // #nosec G103 -- size as documented
	for i, v := range values {
		values[i] = Exp(v - top)
		sum += values[i]
	}
	return sum
}

func genericEach(n int, w, x *float32, xs int, y *float32) {
	out := (*[Lanes]float32)(unsafe.Pointer(y)) // #nosec G103 -- sizes as documented
	for i := range n {
		by, from := (*[Lanes]float32)(unsafe.Pointer(offset(w, i*Lanes))), (*[Lanes]float32)(unsafe.Pointer(offset(x, i*xs))) // #nosec G103 -- sizes as documented
		for c := range out {
			out[c] += from[c] * by[c]
		}
	}
}
