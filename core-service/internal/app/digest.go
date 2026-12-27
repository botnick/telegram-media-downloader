package app

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/botnick/telegram-media-downloader/core-service/internal/botapi"
)

// Once a day the bot sums up the chats a person chose, one message for each,
// at the time of the daily summary. It runs beside the alerts: a model on this
// server may write for minutes.

const (
	digestLate   = 6 * time.Hour // a server that was off sends them this late
	digestFew    = 5             // messages that are worth no summary; they count for the next day
	digestMost   = 7 * 24 * time.Hour
	digestChats  = 50
	digestAgain  = 10 * time.Minute // after a model or Telegram did not answer
	digestLength = 3900             // of 4096
)

// chatDigest is a chat that is summed up.
type chatDigest struct {
	From int64  `json:"from"` // unix seconds: what came before was told
	Day  string `json:"day"`  // last looked at
}

var digestLanguages = map[string]string{"en": "English", "th": "Thai", "id": "Indonesian", "zh-CN": "Simplified Chinese"}

func (s *alertService) digestDueLocked() (now, due time.Time, day string) {
	now = s.now().In(assistantZone(s.state.Timezone))
	due, day = lastDue(now, s.state.DailyTime)
	return now, due, day
}

// setDigestLocked switches the summary of a chat on, from the last time that
// has passed, or off.
func (s *alertService) setDigestLocked(chat string, on bool) {
	if !on {
		delete(s.state.Digests, chat)
		return
	}
	if _, already := s.state.Digests[chat]; already || len(s.state.Digests) >= digestChats {
		return
	}
	if s.state.Digests == nil {
		s.state.Digests = map[string]chatDigest{}
	}
	_, due, day := s.digestDueLocked()
	s.state.Digests[chat] = chatDigest{From: due.Unix(), Day: day}
}

// digestView lists the chats that keep their messages, and those chosen.
func (s *alertService) digestView(ctx context.Context) []map[string]any {
	out := []map[string]any{}
	config, err := s.app.config.Load(ctx)
	if err != nil {
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, group := range configuredGroups(config) {
		_, on := s.state.Digests[id]
		if on || group["archiveMessages"] == true {
			name := toString(group["name"])
			if name == "" {
				name = id
			}
			out = append(out, map[string]any{"id": id, "name": name, "on": on})
		}
	}
	slices.SortFunc(out, func(a, b map[string]any) int {
		return strings.Compare(strings.ToLower(a["name"].(string)), strings.ToLower(b["name"].(string)))
	})
	return out
}

func (s *alertService) runDigests(ctx context.Context) {
	ticker := time.NewTicker(alertEvery)
	defer ticker.Stop()
	var rest time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if time.Now().Before(rest) {
			continue
		}
		if err := s.sendDigests(ctx); err != nil && ctx.Err() == nil {
			s.logf("chat summary: %v", err)
			rest = time.Now().Add(digestAgain)
		}
	}
}

// sendDigests sends what is due now. One chat that fails does not keep the
// others waiting; when several do, it is not the chats.
func (s *alertService) sendDigests(ctx context.Context) error {
	if !s.app.assistant.copyState().on() {
		return nil
	}
	s.mu.Lock()
	now, due, day := s.digestDueLocked()
	var chats []string
	if s.state.linked() && s.state.Enabled && now.Sub(due) < digestLate {
		for id, digest := range s.state.Digests {
			if digest.Day < day {
				chats = append(chats, id)
			}
		}
	}
	s.mu.Unlock()
	if len(chats) == 0 {
		return nil
	}
	names, err := s.app.chatNames(ctx)
	if err != nil {
		return err
	}
	slices.SortFunc(chats, func(a, b string) int { return strings.Compare(names[a]+a, names[b]+b) })
	var failed error
	for bad, i := 0, 0; i < len(chats) && bad < 3 && ctx.Err() == nil; i++ {
		if err := s.sendDigest(ctx, chats[i], names[chats[i]], now, day); err != nil {
			failed = cmp.Or(failed, err)
			bad++
		}
	}
	return failed
}

