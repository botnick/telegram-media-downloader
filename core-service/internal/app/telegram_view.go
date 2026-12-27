package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"golang.org/x/sync/singleflight"
)

// Looking through a chat on Telegram and picking what to download. Nothing
// is stored: pages and small pictures come from Telegram as they are asked
// for, and only the pictures looked at last stay in memory.

const (
	viewPageSize     = 60
	viewMaxPick      = 100     // messages in one download request, Telegram's limit
	viewPictureBytes = 2 << 20 // largest picture passed on
	viewCacheBytes   = 32 << 20
	viewCacheRefs    = 5000
	viewFetches      = 8 // pictures fetched at once
	viewGridSide     = 300
	viewLargeSide    = 1200
)

var errViewGone = errors.New("This message is no longer on Telegram")

func registerTelegramViewRoutes(mux *http.ServeMux, a *App) {
	a.view.slots = make(chan struct{}, viewFetches)
	mux.Handle("GET /api/telegram/{id}/media", a.requireAdmin(http.HandlerFunc(a.handleTelegramMedia)))
	mux.Handle("GET /api/telegram/{id}/picture/{message}", a.requireAdmin(http.HandlerFunc(a.handleTelegramPicture)))
	a.plays.slots = make(chan struct{}, playFetches)
	mux.Handle("GET /api/telegram/{id}/play/{message}", a.requireAdmin(http.HandlerFunc(a.handleTelegramPlay)))
	mux.Handle("POST /api/telegram/{id}/download", a.requireAdmin(http.HandlerFunc(a.handleTelegramDownload)))
	mux.Handle("POST /api/telegram/{id}/have", a.requireAdmin(http.HandlerFunc(a.handleTelegramHave)))
}

// telegramView remembers which account reads a chat, where the pictures of
// the messages shown are, and the pictures themselves.
type telegramView struct {
	mu       sync.Mutex
	accounts map[string]string      // chat → the account that could read it
	refs     map[string]pictureRefs // chat:message
	refOrder []string
	pictures map[string][]byte
	order    []string // pictures, least recently used first
	bytes    int
	flights  singleflight.Group
	slots    chan struct{}
}

type pictureRefs struct{ grid, large telegram.Attachment }

func (v *telegramView) remember(groupID, accountID string, messages []*tg.Message) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.accounts == nil {
		v.accounts, v.refs, v.pictures = map[string]string{}, map[string]pictureRefs{}, map[string][]byte{}
	}
	v.accounts[groupID] = accountID
	for _, m := range messages {
		grid, ok := telegram.PreviewAttachment(m, viewGridSide)
		if !ok {
			continue
		}
		large, _ := telegram.PreviewAttachment(m, viewLargeSide)
		key := groupID + ":" + strconv.Itoa(m.ID)
		if _, known := v.refs[key]; !known {
			v.refOrder = append(v.refOrder, key)
		}
		v.refs[key] = pictureRefs{grid, large}
	}
	for len(v.refOrder) > viewCacheRefs {
		delete(v.refs, v.refOrder[0])
		v.refOrder = v.refOrder[1:]
	}
}

func (v *telegramView) ref(groupID string, message int, large bool) (telegram.Attachment, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	refs, ok := v.refs[groupID+":"+strconv.Itoa(message)]
	if large {
		return refs.large, ok
	}
	return refs.grid, ok
}

func (v *telegramView) picture(key string) []byte {
	v.mu.Lock()
	defer v.mu.Unlock()
	data := v.pictures[key]
	if data != nil {
		if i := slices.Index(v.order, key); i >= 0 {
			v.order = append(slices.Delete(v.order, i, i+1), key)
		}
	}
	return data
}

func (v *telegramView) keep(key string, data []byte) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.pictures[key] != nil {
		return
	}
	v.pictures[key] = data
	v.order = append(v.order, key)
	v.bytes += len(data)
	for v.bytes > viewCacheBytes {
		v.bytes -= len(v.pictures[v.order[0]])
		delete(v.pictures, v.order[0])
		v.order = v.order[1:]
	}
}

