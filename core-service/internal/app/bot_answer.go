package app

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/botapi"
)

// The bot answers a question with the assistant (assistant_ask.go): the text,
// the messages it comes from, and a button for each file among them.

const (
	botAnswerMax   = 4000 // of 4096, counted like Telegram does
	botSourcesMost = 8
)

// botQuestion is the question in a text: after /ask, or one that ends with a
// question mark. Other texts look for files.
func botQuestion(text string) (string, bool) {
	if command, rest, _ := strings.Cut(text, " "); command == "/ask" {
		return strings.TrimSpace(rest), true
	}
	if strings.HasPrefix(text, "/") || !strings.Contains(text, " ") && len([]rune(text)) < 8 {
		return "", false
	}
	return text, strings.HasSuffix(text, "?") || strings.HasSuffix(text, "？") || strings.HasSuffix(text, "؟")
}

func (s *alertService) sendAnswer(ctx context.Context, client botapi.Client, chat int64, lang string, to int64, question string) error {
	reply := func(key string) error {
		_, err := client.Reply(ctx, chat, to, alertText(lang, key))
		return err
	}
	if question == "" {
		return reply("ai_empty")
	}
	// The sign that the bot is writing goes away by itself after five seconds.
	busy, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		for busy.Err() == nil {
			_ = client.Busy(busy, chat, "typing")
			select {
			case <-busy.Done():
			case <-time.After(4500 * time.Millisecond):
			}
		}
	}()
	s.mu.Lock()
	zone := assistantZone(s.state.Timezone)
	s.mu.Unlock()
	var text strings.Builder
	var sources []*assistantHit
	none := false
	err := s.app.assistant.answerQuestion(ctx, question, "", zone, func(kind string, fields map[string]any) {
		switch kind {
		case "sources":
			sources = fields["sources"].([]*assistantHit)
		case "text":
			text.WriteString(fields["text"].(string))
		case "again":
			text.Reset()
		case "done":
			none = fields["none"] == true
		}
	})
	stop()
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, errNoAssistant):
		return reply("ai_off")
	case err != nil:
		s.logf("question not answered: %v", err)
		return reply("ai_busy")
	case none:
		return reply("ai_none")
	}
	config, err := s.app.config.Load(ctx)
	if err != nil {
		return err
	}
	body, lines, buttons := botAnswer(text.String(), sources, zone, func(h *assistantHit) string {
		return telegramMessageLink(h.GroupID, chatUsername(config, h.GroupID), int64(h.ID), 0)
	})
	tail := ""
	if len(lines) > 0 {
		tail = "\n\n" + strings.Join(lines, "\n")
	}
	return client.SendPost(ctx, chat, botapi.Post{ReplyTo: to, Text: truncateUnits(body, botAnswerMax-len(tail)) + truncateUnits(tail, botAnswerMax/2), Buttons: buttons})
}

var citation = regexp.MustCompile(`\s*\[(\d+(?:\s*,\s*\d+)*)\]`)

// botAnswer writes the sources an answer names as 1, 2, 3 and lists them
// below it, with a button for each file.
func botAnswer(text string, sources []*assistantHit, zone *time.Location, link func(*assistantHit) string) (body string, lines []string, buttons [][]botapi.Button) {
	var used []int
	body = citation.ReplaceAllStringFunc(strings.ReplaceAll(text, "**", ""), func(found string) string {
		out := ""
		for _, part := range strings.Split(citation.FindStringSubmatch(found)[1], ",") {
			n, _ := strconv.Atoi(strings.TrimSpace(part))
			if n < 1 || n > len(sources) {
				continue
			}
			at := slices.Index(used, n)
			if at < 0 {
				if len(used) == botSourcesMost {
					continue
				}
				at = len(used)
				used = append(used, n)
			}
			out += fmt.Sprintf(" [%d]", at+1)
		}
		return out
	})
	var row []botapi.Button
	for i, n := range used {
		h := sources[n-1]
		who := ""
		if h.SenderName != "" && h.SenderName != h.Chat {
			who = ", " + truncateRunes(h.SenderName, 40)
		}
		line := fmt.Sprintf("[%d] %s%s, %s", i+1, truncateRunes(h.Chat, 40), who, time.Unix(h.Date, 0).In(zone).Format("2006-01-02 15:04"))
		if url := link(h); url != "" {
			line += " " + url
		}
		lines = append(lines, line)
		if h.FileID > 0 {
			if row = append(row, botapi.Button{Text: fmt.Sprintf("📎 %d", i+1), Data: "file:" + strconv.FormatInt(h.FileID, 10)}); len(row) == 4 {
				buttons, row = append(buttons, row), nil
			}
		}
	}
	if len(row) > 0 {
		buttons = append(buttons, row)
	}
	return strings.TrimSpace(body), lines, buttons
}
