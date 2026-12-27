package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tgerr"
	"golang.org/x/sync/singleflight"
)

// Playing a video or a recording that is still on Telegram. The browser asks
// for ranges of the file; the parts they touch are read from Telegram and the
// last ones stay in memory, so nothing is written to the disk.

const (
	playCacheBytes  = 32 << 20
	playAhead       = 2 // parts read ahead of the one being sent
	playFetches     = 4 // parts read at once, for everybody together
	playFiles       = 32
	playPartTimeout = time.Minute
)

type telegramPlays struct {
	mu      sync.Mutex
	files   map[string]playFile // chat:message
	recent  []string            // files, least recently opened first
	parts   map[string][]byte
	order   []string // parts, least recently used first
	bytes   int
	flights singleflight.Group
	slots   chan struct{}
}

// playFile is where a message's file is and which account reads it.
type playFile struct {
	accountID string
	media     telegram.Attachment
}

func (p *telegramPlays) file(key string) (playFile, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f, ok := p.files[key]
	return f, ok
}

func (p *telegramPlays) remember(key string, f playFile) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.files == nil {
		p.files = map[string]playFile{}
	}
	if i := slices.Index(p.recent, key); i >= 0 {
		p.recent = slices.Delete(p.recent, i, i+1)
	}
	p.files[key], p.recent = f, append(p.recent, key)
	if len(p.recent) > playFiles {
		delete(p.files, p.recent[0])
		p.recent = p.recent[1:]
	}
}

func (p *telegramPlays) part(key string) []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	data := p.parts[key]
	if data != nil {
		if i := slices.Index(p.order, key); i >= 0 {
			p.order = append(slices.Delete(p.order, i, i+1), key)
		}
	}
	return data
}

func (p *telegramPlays) keep(key string, data []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.parts[key] != nil || len(data) == 0 {
		return
	}
	if p.parts == nil {
		p.parts = map[string][]byte{}
	}
	p.parts[key], p.order = data, append(p.order, key)
	p.bytes += len(data)
	for p.bytes > playCacheBytes {
		p.bytes -= len(p.parts[p.order[0]])
		delete(p.parts, p.order[0])
		p.order = p.order[1:]
	}
}

// playType is the content type a file is played as, "" when it is neither a
// video nor audio.
func playType(media telegram.Attachment) string {
	mime, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(media.Facts.Mime)), ";")
	switch {
	case media.Type == "photo" || media.FilterKey() == "stickers":
		return ""
	case mime == "video/quicktime":
		// Browsers refuse the name, not what is in it.
		return "video/mp4"
	case strings.HasPrefix(mime, "video/"), strings.HasPrefix(mime, "audio/"):
		return mime
	}
	return ""
}

// GET /api/telegram/{id}/play/{message}, with ranges
func (a *App) handleTelegramPlay(w http.ResponseWriter, r *http.Request) {
	groupID := r.PathValue("id")
	id, err := strconv.ParseInt(r.PathValue("message"), 10, 32)
	if _, e := strconv.ParseInt(groupID, 10, 64); err != nil || e != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid message")
		return
	}
	file, err := a.openPlay(r.Context(), groupID, int(id))
	if err == nil && playType(file.media) == "" {
		writeJSONError(w, http.StatusUnsupportedMediaType, "This is not a video or audio file")
		return
	}
	reader := &playReader{app: a, ctx: r.Context(), groupID: groupID, message: int(id), size: file.media.Identity.Size}
	if err == nil {
		// Read the first part before answering, while an error can still be
		// said.
		var from int64
		if _, e := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &from); e != nil || from < 0 || from >= reader.size {
			from = 0
		}
		_, err = reader.load(from / telegram.FilePartSize)
	}
	if errors.Is(err, errViewGone) {
		writeJSONError(w, http.StatusNotFound, "This message is no longer on Telegram")
		return
	}
	if err != nil {
		a.writeViewError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", playType(file.media))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("ETag", strconv.Quote(file.media.Identity.ID))
	http.ServeContent(w, r, "", time.Time{}, reader)
}

func (a *App) openPlay(ctx context.Context, groupID string, message int) (playFile, error) {
	if f, ok := a.plays.file(playKey(groupID, message)); ok {
		return f, nil
	}
	return a.findPlay(ctx, groupID, message)
}

func playKey(groupID string, message int) string { return groupID + ":" + strconv.Itoa(message) }

