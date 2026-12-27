package looks

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strconv"
)

// ErrNoPicture means the file has nothing to compare: it cannot be read, or
// it is blank.
var ErrNoPicture = errors.New("no picture to compare")

// Video fingerprints VideoFrames moments spread over a video. A blank or
// unreadable frame gets an empty Print. run starts the command and waits.
func Video(ctx context.Context, ffmpeg, path string, durationMs int64, run func(*exec.Cmd) error) ([]Print, error) {
	prints := make([]Print, VideoFrames)
	usable := 0
	for i := range prints {
		at := float64(durationMs) / 1000 * (float64(i) + 0.5) / VideoFrames
		// One frame at a time: opening them all at once needs a decoder's
		// memory for each, too much for a small machine with 4K videos.
		cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-loglevel", "error", "-threads", "2",
			"-ss", strconv.FormatFloat(at, 'f', 3, 64), "-i", path, "-map", "0:v:0", "-frames:v", "1", "-an", "-sn",
			"-vf", "scale=64:64:flags=area,format=yuv444p", "-f", "rawvideo", "pipe:1")
		var out bytes.Buffer
		cmd.Stdout = &out
		err := run(cmd)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, exec.ErrNotFound) {
			return nil, err
		}
		if p, ok := FromYCbCr(out.Bytes()); ok {
			prints[i] = p
			usable++
		}
	}
	if usable < 3 {
		return nil, ErrNoPicture
	}
	return prints, nil
}
