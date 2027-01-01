package app

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/seekbar"
)

// Copies of videos the browser cannot show (MPEG-4 Part 2, HEVC, 10-bit …):
// H.264 and AAC in an MP4 file, which every browser plays. A copy is made
// when a browser asks for it, one at a time, and kept until the room for
// copies is used up. The original is only read.

const (
	playableArea     = "playable"
	playableMaxBytes = int64(10) << 30
	playableSide     = 1920
	playableWaits    = 30 * time.Second // a waiting video nobody asks about any more is dropped
	playableProbeFor = 30 * time.Second
)

// What handlePlayable can answer.
const (
	playableReady   = "ready"
	playableWorking = "working"
	playableNo      = "no"
)

// Why there is no copy.
const (
	playableFine      = "fine"       // any browser should play the file as it is
	playableNoPicture = "no_picture" // sound only
	playableNoFFmpeg  = "no_ffmpeg"
	playableAway      = "away"
	playableNoRoom    = "no_room"
	playableFailed    = "failed"
)

type playableJob struct {
	id      int64
	first   bool // someone signed in asked
	percent float64
	asked   time.Time
	reason  string // why it ended without a copy
	ended   time.Time
}

type playableCopies struct {
	mu      sync.Mutex
	jobs    map[int64]*playableJob
	waiting []int64
	busy    bool  // a worker is running
	current int64 // what it copies now
}

func registerPlayableRoutes(mux *http.ServeMux, a *App) {
	mux.Handle("GET /api/playable/{id}", a.requireSession(http.HandlerFunc(a.handlePlayable)))
	mux.Handle("GET /api/playable/{id}/file", a.requireSession(http.HandlerFunc(a.handlePlayableFile)))
}

func (a *App) playableDir() string { return filepath.Join(a.dataDir, playableArea) }

func (a *App) playablePath(id int64) string {
	return filepath.Join(a.playableDir(), strconv.FormatInt(id, 10)+".mp4")
}

// GET /api/playable/{id} starts a copy if there is none and says how far it is.
func (a *App) handlePlayable(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid id")
		return
	}
	var stored sql.NullString
	if err := a.db.Reader.QueryRowContext(r.Context(), `SELECT file_path FROM downloads WHERE id=? AND file_type<>'photo'`, id).Scan(&stored); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeJSONError(w, http.StatusNotFound, "Download not found")
		} else {
			writeJSONError(w, http.StatusInternalServerError, "database query failed")
		}
		return
	}
	answer := a.askPlayable(id, stored.String, true)
	if answer["state"] == playableReady {
		answer["url"] = fmt.Sprintf("/api/playable/%d/file", id)
	}
	writeJSON(w, http.StatusOK, answer)
}

// askPlayable starts a copy if there is none and says how far it is. Someone
// signed in does not wait for the visitors of shared albums.
func (a *App) askPlayable(id int64, stored string, signedIn bool) map[string]any {
	if regularFile(a.playablePath(id)) {
		return map[string]any{"state": playableReady}
	}
	reason := ""
	switch {
	case a.resolveMedia(stored) == "":
		reason = playableAway
	case seekbar.FFmpegPath() == "" || seekbar.FFprobePath() == "":
		reason = playableNoFFmpeg
	}
	if reason != "" {
		return map[string]any{"state": playableNo, "reason": reason}
	}
	job, ahead := a.playable.ask(id, signedIn, a.startPlayable)
	if job.reason != "" {
		return map[string]any{"state": playableNo, "reason": job.reason}
	}
	return map[string]any{"state": playableWorking, "percent": int(job.percent), "ahead": ahead}
}

func (a *App) handlePlayableFile(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid id")
		return
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	a.servePlayable(w, r, id)
}

