package looks

import (
	"math"
	"runtime"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
)

const (
	// VideoFrames is how many moments of a video are fingerprinted.
	VideoFrames = 6

	// Several frames have to agree, so each may differ by this much more.
	frameSlack = 16
)

// Limit is how different two pictures may be.
type Limit struct{ bits, tint int }

// Measured on 398 photos: copies made smaller, recompressed, brightened or
// marked with a channel name differ in up to 32 bits and keep their colours
// to 2 steps; bigger marks and small crops differ in up to 60 bits. The
// closest two different photos were 86 bits apart. The same drawing in other
// colours is only Near.
var (
	Same = Limit{32, 10}
	Near = Limit{60, 255}
)

func (l Limit) alike(p, q Print) bool { return p.Apart(q) <= l.bits && p.Tint(q) <= l.tint }

// Item is one file to compare.
type Item struct {
	ID            int64
	Video         bool
	Prints        []Print // one for a picture, VideoFrames for a video
	Width, Height int
	DurationMs    int64
	Size          int64
}

// Group puts files that show the same thing together, the best one first:
// most pixels, then most bytes, then the oldest. Every file is compared with
// the best one itself, so a chain of small differences cannot join two files
// that do not look alike. apart holds pairs a person told apart, lower ID
// first.
func Group(items []Item, limit Limit, apart map[[2]int64]bool) [][]Item {
	order := make([]Item, 0, len(items))
	for _, it := range items {
		if len(it.Prints) > 0 {
			order = append(order, it)
		}
	}
	sort.Slice(order, func(i, j int) bool {
		a, b := order[i], order[j]
		if pa, pb := a.Width*a.Height, b.Width*b.Height; pa != pb {
			return pa > pb
		}
		if a.Size != b.Size {
			return a.Size > b.Size
		}
		return a.ID < b.ID
	})
	found := matches(order, limit)
	taken := make([]bool, len(order))
	var groups [][]Item
	for i, best := range order {
		if taken[i] {
			continue
		}
		group := []Item{best}
		for _, j := range found[i] {
			it := order[j]
			if !taken[j] && !apart[[2]int64{min(best.ID, it.ID), max(best.ID, it.ID)}] {
				taken[j] = true
				group = append(group, it)
			}
		}
		if len(group) > 1 {
			groups = append(groups, group)
		}
	}
	return groups
}

// matches lists for every file the ones behind it that look alike.
func matches(order []Item, limit Limit) [][]int32 {
	photos, videos := newPhotoIndex(order), newVideoIndex(order)
	found := make([][]int32, len(order))
	var next atomic.Int64
	var wg sync.WaitGroup
	const step = 256
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for {
				to := int(next.Add(step))
				if to-step >= len(order) {
					return
				}
				for i := to - step; i < min(to, len(order)); i++ {
					see := func(j int32) {
						if alike(&order[i], &order[j], limit) {
							found[i] = append(found[i], j)
						}
					}
					if order[i].Video {
						videos.near(i, see)
					} else {
						photos.near(i, limit, see)
					}
					slices.Sort(found[i])
					found[i] = slices.Compact(found[i])
				}
			}
		})
	}
	wg.Wait()
	return found
}

func alike(a, b *Item, limit Limit) bool {
	if a.Width > 0 && a.Height > 0 && b.Width > 0 && b.Height > 0 {
		shape := float64(a.Width) * float64(b.Height) / (float64(a.Height) * float64(b.Width))
		if math.Abs(math.Log(shape)) > 0.06 {
			return false
		}
	}
	if !a.Video {
		return limit.alike(a.Prints[0], b.Prints[0])
	}
	if len(a.Prints) != len(b.Prints) {
		return false
	}
	// A frame may be blank in one or both; one that differs is forgiven, for
	// a copy whose frames sit a little earlier or later.
	same, different := 0, 0
	for i, p := range a.Prints {
		q := b.Prints[i]
		if p == (Print{}) || q == (Print{}) {
			if p != q {
				different++
			}
			continue
		}
		if (Limit{limit.bits + frameSlack, limit.tint}).alike(p, q) {
			same++
		} else {
			different++
		}
	}
	return same >= 3 && different <= 1
}

// parts of 16 bits in a Print.
const parts = 16

func (p *Print) part(i int) uint16 { return uint16(p[i/4] >> (16 * (i % 4))) }

// photoIndex finds the pictures close to another without comparing all pairs:
// it looks at those with one part the same or a single bit off. Prints 32 bits
// apart have such a part all but always, as they differ by two in each.
type photoIndex struct {
	prints []Print
	at     [parts][]int32 // positions ordered by that part's value
	start  [parts][]int32 // where each value begins in at
}

func newPhotoIndex(order []Item) *photoIndex {
	x := &photoIndex{prints: make([]Print, len(order))}
	for i, it := range order {
		if !it.Video {
			x.prints[i] = it.Prints[0]
		}
	}
	for part := range parts {
		start := make([]int32, 1<<16+1)
		for i, it := range order {
			if !it.Video {
				start[int(x.prints[i].part(part))+1]++
			}
		}
		for v := range 1 << 16 {
			start[v+1] += start[v]
		}
		at := make([]int32, start[1<<16])
		next := append([]int32(nil), start...)
		for i, it := range order {
			if !it.Video {
				v := x.prints[i].part(part)
				at[next[v]] = int32(i)
				next[v]++
			}
		}
		x.at[part], x.start[part] = at, start
	}
	return x
}

// near passes on the pictures behind i within limit, some more than once.
func (x *photoIndex) near(i int, limit Limit, see func(int32)) {
	own := x.prints[i]
	for part := range parts {
		value := own.part(part)
		for bit := range 17 {
			v := value
			if bit < 16 {
				v ^= 1 << bit
			}
			for _, j := range x.at[part][x.start[part][v]:x.start[part][int(v)+1]] {
				if int(j) > i && limit.alike(own, x.prints[j]) {
					see(j)
				}
			}
		}
	}
}

// videoIndex finds the videos that are as long as another. Copies keep the
// length to a few tenths of a second.
type videoIndex struct {
	list  []int
	order []Item
}

func newVideoIndex(order []Item) *videoIndex {
	x := &videoIndex{order: order}
	for i, it := range order {
		if it.Video {
			x.list = append(x.list, i)
		}
	}
	sort.SliceStable(x.list, func(a, b int) bool { return order[x.list[a]].DurationMs < order[x.list[b]].DurationMs })
	return x
}

func (x *videoIndex) near(i int, see func(int32)) {
	it := &x.order[i]
	slack := max(700, it.DurationMs/200)
	from := sort.Search(len(x.list), func(i int) bool { return x.order[x.list[i]].DurationMs >= it.DurationMs-slack })
	for _, j := range x.list[from:] {
		if x.order[j].DurationMs > it.DurationMs+slack {
			break
		}
		if j > i {
			see(int32(j))
		}
	}
}