// findPlay asks Telegram for the message, also to renew the file's address.
func (a *App) findPlay(ctx context.Context, groupID string, message int) (playFile, error) {
	key := playKey(groupID, message)
	return shareFlight(ctx, &a.plays.flights, "file:"+key, func() (f playFile, err error) {
		ctx, cancel := context.WithTimeout(a.ctx, playPartTimeout)
		defer cancel()
		err = a.withView(ctx, groupID, func(session *engine.MessageSession, dialog telegram.Dialog) error {
			messages, err := session.ReadBatch(dialog, []int{message})
			if err != nil {
				return err
			}
			if len(messages) == 0 {
				return errViewGone
			}
			media, err := telegram.MessageAttachment(messages[0].Message)
			if err != nil {
				return errViewGone
			}
			f = playFile{session.AccountID, media}
			return nil
		})
		if err == nil {
			a.plays.remember(key, f)
		}
		return f, err
	})
}

// playPart is one part of a file, from memory or from Telegram. People who
// want the same part share one request, which goes on when they leave.
func (a *App) playPart(ctx context.Context, groupID string, message int, index int64) ([]byte, error) {
	file, err := a.openPlay(ctx, groupID, message)
	if err != nil {
		return nil, err
	}
	key := file.media.Identity.Key() + ":" + strconv.FormatInt(index, 10)
	if data := a.plays.part(key); data != nil {
		return data, nil
	}
	return shareFlight(ctx, &a.plays.flights, "part:"+key, func() ([]byte, error) {
		if data := a.plays.part(key); data != nil {
			return data, nil
		}
		ctx, cancel := context.WithTimeout(a.ctx, playPartTimeout)
		defer cancel()
		select {
		case a.plays.slots <- struct{}{}:
			defer func() { <-a.plays.slots }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		read := func() ([]byte, error) {
			session, err := a.openView(ctx, file.accountID)
			if err != nil {
				return nil, err
			}
			defer session.Close()
			return session.FilePart(ctx, file.media, index)
		}
		data, err := read()
		// The address of a file on Telegram expires after some hours.
		if rpc, is := tgerr.As(err); is && strings.HasPrefix(rpc.Type, "FILE_REFERENCE_") {
			old := file.media.Identity.Key()
			if file, err = a.findPlay(ctx, groupID, message); err != nil {
				return nil, err
			}
			if file.media.Identity.Key() != old {
				return nil, errViewGone // the post has another file now
			}
			data, err = read()
		}
		if err == nil {
			a.plays.keep(key, data)
		}
		return data, err
	})
}

// shareFlight runs do once for everybody asking for key at the same time and
// lets each of them leave early.
func shareFlight[T any](ctx context.Context, flights *singleflight.Group, key string, do func() (T, error)) (value T, err error) {
	select {
	case <-ctx.Done():
		return value, ctx.Err()
	case result := <-flights.DoChan(key, func() (any, error) { return do() }):
		if result.Err != nil {
			return value, result.Err
		}
		return result.Val.(T), nil
	}
}

// playReader is a file on Telegram as http.ServeContent wants it.
type playReader struct {
	app     *App
	ctx     context.Context
	groupID string
	message int
	size    int64
	at      int64
	index   int64 // of data
	data    []byte
}

func (p *playReader) load(index int64) ([]byte, error) {
	if p.data != nil && p.index == index {
		return p.data, nil
	}
	data, err := p.app.playPart(p.ctx, p.groupID, p.message, index)
	if err != nil {
		return nil, err
	}
	if want := min(p.size-index*telegram.FilePartSize, telegram.FilePartSize); int64(len(data)) < want {
		return nil, io.ErrUnexpectedEOF
	}
	p.index, p.data = index, data
	return data, nil
}

func (p *playReader) Read(b []byte) (int, error) {
	if p.at >= p.size {
		return 0, io.EOF
	}
	index := p.at / telegram.FilePartSize
	if p.data == nil || p.index != index {
		p.ahead(index)
	}
	data, err := p.load(index)
	if err != nil {
		return 0, err
	}
	from := p.at - index*telegram.FilePartSize
	n := copy(b, data[from:min(int64(len(data)), p.size-index*telegram.FilePartSize)])
	p.at += int64(n)
	return n, nil
}

// ahead asks for the next parts while this one is being sent.
func (p *playReader) ahead(index int64) {
	for next := index + 1; next <= index+playAhead && next*telegram.FilePartSize < p.size; next++ {
		go func() { _, _ = p.app.playPart(p.ctx, p.groupID, p.message, next) }()
	}
}

func (p *playReader) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += p.at
	case io.SeekEnd:
		offset += p.size
	}
	if offset < 0 {
		return 0, errors.New("invalid position")
	}
	p.at = offset
	return offset, nil
}