func (a *App) servePlayable(w http.ResponseWriter, r *http.Request, id int64) {
	path := a.playablePath(id)
	f, err := os.Open(path)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "Not found")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		writeJSONError(w, http.StatusNotFound, "Not found")
		return
	}
	// The copies used least recently make room for new ones. Once a day is
	// enough, and leaves the file's date alone while it is being watched.
	if time.Since(info.ModTime()) > 24*time.Hour {
		_ = os.Chtimes(path, time.Time{}, time.Now())
	}
	w.Header().Set("Content-Type", "video/mp4")
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// ask finds or adds the job of a video and says how many are before it. Those
// asked for by someone signed in come before the others.
func (p *playableCopies) ask(id int64, first bool, start func()) (playableJob, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	job := p.jobs[id]
	// An ended one can be tried again after a while: the disk may have room.
	if job != nil && !job.ended.IsZero() && now.Sub(job.ended) > time.Minute {
		job = nil
	}
	if job == nil {
		if p.jobs == nil {
			p.jobs = map[int64]*playableJob{}
		}
		for old, j := range p.jobs {
			if !j.ended.IsZero() && now.Sub(j.ended) > time.Minute {
				delete(p.jobs, old)
			}
		}
		job = &playableJob{id: id}
		p.jobs[id] = job
		p.waiting = append(p.waiting, id)
	}
	job.asked = now
	if first && !job.first {
		job.first = true
		if i := slices.Index(p.waiting, id); i >= 0 {
			p.waiting = slices.Delete(p.waiting, i, i+1)
			at := slices.IndexFunc(p.waiting, func(other int64) bool { return !p.jobs[other].first })
			if at < 0 {
				at = len(p.waiting)
			}
			p.waiting = slices.Insert(p.waiting, at, id)
		}
	}
	if !p.busy && len(p.waiting) > 0 {
		p.busy = true
		start()
	}
	ahead := slices.Index(p.waiting, id)
	if ahead >= 0 && p.current != 0 {
		ahead++
	}
	return *job, max(0, ahead)
}

// next is the video to copy now, 0 when nobody waits any more.
func (p *playableCopies) next() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	for len(p.waiting) > 0 {
		id := p.waiting[0]
		p.waiting = p.waiting[1:]
		if time.Since(p.jobs[id].asked) < playableWaits {
			p.current = id
			return id
		}
		delete(p.jobs, id)
	}
	p.busy, p.current = false, 0
	return 0
}

func (p *playableCopies) progress(id int64, percent float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if job := p.jobs[id]; job != nil {
		job.percent = max(job.percent, min(percent, 99))
	}
}

func (p *playableCopies) end(id int64, reason string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if reason == "" {
		delete(p.jobs, id)
		return
	}
	if job := p.jobs[id]; job != nil {
		job.reason, job.ended = reason, time.Now()
	}
}

func (a *App) startPlayable() {
	a.ambientWG.Add(1)
	go func() {
		defer a.ambientWG.Done()
		for {
			id := a.playable.next()
			if id == 0 {
				return
			}
			reason, err := a.makePlayable(a.ctx, id)
			if err != nil {
				a.logf("playable copy of file %d: %v", id, err)
			}
			a.playable.end(id, reason)
			if a.ctx.Err() != nil {
				return
			}
		}
	}()
}

type playableProbe struct {
	codec, pixels, audio, container string
	picture                         bool
	duration                        float64
}

func probePlayable(ctx context.Context, source string) (playableProbe, error) {
	ctx, cancel := context.WithTimeout(ctx, playableProbeFor)
	defer cancel()
	out, err := exec.CommandContext(ctx, seekbar.FFprobePath(), "-v", "error", "-show_entries",
		"format=duration,format_name:stream=codec_type,codec_name,pix_fmt:stream_disposition=attached_pic", "-of", "json", "-i", source).Output()
	if err != nil {
		return playableProbe{}, err
	}
	return readPlayableProbe(out)
}