func (s *alertService) sendDigest(ctx context.Context, chat, name string, now time.Time, day string) error {
	s.mu.Lock()
	digest, on := s.state.Digests[chat]
	lang, zone := s.state.Lang, assistantZone(s.state.Timezone)
	s.mu.Unlock()
	if !on {
		return nil
	}
	from, until := max(digest.From, now.Add(-digestMost).Unix()), s.now().Unix()
	done := func(from int64) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, on := s.state.Digests[chat]; !on {
			return nil
		}
		s.state.Digests[chat] = chatDigest{From: from, Day: day}
		return s.saveLocked(ctx)
	}
	var count int
	if err := s.app.db.Reader.QueryRowContext(ctx, `SELECT COUNT(*) FROM tgdl_chat_messages WHERE group_id=? AND service IS NULL AND date>=?`, chat, from).Scan(&count); err != nil {
		return err
	}
	if count < digestFew {
		return done(from)
	}
	var text strings.Builder
	var sources []*assistantHit
	err := s.app.assistant.summarize(ctx, summaryAsk{Chat: chat, From: from, Lang: digestLanguages[lang], zone: zone}, func(kind string, fields map[string]any) {
		switch kind {
		case "sources":
			sources = fields["sources"].([]*assistantHit)
		case "text":
			text.WriteString(fields["text"].(string))
		case "again":
			text.Reset()
		}
	})
	if err != nil {
		return err
	}
	if strings.TrimSpace(text.String()) == "" {
		return done(until)
	}
	config, err := s.app.config.Load(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	_, on = s.state.Digests[chat] // it takes a while; perhaps nobody wants it any more
	on = on && s.state.Enabled
	address, listens := s.state.Address, s.state.Save && s.state.ChatID > 0
	s.mu.Unlock()
	if !on {
		return nil
	}
	if name == "" {
		name = chat
	}
	title := alertText(lang, "digest", "name", truncateRunes(name, 60), "count", strconv.Itoa(count))
	body, links := digestText(title, text.String(), sources, func(h *assistantHit) string {
		if link := telegramMessageLink(h.GroupID, chatUsername(config, h.GroupID), int64(h.ID), 0); link != "" || address == "" {
			return link
		}
		return address + "/#/messages/" + url.PathEscape(h.GroupID) + "?msg=" + strconv.Itoa(h.ID)
	})
	post := botapi.Post{Text: body, Entities: links}
	if listens { // else nobody would hear the button
		post.Buttons = [][]botapi.Button{{{Text: alertText(lang, "digest_stop"), Data: "quiet:" + chat}}}
	}
	err = s.sendWith(ctx, func(client botapi.Client, to int64) error { return client.SendPost(ctx, to, post) })
	var refused *botapi.Error
	if errors.As(err, &refused) && refused.Code == http.StatusBadRequest {
		s.logf("chat summary refused: %v", err) // the same text would be refused again
		err = nil
	}
	if err != nil {
		return err
	}
	return done(until)
}

// digestText makes a message of a summary: a bold title, a dot before every
// point, and its sources as small numbers that lead to the messages.
func digestText(title, summary string, sources []*assistantHit, link func(*assistantHit) string) (string, []botapi.Entity) {
	units := func(text string) int { return len(utf16.Encode([]rune(text))) }
	out := title + "\n"
	entities := []botapi.Entity{{Type: "bold", Length: units(title)}}
	var used []int
	for _, line := range strings.Split(strings.ReplaceAll(summary, "**", ""), "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		for _, dash := range []string{"- ", "* ", "• "} {
			if rest, ok := strings.CutPrefix(line, dash); ok {
				line = "• " + rest
				break
			}
		}
		part, links, last := "\n", []botapi.Entity(nil), 0
		for _, m := range citation.FindAllStringSubmatchIndex(line, -1) {
			part += line[last:m[0]]
			last = m[1]
			for _, number := range strings.Split(line[m[2]:m[3]], ",") {
				n, _ := strconv.Atoi(strings.TrimSpace(number))
				if n < 1 || n > len(sources) {
					continue
				}
				address := link(sources[n-1])
				if address == "" {
					continue
				}
				if !slices.Contains(used, n) {
					used = append(used, n)
				}
				label := "[" + strconv.Itoa(slices.Index(used, n)+1) + "]"
				part += " "
				links = append(links, botapi.Entity{Type: "text_link", Offset: units(out + part), Length: len(label), URL: address})
				part += label
			}
		}
		part += line[last:] + "\n"
		if units(out+part) > digestLength || len(entities)+len(links) > 100 { // Telegram takes 100
			break
		}
		out, entities = out+part, append(entities, links...)
	}
	return strings.TrimSpace(out), entities
}

// quiet is the button under a summary that ends them for its chat.
func (s *alertService) quiet(ctx context.Context, chat, lang string) string {
	names, _ := s.app.chatNames(ctx)
	name := names[chat]
	if name == "" {
		name = chat
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setDigestLocked(chat, false)
	if err := s.saveLocked(ctx); err != nil {
		s.logf("save failed: %v", err)
		return alertText(lang, "save_later")
	}
	return alertText(lang, "digest_stopped", "name", truncateRunes(name, 60))
}
