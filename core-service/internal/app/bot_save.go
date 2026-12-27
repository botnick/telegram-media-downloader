package app

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/botapi"
	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// Send it to the bot: the owner forwards a post, pastes a link or drops a
// file in the chat with the alert bot, and the accounts of this install
// download it. The bot itself only reads the messages, so its size limits do
// not apply. Only the chat that was connected is listened to.

const (
	savePollFor   = 20 * time.Second // below the 25 s limit of the HTTP client
	saveAlbumWait = time.Second      // the rest of an album arrives by then
	saveTrackFor  = 24 * time.Hour
	saveMaxLinks  = 20 // in one message
)

// setSaveLocked switches saving on or off. Messages from before that are not
// for it.
func (s *alertService) setSaveLocked(on bool) {
	on = on && s.state.ChatID > 0 // in a group anybody could send
	if on && !s.state.Save {
		s.state.SaveSince = s.now().Add(-5 * time.Minute).Unix() // the clocks may differ
	}
	s.state.Save, s.state.SaveError = on, ""
	s.pokeSaveLocked()
}

func (s *alertService) pokeSaveLocked() {
	if s.stopPoll != nil {
		s.stopPoll()
	}
	select {
	case s.saveWake <- struct{}{}:
	default:
	}
}

// runSaves reads the bot's messages while saving is on.
func (s *alertService) runSaves(ctx context.Context) {
	var token string
	var offset int64
	failures := 0
	for ctx.Err() == nil {
		s.mu.Lock()
		if s.pending != nil && s.now().After(s.pending.expires) {
			s.pending = nil
		}
		ready := s.state.linked() && s.state.Save && (s.pending == nil || s.pending.username != s.state.BotUsername)
		if s.state.Token != token {
			token, offset = s.state.Token, 0
		}
		poll, stop := context.WithCancel(ctx)
		s.stopPoll = stop
		s.mu.Unlock()
		wait := time.Minute
		if ready {
			next, err := s.pollSaves(poll, ctx, offset)
			offset, wait = next, 0
			if err != nil && poll.Err() == nil {
				failures++
				wait = min(5*time.Second<<min(failures-1, 6), 5*time.Minute)
				var answer *botapi.Error
				if errors.As(err, &answer) {
					wait = max(wait, answer.RetryAfter, time.Minute)
				}
			} else {
				failures = 0
			}
			s.noteSaveError(ctx, err, failures)
		}
		stop()
		if wait > 0 {
			select {
			case <-ctx.Done():
			case <-s.saveWake:
				failures = 0
			case <-time.After(wait):
			}
		}
	}
}

// noteSaveError shows a lasting problem in the settings; one lost connection
// is none.
func (s *alertService) noteSaveError(ctx context.Context, err error, failures int) {
	message := ""
	var answer *botapi.Error
	if errors.As(err, &answer) || failures >= 3 {
		message = err.Error()
	} else if failures > 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.SaveError == message || !s.state.Save {
		return
	}
	if message != "" {
		s.logf("the bot's messages cannot be read: %s", message)
	}
	s.state.SaveError = message
	_ = s.saveLocked(ctx)
}

// pollSaves waits for messages and handles them. poll ends the waiting only:
// what has arrived is still dealt with under ctx.
func (s *alertService) pollSaves(poll, ctx context.Context, offset int64) (int64, error) {
	s.mu.Lock()
	sealed, chat, since, lang := s.state.Token, s.state.ChatID, s.state.SaveSince, s.state.Lang
	s.mu.Unlock()
	token, err := s.openToken(ctx, sealed)
	if err != nil {
		return offset, err
	}
	client, err := s.client(ctx, token)
	if err != nil {
		return offset, err
	}
	updates, err := client.Updates(poll, offset, savePollFor)
	if err != nil {
		return offset, err
	}
	s.setMenu(ctx, client, sealed, chat, lang)
	var messages []botapi.Message
	take := func(updates []botapi.Update) (album bool) {
		for _, u := range updates {
			offset = max(offset, u.ID+1)
			if u.Message != nil && u.Message.Chat.ID == chat && u.Message.Date >= since {
				messages = append(messages, *u.Message)
				album = album || u.Message.AlbumID != ""
			}
			if p := u.Press; p != nil && p.From.ID == chat && p.Message != nil && p.Message.Chat.ID == chat {
				s.pressed(ctx, client, token, chat, lang, *p)
			}
		}
		return album
	}
	for album := take(updates); album; {
		select {
		case <-ctx.Done():
			return offset, ctx.Err()
		case <-time.After(saveAlbumWait):
		}
		updates, err := client.Updates(ctx, offset, 0)
		if err != nil {
			break // it is asked for again after this
		}
		album = take(updates)
	}
	for _, request := range saveRequests(messages) {
		if request.ask != "" {
			s.answer(ctx, token, func(ctx context.Context, client botapi.Client) error {
				return s.sendHits(ctx, client, chat, lang, request.replyTo, request.ask, 0)
			})
			continue
		}
		s.saveRequest(ctx, client, chat, lang, request)
	}
	return offset, nil
}