func readPlayableProbe(out []byte) (playableProbe, error) {
	var said struct {
		Format struct {
			Duration string
			Name     string `json:"format_name"`
		}
		Streams []struct {
			Type        string `json:"codec_type"`
			Codec       string `json:"codec_name"`
			Pixels      string `json:"pix_fmt"`
			Disposition struct {
				Cover int `json:"attached_pic"`
			}
		}
	}
	if err := json.Unmarshal(out, &said); err != nil {
		return playableProbe{}, err
	}
	p := playableProbe{container: said.Format.Name}
	p.duration, _ = strconv.ParseFloat(said.Format.Duration, 64)
	for _, s := range said.Streams {
		switch {
		case s.Type == "video" && s.Disposition.Cover == 0 && !p.picture:
			p.picture, p.codec, p.pixels = true, s.Codec, s.Pixels
		case s.Type == "audio" && p.audio == "":
			p.audio = s.Codec
		}
	}
	return p, nil
}

func (p playableProbe) goodPicture() bool {
	return p.codec == "h264" && (p.pixels == "yuv420p" || p.pixels == "yuvj420p")
}

// fine: a browser that does not play this will not play the copy either.
func (p playableProbe) fine() bool {
	return p.goodPicture() && strings.Contains(p.container, "mp4") && (p.audio == "" || p.audio == "aac" || p.audio == "mp3")
}

func (p playableProbe) args(source, target, encoder, hwaccel string) []string {
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y"}
	if hwaccel != "" && !p.goodPicture() {
		args = append(args, "-hwaccel", hwaccel)
	}
	args = append(args, "-i", source, "-map", "0:V:0", "-map", "0:a:0?", "-map_metadata", "-1", "-sn", "-dn")
	if p.goodPicture() {
		args = append(args, "-c:v", "copy")
	} else {
		args = append(args, "-vf", fmt.Sprintf("scale=w='min(iw,%d)':h='min(ih,%d)':force_original_aspect_ratio=decrease:force_divisible_by=2,format=yuv420p", playableSide, playableSide),
			"-c:v", encoder, "-threads", strconv.Itoa(max(1, runtime.NumCPU()/2)))
		if encoder == "libx264" {
			args = append(args, "-preset", "veryfast", "-crf", "22")
		} else {
			args = append(args, "-b:v", "4M")
		}
	}
	if p.audio == "aac" {
		args = append(args, "-c:a", "copy")
	} else {
		args = append(args, "-c:a", "aac", "-ac", "2", "-b:a", "160k")
	}
	return append(args, "-max_muxing_queue_size", "4096", "-movflags", "+faststart", "-progress", "pipe:1", "-nostats", "-f", "mp4", target)
}

