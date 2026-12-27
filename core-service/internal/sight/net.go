package sight

import (
	"fmt"

	"github.com/botnick/telegram-media-downloader/core-service/internal/neural"
)

// A picture and a sentence each go through a transformer that ends in one
// vector; the vectors are close when the sentence says what the picture shows.

const (
	width = 768 // of every row inside both networks
	heads = 12
	Size  = 512 // of the vectors that come out
)

type layer struct {
	first, second        neural.Norm
	qkv, out, wide, back neural.Linear
}

func layersOf(t *neural.Tensors, name string) (all []layer) {
	for i := 0; t.Has(fmt.Sprintf("%s%d.qkv.weight", name, i)); i++ {
		at := fmt.Sprintf("%s%d.", name, i)
		all = append(all, layer{
			first: t.Norm(at+"first", width), second: t.Norm(at+"second", width),
			qkv: t.Linear(at+"qkv", width, 3*width), out: t.Linear(at+"out", width, width),
			wide: t.Linear(at+"wide", width, 4*width), back: t.Linear(at+"back", 4*width, width),
		})
	}
	return all
}

func (l *layer) attend(n neural.Workers, x []float32) []float32 {
	rows := len(x) / width
	qkv := l.qkv.Apply(n, x, rows)
	memory, queries := neural.NewMemory(width, heads, rows), make([]float32, rows*width)
	for r := range rows {
		row := qkv[r*3*width:]
		copy(queries[r*width:][:width], row)
		memory.Add(row[width:2*width], row[2*width:3*width])
	}
	return l.out.Apply(n, memory.Attend(n, queries, rows), rows)
}

func (l *layer) feed(n neural.Workers, x []float32) []float32 {
	rows := len(x) / width
	wide := l.wide.Apply(n, x, rows)
	neural.Gelu(n, wide)
	return l.back.Apply(n, wide, rows)
}

// before is a layer that levels what goes into each half, as the picture
// network has them; after levels what comes out, as the sentence network does.
func (l *layer) before(n neural.Workers, x []float32) []float32 {
	neural.Add(x, l.attend(n, l.first.Apply(x)))
	neural.Add(x, l.feed(n, l.second.Apply(x)))
	return x
}

func (l *layer) after(n neural.Workers, x []float32) []float32 {
	neural.Add(x, l.attend(n, x))
	x = l.first.Apply(x)
	neural.Add(x, l.feed(n, x))
	return l.second.Apply(x)
}
