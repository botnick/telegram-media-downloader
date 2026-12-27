package ocr

import (
	"context"
	"io"

	"github.com/botnick/telegram-media-downloader/core-service/internal/frames"
)

// Shown is a line of text in a video, from when to when in milliseconds.
type Shown struct {
	Line
	Start, End int64
}

const mostShown = 2000

var pick = frames.Pick{Side: 1280, Every: 2, Most: 300}

// Video returns the lines of text that appear in a video, each once. seconds
// is its length, 0 if unknown. progress hears the second it is at.
func (e *Engine) Video(ctx context.Context, pack, ffmpeg, path string, seconds float64, progress func(second float64)) ([]Shown, error) {
	f, err := frames.Open(ctx, ffmpeg, path, seconds, pick)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var found []Shown
	known := map[string]int{} // folded text -> place in found
	var visible []int         // what the last frame showed
	var before []byte
	for {
		img, second, err := f.Next()
		if err == io.EOF {
			return found, nil
		}
		if err != nil {
			return nil, err
		}
		progress(second)
		at := int64(second * 1000)
		small := frames.Thumb(img)
		if before != nil && frames.Same(before, small) {
			for _, i := range visible {
				found[i].End = at
			}
			continue
		}
		before = small
		lines, _, _, err := e.Read(ctx, pack, img)
		if err != nil {
			return nil, err
		}
		var now []int
		for _, line := range lines {
			fold := Fold(line.Text)
			i, ok := known[fold]
			for _, k := range visible {
				if !ok && agree(Fold(found[k].Text), fold) {
					i, ok = k, true
				}
			}
			if !ok {
				if len(found) == mostShown {
					return found, nil
				}
				i = len(found)
				found = append(found, Shown{Line: line, Start: at})
			}
			known[fold] = i
			if line.Sure > found[i].Sure {
				found[i].Line = line
			}
			found[i].End = at
			now = append(now, i)
		}
		visible = now
	}
}

// agree says whether two readings are of the same text: most letters agree.
func agree(a, b string) bool {
	x, y := []rune(a), []rune(b)
	longer := max(len(x), len(y))
	if longer > 200 || 4*min(len(x), len(y)) < 3*longer {
		return a == b
	}
	row := make([]int, len(y)+1)
	for i := range row {
		row[i] = i
	}
	for i, c := range x {
		left, corner := i+1, row[0]
		row[0] = i + 1
		for k, d := range y {
			cost := corner
			if c != d {
				cost++
			}
			corner = row[k+1]
			left = min(cost, left+1, corner+1)
			row[k+1] = left
		}
	}
	return 4*row[len(y)] <= longer
}