// makePlayable returns why there is no copy, "" when there is one now.
func (a *App) makePlayable(ctx context.Context, id int64) (string, error) {
	var stored sql.NullString
	if err := a.db.Reader.QueryRowContext(ctx, `SELECT file_path FROM downloads WHERE id=?`, id).Scan(&stored); err != nil {
		return playableFailed, err
	}
	source := a.resolveMedia(stored.String)
	if source == "" {
		return playableAway, nil
	}
	probe, err := probePlayable(ctx, source)
	switch {
	case err != nil:
		return playableFailed, err
	case !probe.picture:
		return playableNoPicture, nil
	case probe.fine():
		return playableFine, nil
	}
	info, err := os.Stat(source)
	if err != nil {
		return playableAway, nil
	}
	if err := os.MkdirAll(a.playableDir(), 0o700); err != nil {
		return playableFailed, err
	}
	// H.264 needs more room than HEVC for the same picture.
	if free, err := diskFreeBytes(a.playableDir()); err == nil && free < uint64(info.Size())*2+1<<30 {
		return playableNoRoom, nil
	}
	temp := filepath.Join(a.playableDir(), "making.tmp")
	defer func() { _ = patiently(func() error { return os.Remove(temp) }) }()
	cfg, _ := a.config.Load(ctx)
	hwaccel := seekbarHWAccelFor(cfg)
	encoder := "libx264"
	for {
		err = runPlayable(ctx, probe.args(source, temp, encoder, hwaccel), func(seconds float64) {
			if probe.duration > 0 {
				a.playable.progress(id, 100*seconds/probe.duration)
			}
		})
		if err == nil || ctx.Err() != nil {
			break
		}
		if strings.Contains(err.Error(), "Unknown encoder") && encoder == "libx264" {
			encoder = "libopenh264" // what some Linux systems have instead
			continue
		}
		if hwaccel == "" {
			break
		}
		hwaccel = "" // this file, or this machine, needs the processor
	}
	if err != nil {
		return playableFailed, err
	}
	// Deleting or replacing the file while its copy was made took the copy's
	// name with it, so look again with the lock deletions take.
	a.mediaMu.Lock()
	defer a.mediaMu.Unlock()
	var now sql.NullString
	if err := a.db.Reader.QueryRowContext(ctx, `SELECT file_path FROM downloads WHERE id=?`, id).Scan(&now); err != nil || now != stored {
		return playableAway, nil
	}
	if err := patiently(func() error { return os.Rename(temp, a.playablePath(id)) }); err != nil {
		return playableFailed, err
	}
	a.trimPlayable(a.playablePath(id), playableMaxBytes)
	return "", nil
}

// patiently tries again for two seconds: on Windows a new file can be neither
// moved nor removed while a virus scanner has it open.
func patiently(do func() error) error {
	for wait := 50 * time.Millisecond; ; wait *= 2 {
		err := do()
		if err == nil || errors.Is(err, os.ErrNotExist) || wait > time.Second {
			return err
		}
		time.Sleep(wait)
	}
}

func runPlayable(ctx context.Context, args []string, at func(seconds float64)) error {
	cmd := exec.CommandContext(ctx, seekbar.FFmpegPath(), args...) // #nosec G204 -- the operator's ffmpeg
	reader, writer := io.Pipe()
	var said bytes.Buffer
	cmd.Stdout, cmd.Stderr = writer, &said
	read := make(chan struct{})
	go func() {
		defer close(read)
		lines := bufio.NewScanner(reader)
		for lines.Scan() {
			if us, ok := strings.CutPrefix(lines.Text(), "out_time_us="); ok {
				if n, err := strconv.ParseFloat(us, 64); err == nil && n > 0 {
					at(n / 1e6)
				}
			}
		}
		_, _ = io.Copy(io.Discard, reader)
	}()
	err := seekbar.RunLowPriority(cmd)
	_ = writer.Close()
	<-read
	if err != nil && ctx.Err() == nil {
		return fmt.Errorf("%w: %s", err, lastWords(said.String()))
	}
	return err
}

// lastWords keeps the end of what a program said, where the reason is.
func lastWords(text string) string {
	text = strings.TrimSpace(text)
	if len(text) > 600 {
		text = "…" + strings.ToValidUTF8(text[len(text)-600:], "")
	}
	return text
}

// trimPlayable removes the copies used least recently while they take more
// than most, never the one just made.
func (a *App) trimPlayable(keep string, most int64) {
	entries, err := os.ReadDir(a.playableDir())
	if err != nil {
		return
	}
	type copied struct {
		path string
		size int64
		at   time.Time
	}
	var all []copied
	var total int64
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || filepath.Ext(entry.Name()) != ".mp4" {
			continue
		}
		total += info.Size()
		if path := filepath.Join(a.playableDir(), entry.Name()); path != keep {
			all = append(all, copied{path, info.Size(), info.ModTime()})
		}
	}
	slices.SortFunc(all, func(x, y copied) int { return x.at.Compare(y.at) })
	for _, c := range all {
		if total <= most {
			return
		}
		if os.Remove(c.path) == nil {
			total -= c.size
		}
	}
}
