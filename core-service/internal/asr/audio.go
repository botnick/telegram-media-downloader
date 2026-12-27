package asr

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

// SampleRate is what speech models work with; mono, 16 bit.
const SampleRate = 16000

const (
	// Parts end in a quiet moment, so that no word is cut in two.
	part      = 2 * time.Minute
	partSlack = 15 * time.Second
	// The same for engines that give no times.
	piece      = 20 * time.Second
	pieceSlack = 10 * time.Second

	quietWindow = SampleRate / 10
	// Below this nothing is spoken, and speech models invent text there.
	silencePeak = 100
)

// ErrNoAudio marks a file without a sound track.
var ErrNoAudio = errors.New("the file has no sound")

// Reader cuts the sound of a file into parts.
type Reader struct {
	ctx    context.Context
	cmd    *exec.Cmd
	cancel context.CancelFunc
	out    *bufio.Reader
	stderr *tail
	kept   []int16 // read already, belongs to the next part
	pos    int64   // samples handed out
	ended  bool
}

// Open starts ffmpeg on a file. Close must be called.
func Open(ctx context.Context, ffmpeg, path string) (*Reader, error) {
	ctx, cancel := context.WithCancel(ctx)
	r := &Reader{ctx: ctx, cancel: cancel, stderr: &tail{}}
	r.cmd = exec.CommandContext(ctx, ffmpeg, "-nostdin", "-hide_banner", "-loglevel", "error",
		"-i", path, "-map", "0:a:0", "-vn", "-sn", "-dn", "-ac", "1", "-ar", fmt.Sprint(SampleRate), "-f", "s16le", "pipe:1")
	r.cmd.Stderr = r.stderr
	r.cmd.WaitDelay = 10 * time.Second
	out, err := r.cmd.StdoutPipe()
	if err == nil {
		err = r.cmd.Start()
	}
	if err != nil {
		cancel()
		return nil, err
	}
	r.out = bufio.NewReaderSize(out, 1<<16)
	return r, nil
}

// Close stops ffmpeg if it still runs.
func (r *Reader) Close() {
	r.cancel()
	if !r.ended {
		_ = r.cmd.Wait()
	}
}

// Next returns the next part and where it starts in milliseconds; io.EOF
// after the last one.
func (r *Reader) Next() (samples []int16, start int64, err error) {
	size, slack := samplesIn(part), samplesIn(partSlack)
	samples, r.kept = r.kept, nil
	if err := r.fill(&samples, size); err != nil {
		return nil, 0, err
	}
	if len(samples) == 0 {
		return nil, 0, io.EOF
	}
	if len(samples) >= size {
		cut := quietest(samples[:size], size-slack)
		r.kept = append([]int16(nil), samples[cut:]...)
		samples = samples[:cut]
	}
	start = r.pos * 1000 / SampleRate
	r.pos += int64(len(samples))
	return samples, start, nil
}

func (r *Reader) fill(samples *[]int16, size int) error {
	buf := make([]byte, 1<<15)
	for !r.ended && len(*samples) < size {
		n, err := io.ReadFull(r.out, buf[:min(len(buf), 2*(size-len(*samples)))])
		for i := 0; i+1 < n; i += 2 {
			*samples = append(*samples, int16(binary.LittleEndian.Uint16(buf[i:])))
		}
		if err == nil {
			continue
		}
		r.ended = true
		waited := r.cmd.Wait()
		if r.ctx.Err() != nil {
			return r.ctx.Err()
		}
		if err != io.EOF && err != io.ErrUnexpectedEOF {
			return err
		}
		if waited == nil {
			return nil
		}
		message := r.stderr.String()
		if strings.Contains(message, "matches no streams") || strings.Contains(message, "does not contain any stream") {
			return ErrNoAudio
		}
		// A damaged end still leaves the text before it.
		if r.pos > 0 || len(*samples) > 0 {
			return nil
		}
		return fmt.Errorf("ffmpeg: %s", strings.TrimSpace(message))
	}
	return nil
}

