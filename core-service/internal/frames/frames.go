// Package frames has ffmpeg pick frames of a video to look at.
package frames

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

const shortVideo = 600.0 // seconds; longer ones are read at key frames only

var ErrNoPicture = errors.New("the file has no picture")

// Thumb is a frame as 32x32 grey places, to see whether anything changed.
func Thumb(img *image.RGBA) []byte {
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

// Same allows for the noise of compression, but not for a new line of text.
func Same(a, b []byte) bool {
	changed := 0
	for i := range a {
		if d := int(a[i]) - int(b[i]); d > 8 || d < -8 {
			changed++
		}
	}
	return changed < 4
}

// Frames runs ffmpeg and hands out the pictures it picks.
type Frames struct {
	side   int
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

// Pick says which frames of a video to look at.
type Pick struct {
	Side  int     // the longer side is made this small
	Every float64 // seconds between two, at the least
	Most  int     // of one video, spread over all of it
}

// Open starts ffmpeg on a video of that many seconds, 0 if unknown.
func Open(ctx context.Context, ffmpeg, path string, seconds float64, pick Pick) (*Frames, error) {
	every := max(pick.Every, seconds/float64(pick.Most))
	var args []string
	args = append(args, "-hide_banner", "-nostdin", "-loglevel", "info", "-nostats", "-threads", "2")
	if seconds <= 0 || seconds > shortVideo {
		args = append(args, "-skip_frame", "nokey")
	}
	filter := fmt.Sprintf(`select=isnan(prev_selected_t)+gte(t-prev_selected_t\,%.2f),scale=w='if(gt(iw,ih),min(%d,iw),-2)':h='if(gt(iw,ih),-2,min(%d,ih))',format=rgba,showinfo=checksum=0,setpts=N/TB`, every, pick.Side, pick.Side)
	// A frame for each second of the output is one for one; older versions of
	// ffmpeg know no other way to say that.
	args = append(args, "-i", path, "-map", "0:V:0", "-an", "-sn", "-dn", "-vf", filter, "-r", "1", "-frames:v", strconv.Itoa(2*pick.Most), "-f", "rawvideo", "pipe:1")
	ctx, cancel := context.WithCancel(ctx)
	f := &Frames{side: pick.Side, cancel: cancel, ctx: ctx, info: make(chan frameInfo, 4*pick.Most), last: &bytes.Buffer{}}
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
func (f *Frames) listen(log io.Reader) {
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

// Next is a frame and the second it is at, or io.EOF.
func (f *Frames) Next() (*image.RGBA, float64, error) {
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
	if i.w < 1 || i.h < 1 || i.w > 4*f.side || i.h > 4*f.side {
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

// Close stops ffmpeg if it still runs.
func (f *Frames) Close() {
	f.cancel()
	for range f.info { // ends when ffmpeg has
	}
	_ = f.cmd.Wait()
}