// saveRequest is one thing to download: messages of one chat, or files that
// are only in the chat with the bot (the dates tell which).
type saveRequest struct {
	replyTo int64
	chat    string
	ids     []int
	single  bool // only these, not the album they are in
	dates   []int64
	help    bool
	ask     string // what to look for in the library
	bad     bool   // a Telegram link that names no message
}

var telegramLinkText = regexp.MustCompile(`(?i)(?:https?://|tg://|\b)(?:t\.me|telegram\.me|telegram\.dog|resolve\?|privatepost\?)[^\s<>"']*`)

func saveRequests(messages []botapi.Message) []saveRequest {
	var out []saveRequest
	albums := map[string]int{} // album → its place in out
	for _, m := range messages {
		join := func(request saveRequest) {
			request.replyTo = m.ID
			if m.AlbumID != "" {
				if at, ok := albums[m.AlbumID]; ok && out[at].chat == request.chat {
					out[at].ids = append(out[at].ids, request.ids...)
					out[at].dates = append(out[at].dates, request.dates...)
					return
				}
				albums[m.AlbumID] = len(out)
			}
			out = append(out, request)
		}
		if o := m.Origin; m.HasMedia() && o != nil && o.Type == "channel" && o.MessageID > 0 {
			chat := strconv.FormatInt(o.Chat.ID, 10)
			join(saveRequest{chat: chat, ids: []int{int(o.MessageID)}, dates: []int64{m.Date}})
			continue
		}
		if m.HasMedia() {
			join(saveRequest{dates: []int64{m.Date}})
			continue
		}
		links := telegramLinkText.FindAllString(m.Text, saveMaxLinks)
		for _, e := range m.Entities {
			if e.URL != "" && telegramLinkText.MatchString(e.URL) && len(links) < saveMaxLinks {
				links = append(links, e.URL)
			}
		}
		if len(links) == 0 {
			ask := ""
			if m.Origin == nil { // not a post that has only text
				ask = askedFor(m.Text)
			}
			out = append(out, saveRequest{replyTo: m.ID, ask: ask, help: ask == ""})
			continue
		}
		for i, text := range links {
			links[i] = strings.TrimRight(text, ".,;:!?)]}»”’")
		}
		slices.Sort(links)
		for _, text := range slices.Compact(links) {
			link, err := telegram.ParseMessageLink(text)
			request := saveRequest{replyTo: m.ID, chat: link.ChatRef, ids: []int{link.MessageID}, bad: err != nil}
			if u, err := url.Parse(text); err == nil {
				request.single = u.Query().Has("single")
			}
			out = append(out, request)
		}
	}
	return out
}

func (s *alertService) saveRequest(ctx context.Context, client botapi.Client, chat int64, lang string, request saveRequest) {
	reply := func(key string, args ...string) int64 {
		id, err := client.Reply(ctx, chat, request.replyTo, alertText(lang, key, args...))
		if err != nil && ctx.Err() == nil {
			s.logf("answer not delivered: %v", err)
		}
		return id
	}
	if request.help {
		reply("save_help")
		return
	}
	if request.bad {
		reply("save_link")
		return
	}
	a := s.app
	picked, err := pickedFiles{}, errNotSentFromHere
	if request.chat != "" {
		picked, err = a.queuePicked(ctx, request.chat, func(session *engine.MessageSession, dialog telegram.Dialog) ([]*telegram.RefreshedMessage, error) {
			return readPosts(session, dialog, request.ids, request.single)
		})
	}
	if err != nil && len(request.dates) > 0 && ctx.Err() == nil {
		// No account reads the chat it was forwarded from, or it says nothing
		// of where it came from. The copy sent to the bot is good as well.
		first := err
		if picked, err = s.pickSent(ctx, request.dates); err != nil && request.chat != "" {
			err = first
		}
	}
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		wait, flood := tgerr.AsFloodWait(err)
		switch {
		case flood:
			reply("save_flood", "minutes", strconv.Itoa(int(wait.Minutes())+1))
		case errors.Is(err, errViewGone):
			reply("save_gone")
		case errors.Is(err, errChatCompleted):
			reply("save_completed")
		case errors.Is(err, errNoAccounts), errors.Is(err, errNoAPICredentials):
			reply("save_no_account")
		case errors.Is(err, errPurgePending), errors.Is(err, errShuttingDown), telegram.Transient(err), errors.Is(err, context.DeadlineExceeded):
			reply("save_later")
		case request.chat == "":
			reply("save_no_copy")
		default:
			a.logf("sent to the bot: %v", err)
			reply("save_unreadable")
		}
		return
	}
	n := strconv.Itoa
	switch {
	case len(picked.present)+len(picked.queued) == 0:
		reply("save_empty")
	case len(picked.queued) == 0:
		reply("save_have", "count", n(len(picked.present)), "name", truncateRunes(picked.name, 60))
	default:
		if id := reply("save_queued", "count", n(len(picked.queued)), "name", truncateRunes(picked.name, 60)); id != 0 {
			a.ambientWG.Add(1)
			go func() { defer a.ambientWG.Done(); s.followSave(ctx, client, chat, id, lang, picked) }()
		}
	}
}

