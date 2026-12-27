package looks

import (
	"math/rand/v2"
	"testing"
)

func BenchmarkGroup300k(b *testing.B) {
	r := rand.New(rand.NewPCG(1, 2))
	var items []Item
	for i := range 270000 {
		p := Print{r.Uint64(), r.Uint64(), r.Uint64(), r.Uint64()}
		if i%50 == 1 {
			p = items[i-1].Prints[0]
			p[0] ^= 5
		}
		items = append(items, Item{ID: int64(i + 1), Prints: []Print{p}, Width: 100, Height: 100, Size: int64(i)})
	}
	for i := range 30000 {
		it := Item{ID: int64(300000 + i), Video: true, DurationMs: 5000 + r.Int64N(90000)}
		for range VideoFrames {
			it.Prints = append(it.Prints, Print{r.Uint64(), r.Uint64(), r.Uint64(), r.Uint64()})
		}
		items = append(items, it)
	}
	b.ResetTimer()
	for b.Loop() {
		b.ReportMetric(float64(len(Group(items, Near, nil))), "groups")
	}
}