// viewAccounts: the accounts to try for a chat, the one that worked last
// first. A chat tied to an account is only read by that one.
func (a *App) viewAccounts(cfg map[string]any, groupID string) []string {
	if pin := toString(urlGroup(cfg, groupID)["monitorAccount"]); pin != "" {
		return []string{pin}
	}
	var out []string
	list, _ := cfg["accounts"].([]any)
	for _, raw := range list {
		if account, ok := raw.(map[string]any); ok && account["disabled"] != true {
			if id := toString(account["id"]); id != "" && !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	if len(out) == 0 {
		return []string{""} // the first connected account
	}
	slices.Sort(out)
	a.view.mu.Lock()
	last := a.view.accounts[groupID]
	a.view.mu.Unlock()
	if i := slices.Index(out, last); i > 0 {
		out = append([]string{last}, slices.Delete(out, i, i+1)...)
	}
	return out
}

// openView connects if needed. The connection stays for the next page, as
// when the chat list is read.
func (a *App) openView(ctx context.Context, accountID string) (*engine.MessageSession, error) {
	a.monitorOp.Lock()
	defer a.monitorOp.Unlock()
	if _, err := a.urlPurgeCheckpoint(); err != nil {
		return nil, err
	}
	if err := a.startTelegramEngine(ctx, false); err != nil {
		return nil, err
	}
	return a.monitor.OpenURL(ctx, accountID)
}

// withView runs do with the first account that can read the chat.
func (a *App) withView(ctx context.Context, groupID string, do func(*engine.MessageSession, telegram.Dialog) error) error {
	cfg, err := a.config.Load(ctx)
	if err != nil {
		return err
	}
	try := func(accountID string) error {
		session, err := a.openView(ctx, accountID)
		if err != nil {
			return err
		}
		defer session.Close()
		dialog, err := session.Resolve(groupID)
		if err != nil {
			return err
		}
		return do(session, dialog)
	}
	var first error
	for _, accountID := range a.viewAccounts(cfg, groupID) {
		err := try(accountID)
		if err == nil || errors.Is(err, errViewGone) || errors.Is(err, errChatCompleted) {
			return err
		}
		if first == nil {
			first = err
		}
		if _, flood := tgerr.AsFloodWait(err); flood || ctx.Err() != nil || telegram.Transient(err) || errors.Is(err, errPurgePending) {
			return err
		}
	}
	return first
}

func (a *App) writeViewError(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() != nil {
		return
	}
	status, body := http.StatusBadGateway, map[string]any{"code": "UNREADABLE", "error": "Could not read this chat on Telegram. Check that a connected account can open it, then try again."}
	wait, flood := tgerr.AsFloodWait(err)
	switch {
	case flood:
		status, body = http.StatusTooManyRequests, map[string]any{"code": "FLOOD_WAIT", "wait": int(wait.Seconds()), "error": "Telegram asks to wait before looking further"}
	case errors.Is(err, errNoAccounts), errors.Is(err, errNoAPICredentials):
		status, body = http.StatusConflict, map[string]any{"code": "NO_ACCOUNT", "error": err.Error()}
	case errors.Is(err, errChatCompleted):
		status, body = http.StatusConflict, map[string]any{"code": chatCompletedCode, "error": err.Error()}
	case errors.Is(err, errPurgePending):
		status, body = http.StatusConflict, map[string]any{"code": "PURGE", "error": err.Error()}
	default:
		// A wait of up to a minute that Telegram asks for is sat out by the
		// account itself and shows here as no answer in time.
		if errors.Is(err, context.DeadlineExceeded) || telegram.Transient(err) {
			status, body = http.StatusGatewayTimeout, map[string]any{"code": "SLOW", "error": "Telegram did not answer in time. Try again in a minute."}
		}
		a.logf("chat on Telegram: %v", err)
	}
	writeJSON(w, status, body)
}

type viewItem struct {
	MessageID  int64     `json:"messageId"`
	Date       int       `json:"date"`
	AlbumID    string    `json:"albumId,omitempty"`
	Type       string    `json:"type"`
	Name       string    `json:"name"`
	Size       int64     `json:"size"`
	Width      int       `json:"width,omitempty"`
	Height     int       `json:"height,omitempty"`
	DurationMs int64     `json:"durationMs,omitempty"`
	Caption    string    `json:"caption,omitempty"`
	Link       string    `json:"link,omitempty"`
	Blur       []byte    `json:"blur,omitempty"`      // a tiny JPEG
	Picture    string    `json:"picture,omitempty"`   // names the picture, for the browser's cache
	Reactions  int       `json:"reactions,omitempty"` // of an album: its most liked message on the page
	Views      int       `json:"views,omitempty"`
	Play       bool      `json:"play,omitempty"` // a video or audio the browser may play
	Have       string    `json:"have,omitempty"`
	File       *viewFile `json:"file,omitempty"`

	identity telegram.MediaIdentity
}

// What a viewItem's Have can say.
const (
	haveHere      = "here"      // downloaded from this message
	haveElsewhere = "elsewhere" // the same file came from another message
	haveMissing   = "missing"   // downloaded, but the file is gone
	haveQueued    = "queued"
)

// viewFile is the library's file of an item that is already there.
type viewFile struct {
	ID    int64  `json:"id"`
	Path  string `json:"path"`
	Name  string `json:"name"`
	Type  string `json:"type"`
	Size  int64  `json:"size"`
	Group string `json:"group"`
}

// GET /api/telegram/{id}/media?kind=visual&before=<message>&until=<unix>&q=
func (a *App) handleTelegramMedia(w http.ResponseWriter, r *http.Request) {
	groupID, query := r.PathValue("id"), r.URL.Query()
	request := telegram.MediaRequest{Kind: query.Get("kind"), Query: strings.TrimSpace(query.Get("q")), Limit: viewPageSize}
	if request.Kind == "" {
		request.Kind = telegram.MediaVisual
	}
	var err error
	number := func(name string) int {
		text := query.Get(name)
		if text == "" {
			return 0
		}
		n, e := strconv.ParseInt(text, 10, 32)
		if e != nil || n < 0 {
			err = errors.New("Invalid " + name)
		}
		return int(n)
	}
	request.OffsetID, request.Before = number("before"), number("until")
	if _, e := strconv.ParseInt(groupID, 10, 64); e != nil {
		err = errors.New("Invalid chat")
	}
	if !telegram.ValidMediaKind(request.Kind) {
		err = errors.New("Invalid kind")
	}
	if len(request.Query) > 256 {
		err = errors.New("The search is too long")
	}
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	var page telegram.MediaPage
	var accountID string
	err = a.withView(r.Context(), groupID, func(session *engine.MessageSession, dialog telegram.Dialog) (err error) {
		page, err = session.MediaPage(dialog, request)
		accountID = session.AccountID
		return err
	})
	if err != nil {
		a.writeViewError(w, r, err)
		return
	}
	a.view.remember(groupID, accountID, page.Messages)
	passing := make([]tg.MessageClass, len(page.Messages))
	for i, m := range page.Messages {
		passing[i] = m
	}
	a.recordPosts(r.Context(), passing)
	cfg, err := a.config.Load(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	items := make([]viewItem, 0, len(page.Messages))
	for _, m := range page.Messages {
		if item, ok := newViewItem(groupID, page.Dialog.Username, m); ok {
			items = append(items, item)
		}
	}
	liked := map[string]int{}
	for _, item := range items {
		liked[item.AlbumID] = max(liked[item.AlbumID], item.Reactions)
	}
	for i := range items {
		if items[i].AlbumID != "" {
			items[i].Reactions = liked[items[i].AlbumID]
		}
	}
	if err := a.markHave(r.Context(), viewGroupID(cfg, groupID), items); err != nil {
		if r.Context().Err() == nil {
			writeJSONError(w, http.StatusInternalServerError, "database query failed")
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": page.Total, "next": page.NextOffset, "done": page.Done, "name": page.Dialog.Name, "groupId": viewGroupID(cfg, groupID)})
}

// viewGroupID is the ID the library files the chat under.
func viewGroupID(cfg map[string]any, groupID string) string {
	if id := toString(urlGroup(cfg, groupID)["id"]); id != "" {
		return id
	}
	return groupID
}

func newViewItem(groupID, username string, m *tg.Message) (viewItem, bool) {
	media, err := telegram.MessageAttachment(m)
	if err != nil {
		return viewItem{}, false
	}
	item := viewItem{MessageID: media.MessageID, Date: m.Date, Type: media.FilterKey(), Name: media.Name, Size: media.Identity.Size,
		Width: media.Facts.Width, Height: media.Facts.Height, DurationMs: media.Facts.DurationMs, Caption: m.Message,
		Link: telegramMessageLink(groupID, username, media.MessageID, 0), Blur: media.Facts.BlurredJPEG(), Reactions: postReactions(m), Views: m.Views, Play: playType(media) != "", identity: media.Identity}
	if m.GroupedID != 0 {
		item.AlbumID = strconv.FormatInt(m.GroupedID, 10)
	}
	if _, ok := telegram.PreviewAttachment(m, viewGridSide); ok {
		item.Picture = media.Identity.ID
	}
	return item, true
}

// markHave says which items the library already has, or is about to.
func (a *App) markHave(ctx context.Context, groupID string, items []viewItem) error {
	if len(items) == 0 {
		return nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(items)), ",")
	args := []any{groupID}
	at := map[int64]*viewItem{}
	for i := range items {
		args = append(args, items[i].MessageID)
		at[items[i].MessageID] = &items[i]
	}
	const columns = `id, COALESCE(file_path,archive_path,''), COALESCE(file_name,''), COALESCE(file_type,''), COALESCE(file_size,0), COALESCE(group_name,''), archive_location IS NOT NULL`
	// present: the file can be opened, or is kept somewhere on purpose.
	present := func(path string, archived bool) bool {
		return archived || strings.HasPrefix(path, "_clusterref/") || a.localFilePresent(path)
	}
	scan := func(rows *sql.Rows, extra any) (f viewFile, archived bool, err error) {
		err = rows.Scan(extra, &f.ID, &f.Path, &f.Name, &f.Type, &f.Size, &f.Group, &archived)
		f.Path = strings.ReplaceAll(f.Path, "\\", "/")
		return f, archived, err
	}
	rows, err := a.db.Reader.QueryContext(ctx, `SELECT message_id, `+columns+` FROM downloads WHERE group_id=? AND message_id IN (`+marks+`)`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var message int64
		f, archived, err := scan(rows, &message)
		if err != nil {
			return err
		}
		if item := at[message]; present(f.Path, archived) {
			item.Have, item.File = haveHere, &f
		} else {
			item.Have = haveMissing
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	// The same file under another message, by Telegram's own ID.
	media := map[string][]*viewItem{}
	ids := map[string][]any{}
	for i := range items {
		if it := &items[i]; it.Have == "" && it.identity.ID != "" {
			key := it.identity.Kind + ":" + it.identity.ID
			if media[key] == nil {
				ids[it.identity.Kind] = append(ids[it.identity.Kind], it.identity.ID)
			}
			media[key] = append(media[key], it)
		}
	}
	for kind, list := range ids {
		rows, err := a.db.Reader.QueryContext(ctx, `SELECT telegram_media_id, `+columns+` FROM downloads WHERE status='completed' AND telegram_media_kind=? AND telegram_media_id IN (`+
			strings.TrimSuffix(strings.Repeat("?,", len(list)), ",")+`) ORDER BY id`, append([]any{kind}, list...)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			f, archived, err := scan(rows, &id)
			if err != nil {
				return err
			}
			same := media[kind+":"+id]
			if len(same) == 0 || same[0].Have != "" || !present(f.Path, archived) {
				continue
			}
			for _, item := range same {
				item.Have, item.File = haveElsewhere, &f
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	waiting, err := a.db.Reader.QueryContext(ctx, `SELECT message_id FROM tgdl_work WHERE group_id=? AND status IN ('pending','processing') AND message_id IN (`+marks+`)`, args...)
	if err != nil {
		return err
	}
	defer waiting.Close()
	for waiting.Next() {
		var message int64
		if err := waiting.Scan(&message); err != nil {
			return err
		}
		if item := at[message]; item.Have != haveHere {
			item.Have, item.File = haveQueued, nil
		}
	}
	return waiting.Err()
}

// GET /api/telegram/{id}/picture/{message}?large=1
func (a *App) handleTelegramPicture(w http.ResponseWriter, r *http.Request) {
	groupID := r.PathValue("id")
	message, err := strconv.ParseInt(r.PathValue("message"), 10, 32)
	if _, e := strconv.ParseInt(groupID, 10, 64); err != nil || e != nil || message <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid message")
		return
	}
	data, err := a.telegramPicture(r.Context(), groupID, int(message), r.URL.Query().Get("large") == "1")
	if errors.Is(err, errViewGone) {
		writeJSONError(w, http.StatusNotFound, "Not found")
		return
	}
	if err != nil {
		a.writeViewError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(data))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Del("Vary")
	_, _ = w.Write(data)
}

func (a *App) telegramPicture(ctx context.Context, groupID string, message int, large bool) ([]byte, error) {
	if ref, ok := a.view.ref(groupID, message, large); ok {
		if data := a.view.picture(pictureKey(ref)); data != nil {
			return data, nil
		}
	}
	// People asking for the same picture share one request, which goes on
	// when one of them leaves.
	flight := a.view.flights.DoChan(groupID+":"+strconv.Itoa(message)+":"+strconv.FormatBool(large), func() (any, error) {
		ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
		defer cancel()
		select {
		case a.view.slots <- struct{}{}:
			defer func() { <-a.view.slots }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return a.fetchTelegramPicture(ctx, groupID, message, large)
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-flight:
		if result.Err != nil {
			return nil, result.Err
		}
		return result.Val.([]byte), nil
	}
}

func pictureKey(ref telegram.Attachment) string { return ref.Identity.Key() }

func (a *App) fetchTelegramPicture(ctx context.Context, groupID string, message int, large bool) ([]byte, error) {
	var data []byte
	err := a.withView(ctx, groupID, func(session *engine.MessageSession, dialog telegram.Dialog) error {
		read := func() (telegram.Attachment, error) {
			messages, err := session.ReadBatch(dialog, []int{message})
			if err != nil {
				return telegram.Attachment{}, err
			}
			if len(messages) == 0 {
				return telegram.Attachment{}, errViewGone
			}
			a.view.remember(groupID, session.AccountID, []*tg.Message{messages[0].Message})
			ref, ok := a.view.ref(groupID, message, large)
			if !ok {
				return ref, errViewGone
			}
			return ref, nil
		}
		ref, ok := a.view.ref(groupID, message, large)
		if !ok {
			var err error
			if ref, err = read(); err != nil {
				return err
			}
		}
		buffer := &limitedBuffer{}
		err := session.Fetch(ctx, ref, buffer)
		// The address of a file on Telegram expires after some hours.
		if rpc, is := tgerr.As(err); is && strings.HasPrefix(rpc.Type, "FILE_REFERENCE_") {
			if ref, err = read(); err != nil {
				return err
			}
			buffer = &limitedBuffer{}
			err = session.Fetch(ctx, ref, buffer)
		}
		if err != nil {
			return err
		}
		if !strings.HasPrefix(http.DetectContentType(buffer.Bytes()), "image/") {
			return errViewGone
		}
		data = buffer.Bytes()
		a.view.keep(pictureKey(ref), data)
		return nil
	})
	return data, err
}

type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > viewPictureBytes {
		return 0, errors.New("the picture is too large")
	}
	return b.Buffer.Write(p)
}

// POST /api/telegram/{id}/download {messageIds:[…]} puts the picked messages
// in the download queue. Files the chat already has are left alone.
func (a *App) handleTelegramDownload(w http.ResponseWriter, r *http.Request) {
	groupID, ids, ok := pickedMessages(w, r)
	if !ok {
		return
	}
	picked, err := a.queuePicked(r.Context(), groupID, func(session *engine.MessageSession, dialog telegram.Dialog) ([]*telegram.RefreshedMessage, error) {
		return session.ReadBatch(dialog, ids)
	})
	if errors.Is(err, errShuttingDown) {
		writeJSONError(w, http.StatusServiceUnavailable, "Server is shutting down")
		return
	}
	if err != nil {
		a.writeViewError(w, r, err)
		return
	}
	gone := []int64{}
	for _, id := range ids {
		if !slices.Contains(picked.present, int64(id)) && !slices.Contains(picked.queued, int64(id)) {
			gone = append(gone, int64(id))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "queued": picked.queued, "added": picked.added, "present": picked.present, "gone": gone})
}

var errShuttingDown = errors.New("Server is shutting down")

// pickedFiles is what became of messages somebody asked to download.
type pickedFiles struct {
	groupID, name   string
	present, queued []int64 // already in the library; downloading or waiting
	added           int     // of those, new in the queue
}

// queuePicked puts the messages read returns in the download queue, with the
// first account that can read the chat (an ID or an @username).
func (a *App) queuePicked(ctx context.Context, chat string, read func(*engine.MessageSession, telegram.Dialog) ([]*telegram.RefreshedMessage, error)) (pickedFiles, error) {
	picked := pickedFiles{present: []int64{}, queued: []int64{}}
	done, ok := a.beginMaintenance()
	if !ok {
		return picked, errShuttingDown
	}
	defer done()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	defer context.AfterFunc(a.ctx, cancel)()
	epoch, err := a.urlPurgeCheckpoint()
	if err != nil {
		return picked, err
	}
	defer a.startHistoryDrain(true)
	err = a.withView(ctx, chat, func(session *engine.MessageSession, dialog telegram.Dialog) error {
		messages, err := read(session, dialog)
		if err != nil {
			return err
		}
		cfg, err := a.config.Load(ctx)
		if err != nil {
			return err
		}
		found := map[int64]*telegram.RefreshedMessage{}
		var items []viewItem
		for _, m := range messages {
			if item, ok := newViewItem(dialog.ID, "", m.Message); ok {
				found[item.MessageID] = m
				items = append(items, item)
			}
		}
		picked.groupID, picked.name = viewGroupID(cfg, dialog.ID), dialog.Name
		if name := toString(urlGroup(cfg, dialog.ID)["name"]); name != "" {
			picked.name = name
		}
		if err := a.markHave(ctx, picked.groupID, items); err != nil {
			return err
		}
		picked.present, picked.queued = []int64{}, []int64{}
		var wanted []*telegram.RefreshedMessage
		for _, item := range items {
			if item.Have == haveHere {
				picked.present = append(picked.present, item.MessageID)
				continue
			}
			picked.queued = append(picked.queued, item.MessageID)
			wanted = append(wanted, found[item.MessageID])
		}
		if len(wanted) == 0 {
			return nil
		}
		// Oldest first, the order they were posted in.
		slices.SortFunc(wanted, func(a, b *telegram.RefreshedMessage) int { return a.Message.ID - b.Message.ID })
		if fresh := wanted[0].Dialog; fresh != nil && fresh.ID == dialog.ID {
			dialog.Name, dialog.Username = fresh.Name, fresh.Username
		}
		var name string
		if name, picked.added, err = a.queueExplicitMessages(ctx, session, dialog, wanted, epoch); name != "" {
			picked.name = name
		}
		return err
	})
	return picked, err
}

func pickedMessages(w http.ResponseWriter, r *http.Request) (groupID string, ids []int, ok bool) {
	groupID = r.PathValue("id")
	var body struct {
		MessageIDs []int `json:"messageIds"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON body")
		return "", nil, false
	}
	slices.Sort(body.MessageIDs)
	ids = slices.Compact(body.MessageIDs)
	if _, err := strconv.ParseInt(groupID, 10, 64); err != nil || len(ids) == 0 || len(ids) > viewMaxPick || ids[0] <= 0 || ids[len(ids)-1] > 1<<31-1 {
		writeJSONError(w, http.StatusBadRequest, "Provide 1 to "+strconv.Itoa(viewMaxPick)+" messageIds")
		return "", nil, false
	}
	return groupID, ids, true
}

// POST /api/telegram/{id}/have {messageIds:[…]} looks up the library's files
// of messages that were downloaded after their page was read.
func (a *App) handleTelegramHave(w http.ResponseWriter, r *http.Request) {
	groupID, ids, ok := pickedMessages(w, r)
	if !ok {
		return
	}
	cfg, err := a.config.Load(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	items := make([]viewItem, len(ids))
	for i, id := range ids {
		items[i].MessageID = int64(id)
	}
	if err := a.markHave(r.Context(), viewGroupID(cfg, groupID), items); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "database query failed")
		return
	}
	files := map[string]*viewFile{}
	for _, item := range items {
		if item.File != nil {
			files[strconv.FormatInt(item.MessageID, 10)] = item.File
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}