// readPosts reads the messages with media, and the rest of an album when a
// link or a post is part of one.
func readPosts(session *engine.MessageSession, dialog telegram.Dialog, ids []int, single bool) ([]*telegram.RefreshedMessage, error) {
	var near []int
	for _, id := range ids {
		for i := max(1, id-9); i <= id+9; i++ {
			if i == id || !single {
				near = append(near, i)
			}
		}
	}
	slices.Sort(near)
	near = slices.Compact(near)
	var read []*telegram.RefreshedMessage
	for part := range slices.Chunk(near, 100) {
		messages, err := session.ReadBatch(dialog, part)
		if err != nil {
			return nil, err
		}
		read = append(read, messages...)
	}
	albums := map[int64]bool{}
	found := false
	for _, m := range read {
		if slices.Contains(ids, m.Message.ID) {
			found = true
			if m.Message.GroupedID != 0 {
				albums[m.Message.GroupedID] = true
			}
		}
	}
	if !found {
		return nil, errViewGone
	}
	return slices.DeleteFunc(read, func(m *telegram.RefreshedMessage) bool {
		return !slices.Contains(ids, m.Message.ID) && (single || !albums[m.Message.GroupedID])
	}), nil
}

// pickSent finds the files in the sender's own chat with the bot, where one
// of the accounts sent them from. The two sides number messages differently,
// but agree on the time.
func (s *alertService) pickSent(ctx context.Context, dates []int64) (pickedFiles, error) {
	s.mu.Lock()
	bot := "@" + s.state.BotUsername
	s.mu.Unlock()
	return s.app.queuePicked(ctx, bot, func(session *engine.MessageSession, dialog telegram.Dialog) ([]*telegram.RefreshedMessage, error) {
		page, err := session.Page(dialog, telegram.HistoryRequest{Limit: 100})
		if err != nil {
			return nil, err
		}
		var ids []int
		for _, raw := range page.Messages {
			if m, ok := raw.(*tg.Message); ok && m.Out && m.Media != nil && slices.Contains(dates, int64(m.Date)) {
				ids = append(ids, m.ID)
			}
		}
		if len(ids) == 0 {
			return nil, errNotSentFromHere
		}
		return session.ReadBatch(dialog, ids)
	})
}

// errNotSentFromHere lets the next account have a look.
var errNotSentFromHere = errors.New("not sent by this account")

// followSave turns "Downloading…" into what came of it.
func (s *alertService) followSave(ctx context.Context, client botapi.Client, chat, message int64, lang string, picked pickedFiles) {
	started := time.Now()
	for time.Since(started) < saveTrackFor {
		pause := s.saveCheck
		if time.Since(started) > 5*time.Minute {
			pause *= 10
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		items := make([]viewItem, len(picked.queued))
		for i, id := range picked.queued {
			items[i].MessageID = id
		}
		if err := s.app.markHave(ctx, picked.groupID, items); err != nil {
			continue
		}
		var size int64
		waiting, saved := 0, 0
		for _, item := range items {
			switch item.Have {
			case haveQueued:
				waiting++
			case haveHere:
				saved++
				size += item.File.Size
			}
		}
		if waiting > 0 {
			continue
		}
		name := truncateRunes(picked.name, 60)
		text := alertText(lang, "save_done", "count", strconv.Itoa(saved), "name", name, "size", formatBytes(size))
		if failed := len(items) - saved; failed > 0 {
			text = alertText(lang, "save_failed", "failed", strconv.Itoa(failed), "count", strconv.Itoa(len(items)), "name", name)
		}
		for try := 0; try < 5; try++ {
			err := client.Edit(ctx, chat, message, text)
			var answer *botapi.Error
			if err == nil || errors.As(err, &answer) && answer.RetryAfter == 0 {
				return
			}
			delay := 10 * time.Second
			if answer != nil {
				delay = answer.RetryAfter
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
		}
		return
	}
}
