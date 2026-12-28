package nsfw

import (
	_ "embed"
	"errors"
	"image"
	"runtime/debug"
	"sync"

	"github.com/botnick/telegram-media-downloader/core-service/internal/neural"
)

// Model is the built-in one.
const Model = "Marqo/nsfw-image-detection-384"

// Packed by tools/nsfw-model/pack.py.
//
//go:embed model.safetensors
var packed []byte

const (
	width = 192 // of every row inside the network
	heads = 3
	least = 1e-6
	side  = 384 // of the square it looks at
	patch = 16
	rows  = (side/patch)*(side/patch) + 1
)

type network struct {
	patches, end  neural.Linear
	class, places []float32
	layers        []neural.Layer
	last          neural.Norm
}

// Eye is the built-in classifier. Its network is in memory while there is
// work.
type Eye struct {
	mu  sync.Mutex // guards net
	net *network
	one sync.Mutex // picture at a time
}

func (e *Eye) load() (*network, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.net != nil {
		return e.net, nil
	}
	t, err := neural.ParseTensors(packed)
	if err != nil {
		return nil, err
	}
	n := &network{
		patches: t.Linear("patches", 3*patch*patch, width), end: t.Linear("end", width, 2),
		class: t.Floats("class", width), places: t.Floats("places", rows, width),
		layers: neural.Layers(t, width, heads, least), last: t.Norm("last", width),
	}
	if t.Err == nil && len(n.layers) == 0 {
		t.Err = errors.New("the model file is damaged")
	}
	if t.Err == nil {
		e.net = n
	}
	return n, t.Err
}

// Rest frees the memory of the network.
func (e *Eye) Rest() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.net != nil {
		e.net = nil
		debug.FreeOSMemory()
	}
}

// Score is how likely a picture is for adults only, 0 to 1. threads is how
// many processor threads work on it; 0 leaves half free.
func (e *Eye) Score(img image.Image, threads int) (float64, error) {
	net, err := e.load()
	if err != nil {
		return 0, err
	}
	e.one.Lock()
	defer e.one.Unlock()
	most := float32(0)
	for _, part := range squares(img.Bounds()) {
		most = max(most, net.look(neural.NewWorkers(threads), neural.Square(img, part, side)))
	}
	return float64(most), nil
}

// squares are the parts of a picture the network looks at. A long one is
// looked at in up to three, so that its ends count, too.
func squares(b image.Rectangle) []image.Rectangle {
	short, long := min(b.Dx(), b.Dy()), max(b.Dx(), b.Dy())
	if short < 1 {
		return nil
	}
	count := 1
	if 5*long >= 6*short {
		count = min(3, (long+short-1)/short)
	}
	var all []image.Rectangle
	for i := range count {
		at := (long - short) / 2
		if count > 1 {
			at = (long - short) * i / (count - 1)
		}
		from := b.Min.Add(image.Pt(at, 0))
		if b.Dy() > b.Dx() {
			from = b.Min.Add(image.Pt(0, at))
		}
		all = append(all, image.Rectangle{Min: from, Max: from.Add(image.Pt(short, short))})
	}
	return all
}

func (net *network) look(n neural.Workers, img *image.RGBA) float32 {
	half := [3]float32{0.5, 0.5, 0.5}
	x := append(make([]float32, 0, rows*width), net.class...)
	x = append(x, net.patches.Apply(n, neural.Patches(img, patch, half, half), rows-1)...)
	neural.Add(x, net.places)
	for i := range net.layers {
		x = net.layers[i].Before(n, x)
	}
	answer := net.end.Apply(1, net.last.ApplyLeast(x[:width], least), 1)
	neural.Softmax(answer)
	return answer[0] // the other one is that it is for everybody
}
