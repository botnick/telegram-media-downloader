package neural

//go:noescape
func float1NEON(n int, w, x, y *float32)

//go:noescape
func float4NEON(n int, w, x *float32, xs int, y *float32, ys int)

//go:noescape
func byte1NEON(n int, w *int8, scale, x, y *float32)

//go:noescape
func byte4NEON(n int, w *int8, scale, x *float32, xs int, y *float32, ys int)

//go:noescape
func eachNEON(n int, w, x *float32, xs int, y *float32)

func available() []kernels {
	return []kernels{{"neon", float1NEON, float4NEON, byte1NEON, byte4NEON, genericExps, eachNEON}, generic()}
}

func pick() kernels { return available()[0] }