func samplesIn(d time.Duration) int { return int(d.Seconds() * SampleRate) }

// quietest is the middle of the quietest moment at or after from.
func quietest(samples []int16, from int) int {
	best, cut := int64(-1), len(samples)
	for at := from; at+quietWindow <= len(samples); at += quietWindow {
		loud := loudness(samples[at : at+quietWindow])
		if best < 0 || loud <= best {
			best, cut = loud, at+quietWindow/2
		}
	}
	return cut
}

// Silent reports a part nobody speaks in.
func Silent(samples []int16) bool {
	for _, s := range samples {
		if s > silencePeak || s < -silencePeak {
			return false
		}
	}
	return true
}

func writeWAV(w io.Writer, samples []int16) error {
	size := uint32(len(samples) * 2) // #nosec G115 -- a part is minutes long
	header := []any{[]byte("RIFF"), size + 36, []byte("WAVEfmt "), uint32(16), uint16(1), uint16(1), uint32(SampleRate), uint32(SampleRate * 2), uint16(2), uint16(16), []byte("data"), size, samples}
	for _, field := range header {
		if err := binary.Write(w, binary.LittleEndian, field); err != nil {
			return err
		}
	}
	return nil
}

// ReadWAV reads the sound this package sends: 16 kHz, one channel, 16 bit, at
// most limit bytes of it. ok is false for everything else.
func ReadWAV(r io.Reader, limit int64) (samples []int16, ok bool) {
	var head [12]byte
	if _, err := io.ReadFull(r, head[:]); err != nil || string(head[:4]) != "RIFF" || string(head[8:]) != "WAVE" {
		return nil, false
	}
	for known := false; ; {
		var chunk [8]byte
		if _, err := io.ReadFull(r, chunk[:]); err != nil {
			return nil, false
		}
		size := int64(binary.LittleEndian.Uint32(chunk[4:]))
		switch string(chunk[:4]) {
		case "fmt ":
			format := make([]byte, 16)
			if size < 16 || size > 1024 {
				return nil, false
			}
			if _, err := io.ReadFull(r, format); err != nil {
				return nil, false
			}
			if binary.LittleEndian.Uint16(format) != 1 || binary.LittleEndian.Uint16(format[2:]) != 1 ||
				binary.LittleEndian.Uint32(format[4:]) != SampleRate || binary.LittleEndian.Uint16(format[14:]) != 16 {
				return nil, false
			}
			known, size = true, size-16
		case "data":
			if !known || size > limit {
				return nil, false
			}
			raw, err := io.ReadAll(io.LimitReader(r, size))
			if err != nil {
				return nil, false
			}
			samples = make([]int16, len(raw)/2)
			for i := range samples {
				samples[i] = int16(binary.LittleEndian.Uint16(raw[2*i:])) // #nosec G115 -- the same 16 bits
			}
			return samples, true
		}
		if _, err := io.CopyN(io.Discard, r, size+size%2); err != nil {
			return nil, false
		}
	}
}

// Parts cuts sound that is in memory the way Reader cuts a file.
func Parts(samples []int16) [][2]int {
	return Pieces(samples, samplesIn(part), samplesIn(partSlack))
}

// tail keeps the end of what ffmpeg complains about.
type tail struct{ buf bytes.Buffer }

func (t *tail) Write(p []byte) (int, error) {
	t.buf.Write(p)
	if extra := t.buf.Len() - 4096; extra > 0 {
		t.buf.Next(extra)
	}
	return len(p), nil
}

func (t *tail) String() string { return t.buf.String() }

// Pieces cuts sound at quiet moments into pieces of at most longest samples,
// as pairs of from and to.
func Pieces(samples []int16, longest, slack int) [][2]int {
	var out [][2]int
	for at := 0; at < len(samples); {
		end := len(samples)
		if end-at > longest {
			end = at + quietest(samples[at:at+longest], longest-slack)
		}
		out = append(out, [2]int{at, end})
		at = end
	}
	return out
}
