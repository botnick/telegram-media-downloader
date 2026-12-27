package speech

import (
	"math"
	"math/cmplx"
	"sync"

	"github.com/botnick/telegram-media-downloader/core-service/internal/neural"
)

// Both models hear the same thing: windows of 25 ms every 10 ms, as the
// logarithm of the loudness in bands of pitch.

const (
	sampleRate = 16000
	window     = 400
	hop        = 160
	bins       = window/2 + 1
)

// bands are the filters: for each one the first bin it reads and its weights.
type band struct {
	from    int
	weights []float32
}

func newBands(filters []float32) []band {
	bands := make([]band, len(filters)/bins)
	for i := range bands {
		row := filters[i*bins : (i+1)*bins]
		from, to := 0, len(row)
		for from < to && row[from] == 0 {
			from++
		}
		for to > from && row[to-1] == 0 {
			to--
		}
		bands[i] = band{from, row[from:to]}
	}
	return bands
}

// slaneyBands are the usual filters (librosa's), n of them up to 8 kHz.
func slaneyBands(n int) []band {
	step := math.Log(6.4) / 27
	pitch := 15 + math.Log(8)/step
	points := make([]float64, n+2)
	for i := range points {
		m := pitch * float64(i) / float64(n+1)
		if points[i] = 200 * m / 3; m >= 15 {
			points[i] = 1000 * math.Exp(step*(m-15))
		}
	}
	filters := make([]float32, n*bins)
	for i := range n {
		low, middle, high := points[i], points[i+1], points[i+2]
		for b := range bins {
			f := float64(b) * sampleRate / window
			filters[i*bins+b] = float32(max(0, min((f-low)/(middle-low), (high-f)/(high-middle))) * 2 / (high - low))
		}
	}
	return newBands(filters)
}

// fft in place for 200 = 8·25 points, out of place in work.
type fourier struct {
	hann  [window]float64
	turns [window]complex128 // e^(-2πik/400)
}

var spectrum = sync.OnceValue(func() *fourier {
	f := &fourier{}
	for i := range f.hann {
		f.hann[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/window)
		f.turns[i] = cmplx.Rect(1, -2*math.Pi*float64(i)/window)
	}
	return f
})

// split is the transform of n values, step apart, of a series whose length
// divides 400.
func (f *fourier) split(in []complex128, step, n int, out []complex128) {
	turn := window / n
	if n == 25 {
		for k := range n {
			sum := complex(0, 0)
			for i := range n {
				sum += in[i*step] * f.turns[i*k%n*turn]
			}
			out[k] = sum
		}
		return
	}
	half := n / 2
	f.split(in, step*2, half, out[:half])
	f.split(in[step:], step*2, half, out[half:])
	for k := range half {
		a, b := out[k], out[half+k]*f.turns[k*turn]
		out[k], out[half+k] = a+b, a-b
	}
}

// power is |X|² of 400 samples under the window, read as 200 complex ones.
func (f *fourier) power(samples []float32, in, out []complex128, to *[bins]float32) {
	const half = window / 2
	for i := range half {
		in[i] = complex(float64(samples[2*i])*f.hann[2*i], float64(samples[2*i+1])*f.hann[2*i+1])
	}
	f.split(in, 1, half, out)
	for k := range bins {
		a, b := out[k%half], cmplx.Conj(out[(half-k)%half])
		even, odd := (a+b)/2, (a-b)/2*complex(0, -1)
		x := even + odd*f.turns[k%window]
		to[k] = float32(real(x)*real(x) + imag(x)*imag(x))
	}
}

// logMel gives frames rows of bands; the first frame is centred on the first
// sample, and the sound is mirrored before it and after its end.
func logMel(n neural.Workers, samples []float32, frames int, bands []band) []float32 {
	const pad = window / 2
	last := len(samples) - 1
	padded := make([]float32, len(samples)+window)
	copy(padded[pad:], samples)
	for i := range pad {
		padded[pad-1-i] = samples[min(i+1, last)]
		padded[pad+len(samples)+i] = samples[max(last-1-i, 0)]
	}
	f := spectrum()
	out := make([]float32, frames*len(bands))
	const block = 100
	n.Each((frames+block-1)/block, func(b int) {
		in, room := make([]complex128, pad), make([]complex128, pad)
		var power [bins]float32
		for t := b * block; t < min((b+1)*block, frames); t++ {
			f.power(padded[t*hop:t*hop+window], in, room, &power)
			for i, filter := range bands {
				sum := float32(0)
				for j, w := range filter.weights {
					sum += w * power[filter.from+j]
				}
				out[t*len(bands)+i] = float32(math.Log10(max(float64(sum), 1e-10)))
			}
		}
	})
	return out
}

// level brings rows into the range the models were trained on: nothing more
// than 80 dB below the loudest.
func level(rows []float32) {
	top := float32(math.Inf(-1))
	for _, v := range rows {
		top = max(top, v)
	}
	for i, v := range rows {
		rows[i] = (max(v, top-8) + 4) / 4
	}
}
