package speech

import "unsafe"

func offset(p *float32, n int) *float32 {
	return (*float32)(unsafe.Add(unsafe.Pointer(p), n*4)) // #nosec G103 -- callers stay inside their matrices
}

func genericFloat(n int, w, x, y *float32) {
	ws, xs, out := unsafe.Slice(w, n*lanes), unsafe.Slice(x, n), (*[lanes]float32)(unsafe.Pointer(y)) // #nosec G103 -- sizes as documented
	var sum [lanes]float32
	for i, v := range xs {
		row := (*[lanes]float32)(ws[i*lanes:])
		for c := range sum {
			sum[c] += v * row[c]
		}
	}
	for c := range sum {
		out[c] += sum[c]
	}
}

func genericByte(n int, w *int8, scale, x, y *float32) {
	ws, xs := unsafe.Slice(w, n*lanes), unsafe.Slice(x, n)                                    // #nosec G103 -- sizes as documented
	out, by := (*[lanes]float32)(unsafe.Pointer(y)), (*[lanes]float32)(unsafe.Pointer(scale)) // #nosec G103 -- sizes as documented
	var sum [lanes]float32
	for i, v := range xs {
		row := (*[lanes]int8)(ws[i*lanes:])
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
		values[i] = exp(v - top)
		sum += values[i]
	}
	return sum
}
