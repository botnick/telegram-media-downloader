package ocr

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// Shown is a line of text in a video, from when to when in milliseconds.
type Shown struct {
	Line
	Start, End int64
}

const (
	frameSide  = 1280  // the longer side of a frame that is read
	frameEvery = 2.0   // seconds, at the least
	mostFrames = 300   // of one video, spread over all of it
	shortVideo = 600.0 // seconds; longer ones are read at key frames only
	mostShown  = 2000
)

var ErrNoPicture = errors.New("the file has no picture")

// Video returns the lines of text that appear in a video, each once. seconds
// is its length, 0 if unknown. progress hears the second it is at.
func (e *Engine) Video(ctx context.Context, pack, ffmpeg, path string, seconds float64, progress func(second float64)) ([]Shown, error) {
	f, err := openFrames(ctx, ffmpeg, path, seconds)
	if err != nil {
		return nil, err
	}
	defer f.close()
	var found []Shown
	known := map[string]int{} // folded text -> place in found
	var visible []int         // what the last frame showed
	var before []byte
	for {
		img, second, err := f.next()
		if err == io.EOF {
			return found, nil
		}
		if err != nil {
			return nil, err
		}
		progress(second)
		at := int64(second * 1000)
		small := thumb(img)
		if before != nil && same(before, small) {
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

// thumb is a frame as 32x32 grey places, to see whether anything changed.
func thumb(img *image.RGBA) []byte {
	out := make([]byte, 0, 32*32)
	w, h := img.Rect.Dx(), img.Rect.Dy()
	for y := range 32 {
		for x := range 32 {
			sum, count := 0, 0
			for py := y * h / 32; py < max((y+1)*h/32, y*h/32+1); py += 3 {
				for px := x * w / 32; px < max((x+1)*w/32, x*w/32+1); px += 3 {
					at := py*img.Stride + 4*px
					sum += 2*int(img.Pix[at]) + 5*int(img.Pix[at+1]) + int(img.Pix[at+2])
					count++
				}
			}
			out = append(out, byte(sum/count/8)) // #nosec G115 -- a mean of bytes
		}
	}
	return out
}

// same allows for the noise of compression, but not for a new line of text.
func same(a, b []byte) bool {
	changed := 0
	for i := range a {
		if d := int(a[i]) - int(b[i]); d > 8 || d < -8 {
			changed++
		}
	}
	return changed < 4
}

// frames runs ffmpeg and hands out the pictures it picks.
type frames struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	ctx    context.Context
	out    *bufio.Reader
	info   chan frameInfo
	last   *bytes.Buffer
	count  int
}

type frameInfo struct {
	second float64
	w, h   int
}

var frameLine = regexp.MustCompile(`pts_time:\s*(-?[0-9.]+).*\bs:([0-9]+)x([0-9]+)`)

func openFrames(ctx context.Context, ffmpeg, path string, seconds float64) (*frames, error) {
	every := max(frameEvery, seconds/mostFrames)
	var args []string
	args = append(args, "-hide_banner", "-nostdin", "-loglevel", "info", "-nostats", "-threads", "2")
	if seconds <= 0 || seconds > shortVideo {
		args = append(args, "-skip_frame", "nokey")
	}
	filter := fmt.Sprintf(`select=isnan(prev_selected_t)+gte(t-prev_selected_t\,%.2f),scale=w='if(gt(iw,ih),min(%d,iw),-2)':h='if(gt(iw,ih),-2,min(%d,ih))',format=rgba,showinfo=checksum=0,setpts=N/TB`, every, frameSide, frameSide)
	// A frame for each second of the output is one for one; older versions of
	// ffmpeg know no other way to say that.
	args = append(args, "-i", path, "-map", "0:V:0", "-an", "-sn", "-dn", "-vf", filter, "-r", "1", "-frames:v", strconv.Itoa(2*mostFrames), "-f", "rawvideo", "pipe:1")
	ctx, cancel := context.WithCancel(ctx)
	f := &frames{cancel: cancel, ctx: ctx, info: make(chan frameInfo, 4*mostFrames), last: &bytes.Buffer{}}
	f.cmd = exec.CommandContext(ctx, ffmpeg, args...) // #nosec G204 -- the operator's ffmpeg, a path as one argument
	out, err := f.cmd.StdoutPipe()
	if err == nil {
		var log io.ReadCloser
		if log, err = f.cmd.StderrPipe(); err == nil {
			if err = f.cmd.Start(); err == nil {
				f.out = bufio.NewReaderSize(out, 1<<16)
				go f.listen(log)
				return f, nil
			}
		}
	}
	cancel()
	return nil, err
}

// listen reads when each frame is and how big, which ffmpeg tells in its log.
func (f *frames) listen(log io.Reader) {
	lines := bufio.NewScanner(log)
	lines.Buffer(make([]byte, 1<<16), 1<<20)
	for lines.Scan() {
		m := frameLine.FindStringSubmatch(lines.Text())
		if m == nil {
			if f.last.Len() < 4000 {
				f.last.WriteString(lines.Text() + "\n")
			}
			continue
		}
		var i frameInfo
		i.second, _ = strconv.ParseFloat(m[1], 64)
		i.w, _ = strconv.Atoi(m[2])
		i.h, _ = strconv.Atoi(m[3])
		f.info <- i
	}
	_, _ = io.Copy(io.Discard, log)
	close(f.info)
}

func (f *frames) next() (*image.RGBA, float64, error) {
	i, ok := <-f.info
	if !ok {
		waited := f.cmd.Wait()
		if f.ctx.Err() != nil {
			return nil, 0, f.ctx.Err()
		}
		if waited == nil || f.count > 0 { // a damaged end leaves what came before
			return nil, 0, io.EOF
		}
		message := f.last.String()
		if strings.Contains(message, "matches no streams") || strings.Contains(message, "does not contain any stream") {
			return nil, 0, ErrNoPicture
		}
		all := strings.Split(strings.TrimSpace(message), "\n")
		return nil, 0, fmt.Errorf("ffmpeg: %s", strings.TrimSpace(all[len(all)-1]))
	}
	if i.w < 1 || i.h < 1 || i.w > 4*frameSide || i.h > 4*frameSide {
		return nil, 0, ErrNoPicture
	}
	img := image.NewRGBA(image.Rect(0, 0, i.w, i.h))
	if _, err := io.ReadFull(f.out, img.Pix); err != nil {
		if f.ctx.Err() != nil {
			return nil, 0, f.ctx.Err()
		}
		return nil, 0, io.EOF
	}
	f.count++
	return img, max(0, i.second), nil
}

// close stops ffmpeg if it still runs.
func (f *frames) close() {
	f.cancel()
	for range f.info { // ends when ffmpeg has
	}
	_ = f.cmd.Wait()
}
