package app

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tg"
)

const (
	rulesTestMessages = 200
	rulesTestTextLen  = 200
	rulesTestTimeout  = time.Minute
)

type rulesTestItem struct {
	ID         int    `json:"id"`
	Date       int    `json:"date"`
	Type       string `json:"type"`
	Name       string `json:"name,omitempty"` // absent when Telegram sent none
	Size       int64  `json:"size"`
	DurationMs int64  `json:"durationMs,omitempty"`
	Text       string `json:"text,omitempty"`
	Reactions  int    `json:"reactions,omitempty"`
	Pass       bool   `json:"pass"`
	Reason     string `json:"reason,omitempty"`
}

// handleRulesTest shows what a chat's rules would do with its latest
// messages. The body may carry rules and filters that are not saved yet.
// Nothing is downloaded, forwarded or stored.
func (a *App) handleRulesTest(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	var body map[string]any
	if err := decodeBody(w, r, &body); err != nil {
		return
	}
	rules, err := normalizedRules(body["rules"])
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), rulesTestTimeout)
	defer cancel()
	cfg, err := a.config.Load(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "config read failed")
		return
	}
	group := map[string]any{}
	if saved := urlGroup(cfg, id); saved != nil {
		group = maps.Clone(saved)
	}
	accounts := []string{toString(group["monitorAccount"])}
	if accounts[0] == "" {
		list, _ := cfg["accounts"].([]any)
		for _, raw := range list {
			if account, ok := raw.(map[string]any); ok && account["disabled"] != true {
				accounts = append(accounts, toString(account["id"]))
			}
		}
	}
	// Only the message is judged here, not whether the chat is switched on.
	for _, key := range []string{"suspended", "completed", "completedAt", "monitorAccount", "ownerPeerId"} {
		delete(group, key)
	}
	filters := normalizedGroupFilters(group["filters"])
	if unsaved, ok := body["filters"].(map[string]any); ok {
		maps.Copy(filters, unsaved)
	}
	group["filters"] = filters
	if _, sent := body["rules"]; sent {
		group["rules"] = rules
	}

	defer a.startHistoryDrain(true)
	session, dialog, page, err := a.openRulesTest(ctx, id, accounts)
	if err != nil {
		writeRulesTestError(w, err)
		return
	}
	defer session.Close()
	group["id"], group["name"] = dialog.ID, dialog.Name
	cfg = maps.Clone(cfg)
	cfg["groups"] = []any{group}
	ctx = engine.WithOrigin(ctx, "history")
	scanned, passed, items := 0, 0, []rulesTestItem{}
	for {
		a.albums.page(page.Messages, page.Done)
		for _, raw := range page.Messages {
			scanned++
			message, ok := raw.(*tg.Message)
			if !ok {
				continue
			}
			media, err := telegram.MessageAttachment(message)
			if err != nil {
				continue
			}
			_, reason, err := a.monitorVerdict(ctx, cfg, session.AccountID, message, page.Entities)
			if err != nil {
				writeRulesTestError(w, err)
				return
			}
			text := message.Message
			if text == "" {
				text = a.albums.known(media.GroupID, message)
			}
			item := rulesTestItem{ID: message.ID, Date: message.Date, Type: media.FilterKey(), Size: media.Identity.Size, DurationMs: media.Facts.DurationMs, Pass: reason == "", Reason: reason, Reactions: a.albums.likes(media.GroupID, message)}
			if short := []rune(text); len(short) > rulesTestTextLen {
				text = string(short[:rulesTestTextLen]) + "…"
			}
			item.Text = text
			if !generatedName(media) {
				item.Name = media.Name
			}
			if item.Pass {
				passed++
			}
			items = append(items, item)
		}
		if page.Done || len(page.Messages) == 0 || scanned >= rulesTestMessages {
			break
		}
		page, err = session.Page(dialog, telegram.HistoryRequest{OffsetID: page.NextOffset, Limit: min(100, rulesTestMessages-scanned)})
		if err != nil {
			writeRulesTestError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"scanned": scanned, "media": len(items), "passed": passed, "items": items})
}

// openRulesTest finds an account that can read the chat and its newest page.
func (a *App) openRulesTest(ctx context.Context, id string, accounts []string) (*engine.MessageSession, telegram.Dialog, telegram.HistoryPage, error) {
	a.monitorOp.Lock()
	err := a.startTelegramEngine(ctx, false)
	a.monitorOp.Unlock()
	if err != nil {
		return nil, telegram.Dialog{}, telegram.HistoryPage{}, err
	}
	var first error
	for _, account := range accounts {
		session, err := a.monitor.OpenHistory(ctx, account)
		if err == nil {
			var dialog telegram.Dialog
			var page telegram.HistoryPage
			if dialog, err = session.Resolve(id); err == nil {
				if page, err = session.Page(dialog, telegram.HistoryRequest{Limit: 100}); err == nil {
					return session, dialog, page, nil
				}
			}
			session.Close()
		}
		if first == nil {
			first = err
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, telegram.Dialog{}, telegram.HistoryPage{}, first
}

func writeRulesTestError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errNoAPICredentials), errors.Is(err, errNoAccounts):
		writeJSONError(w, http.StatusConflict, err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		writeJSONError(w, http.StatusGatewayTimeout, "Telegram did not answer in time")
	default:
		writeJSONError(w, http.StatusBadGateway, err.Error())
	}
}
