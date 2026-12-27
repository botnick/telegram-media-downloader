// Package neural is the maths the built-in models share: weights, layers and
// the few loops all their time goes into.
package neural

// Everything the models compute goes through one operation: rows of x times a
// panel of 16 weight columns, added to rows of y. The panel is either float32
// or int8 with a scale per column; the fast forms are in kernel_*.s. Pictures
// also need the same without the mixing: a weight for each value.

const Lanes = 16

// kernels work on one or four rows. x and y are the first of the rows, xs and
// ys the distance to the next one in float32s.
type kernels struct {
	name string
	// y[r][c] += Σ x[r][i]·w[i][c]
	float1 func(n int, w, x, y *float32)
	float4 func(n int, w, x *float32, xs int, y *float32, ys int)
	// y[r][c] += scale[c]·Σ x[r][i]·w[i][c]
	byte1 func(n int, w *int8, scale, x, y *float32)
	byte4 func(n int, w *int8, scale, x *float32, xs int, y *float32, ys int)
	// Turns 8·n values into e^(x-top), none of them over 1, and returns
	// their sum.
	exps func(n int, x *float32, top float32) float32
	// y[c] += Σ x[i·xs+c]·w[i][c]
	each func(n int, w, x *float32, xs int, y *float32)
}

var kernel = pick()

// fourTimes makes the form for four rows out of the one for one row.
func (k kernels) fourTimes() kernels {
	k.float4 = func(n int, w, x *float32, xs int, y *float32, ys int) {
		for r := range 4 {
			k.float1(n, w, offset(x, r*xs), offset(y, r*ys))
		}
	}
	k.byte4 = func(n int, w *int8, scale, x *float32, xs int, y *float32, ys int) {
		for r := range 4 {
			k.byte1(n, w, scale, offset(x, r*xs), offset(y, r*ys))
		}
	}
	return k
}

func generic() kernels {
	return kernels{name: "generic", float1: genericFloat, byte1: genericByte, exps: genericExps, each: genericEach}.fourTimes()
}
