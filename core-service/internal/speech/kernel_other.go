//go:build !amd64 && !arm64

package speech

func pick() kernels { return generic() }

func available() []kernels { return []kernels{generic()} }
