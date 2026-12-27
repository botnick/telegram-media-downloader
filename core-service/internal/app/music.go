package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/seekbar"
)

// What an audio file says about itself: title, artist, album, length and
// words. Read from the file the first time the player asks and kept, so a
// library that nobody plays from costs nothing.

const (
	musicAskMax    = 50
	musicProbeFor  = 20 * time.Second
	musicLyricsMax = 64 << 10
)

type musicFacts struct {
	Title      string `json:"title,omitempty"`
	Artist     string `json:"artist,omitempty"`
	Album      string `json:"album,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
	HasLyrics  bool   `json:"lyrics,omitempty"`
	lyrics     string
}

func registerMusicRoutes(mux *http.ServeMux, a *App) {
	mux.Handle("GET /api/music", a.requireSession(http.HandlerFunc(a.handleMusic)))
	mux.Handle("GET /api/music/{id}/lyrics", a.requireSession(http.HandlerFunc(a.handleLyrics)))
}

// handleMusic answers for the audio files among ?ids=1,2,3.
func (a *App) handleMusic(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(r.URL.Query().Get("ids"), ",")
	if len(parts) > musicAskMax {
		writeJSONError(w, http.StatusBadRequest, "at most 50 ids at a time")
		return
	}
	files := map[string]musicFacts{}
	for _, part := range parts {
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil || id <= 0 {
			writeJSONError(w, http.StatusBadRequest, "ids must be numbers")
			return
		}
		if !a.mayRead(r.Context(), id) {
			continue
		}
		facts, err := a.musicFacts(r.Context(), id)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			if r.Context().Err() == nil {
				writeJSONError(w, http.StatusInternalServerError, "database music query failed")
			}
			return
		}
		files[part] = facts
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}

func (a *App) handleLyrics(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid id")
		return
	}
	facts, err := a.musicFacts(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSONError(w, http.StatusNotFound, "Download not found")
		return
	}
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database music query failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": facts.lyrics})
}

// musicFacts returns sql.ErrNoRows for what is no audio file.
func (a *App) musicFacts(ctx context.Context, id int64) (musicFacts, error) {
	var f musicFacts
	stored := func() error {
		err := a.db.Reader.QueryRowContext(ctx, `SELECT title,artist,album,duration_ms,lyrics FROM tgdl_music WHERE download_id=?`, id).Scan(&f.Title, &f.Artist, &f.Album, &f.DurationMs, &f.lyrics)
		f.HasLyrics = f.lyrics != ""
		return err
	}
	if err := stored(); !errors.Is(err, sql.ErrNoRows) {
		return f, err
	}
	var path sql.NullString
	if err := a.db.Reader.QueryRowContext(ctx, `SELECT file_path FROM downloads WHERE id=? AND file_type='audio'`, id).Scan(&path); err != nil {
		return f, err
	}
	// One at a time: reading a few tags takes milliseconds.
	select {
	case a.musicProbe <- struct{}{}:
		defer func() { <-a.musicProbe }()
	case <-ctx.Done():
		return f, ctx.Err()
	}
	if err := stored(); !errors.Is(err, sql.ErrNoRows) {
		return f, err
	}
	source := a.resolveMedia(path.String)
	if source == "" {
		return f, nil // away for now: asked again next time
	}
	f, err := probeMusic(ctx, source)
	if err != nil {
		var broken *exec.ExitError
		if ctx.Err() != nil || !errors.As(err, &broken) {
			return musicFacts{}, ctx.Err() // no ffprobe here, or no time
		}
	}
	_, err = a.db.Writer.ExecContext(ctx, `INSERT OR REPLACE INTO tgdl_music(download_id,title,artist,album,duration_ms,lyrics) SELECT id,?,?,?,?,? FROM downloads WHERE id=? AND file_path=?`,
		f.Title, f.Artist, f.Album, f.DurationMs, f.lyrics, id, path.String)
	return f, err
}

func probeMusic(ctx context.Context, source string) (musicFacts, error) {
	bin := seekbar.FFprobePath()
	if bin == "" {
		return musicFacts{}, exec.ErrNotFound
	}
	ctx, cancel := context.WithTimeout(ctx, musicProbeFor)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "-v", "error", "-show_entries", "format=duration:format_tags:stream_tags", "-of", "json", "-i", source).Output()
	if err != nil {
		return musicFacts{}, err
	}
	return readMusicTags(out)
}

func readMusicTags(out []byte) (musicFacts, error) {
	var probe struct {
		Format struct {
			Duration string
			Tags     map[string]string
		}
		Streams []struct{ Tags map[string]string }
	}
	var f musicFacts
	if err := json.Unmarshal(out, &probe); err != nil {
		return f, err
	}
	take := func(tags map[string]string) {
		for key, value := range tags {
			value = strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(value, "\x00", ""), ""))
			line := truncateRunes(strings.Join(strings.Fields(value), " "), 300)
			switch key = strings.ToLower(key); {
			case value == "":
			case key == "title" && f.Title == "":
				f.Title = line
			case key == "artist":
				f.Artist = line
			case key == "album_artist" && f.Artist == "":
				f.Artist = line
			case key == "album" && f.Album == "":
				f.Album = line
			case (key == "lyrics" || strings.HasPrefix(key, "lyrics-") || key == "unsyncedlyrics") && f.lyrics == "" && len(value) <= musicLyricsMax:
				f.lyrics = strings.ReplaceAll(value, "\r\n", "\n")
			}
		}
	}
	take(probe.Format.Tags)
	if f.Title == "" && f.Artist == "" { // Ogg keeps them with the sound
		for _, s := range probe.Streams {
			take(s.Tags)
		}
	}
	f.HasLyrics = f.lyrics != ""
	if seconds, err := strconv.ParseFloat(probe.Format.Duration, 64); err == nil && seconds > 0 {
		f.DurationMs = int64(seconds * 1000)
	}
	return f, nil
}
