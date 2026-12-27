// Package looks tells whether two pictures or videos show the same thing,
// whatever their size, format or compression.
package looks

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"math/bits"
	"sort"
	"sync"
)

// side of the grey square every picture is reduced to.
const side = 64

// Print is the fingerprint of one picture: a bit for each of its 256 coarsest
// patterns, set where the pattern is stronger than usual, then the average
// colour (Cb and Cr) of its four quarters.
type Print [5]uint64

// PrintSize is a stored Print in bytes.
const PrintSize = 40

var cosines = sync.OnceValue(func() *[16][side]float64 {
	var c [16][side]float64
	for k := range c {
		for n := range c[k] {
			c[k][n] = math.Cos(math.Pi / side * (float64(n) + 0.5) * float64(k))
		}
	}
	return &c
})

// FromYCbCr fingerprints side×side pixels given as three planes. It is false
// for a picture that is all but one shade: those would all match each other.
func FromYCbCr(planes []uint8) (Print, bool) {
	var p Print
	const n = side * side
	if len(planes) != 3*n {
		return p, false
	}
	pix := planes[:n]
	for i := range 8 {
		plane := planes[n*(1+i/4) : n*(2+i/4)]
		var sum int
		for y := range side / 2 {
			for x := range side / 2 {
				sum += int(plane[(y+i/2%2*side/2)*side+x+i%2*side/2])
			}
		}
		p[4] |= uint64(sum/(n/4)) << (8 * i)
	}
	var sum, squares float64
	for _, v := range pix {
		sum += float64(v)
		squares += float64(v) * float64(v)
	}
	mean := sum / float64(len(pix))
	if squares/float64(len(pix))-mean*mean < 16 {
		return Print{}, false
	}
	// The lowest 16×16 frequencies of a cosine transform.
	c := cosines()
	var rows [side][16]float64
	for y := range rows {
		line := pix[y*side : (y+1)*side]
		for k := range 16 {
			var s float64
			for x, v := range line {
				s += float64(v) * c[k][x]
			}
			rows[y][k] = s
		}
	}
	var freq [16][16]float64
	for v := range 16 {
		for u := range 16 {
			var s float64
			for y := range rows {
				s += rows[y][u] * c[v][y]
			}
			freq[v][u] = s
		}
	}
	values := make([]float64, 0, 256)
	for v := range freq {
		values = append(values, freq[v][:]...)
	}
	// The first value is the brightness and says nothing.
	sorted := append([]float64(nil), values[1:]...)
	sort.Float64s(sorted)
	median := sorted[len(sorted)/2]
	for i, value := range values[1:] {
		if value > median {
			p[(i+1)/64] |= 1 << ((i + 1) % 64)
		}
	}
	return p, true
}

// FromImage fingerprints a decoded picture.
func FromImage(img image.Image) (Print, bool) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 8 || h < 8 {
		return Print{}, false
	}
	planes := make([]uint8, 3*side*side)
	for y := range side {
		y0, y1 := y*h/side, max((y+1)*h/side, y*h/side+1)
		for x := range side {
			x0, x1 := x*w/side, max((x+1)*w/side, x*w/side+1)
			var red, green, blue, n uint32
			for py := y0; py < y1; py++ {
				for px := x0; px < x1; px++ {
					r, g, bl, a := img.At(b.Min.X+px, b.Min.Y+py).RGBA()
					// See-through parts are white, as a page shows them.
					white := 0xffff - a
					red, green, blue, n = red+(r+white)>>8, green+(g+white)>>8, blue+(bl+white)>>8, n+1
				}
			}
			i := y*side + x
			planes[i], planes[side*side+i], planes[2*side*side+i] = color.RGBToYCbCr(uint8(red/n), uint8(green/n), uint8(blue/n))
		}
	}
	return FromYCbCr(planes)
}

// Apart is how many of the bits differ.
func (p Print) Apart(q Print) int {
	return bits.OnesCount64(p[0]^q[0]) + bits.OnesCount64(p[1]^q[1]) + bits.OnesCount64(p[2]^q[2]) + bits.OnesCount64(p[3]^q[3])
}

// Tint is how far the colours of the quarter that differs most are apart.
func (p Print) Tint(q Print) int {
	most := 0
	for i := range 8 {
		d := int(uint8(p[4]>>(8*i))) - int(uint8(q[4]>>(8*i)))
		most = max(most, d, -d)
	}
	return most
}

// Append stores p behind b.
func (p Print) Append(b []byte) []byte {
	for _, v := range p {
		b = binary.LittleEndian.AppendUint64(b, v)
	}
	return b
}

// Prints reads what Append stored.
func Prints(b []byte) []Print {
	out := make([]Print, 0, len(b)/PrintSize)
	for ; len(b) >= PrintSize; b = b[PrintSize:] {
		var p Print
		for i := range p {
			p[i] = binary.LittleEndian.Uint64(b[i*8:])
		}
		out = append(out, p)
	}
	return out
}
