package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/botnick/telegram-media-downloader/core-service/internal/version"
)

// The save endpoints are what the browser button, the share menu of a phone
// and shortcuts talk to. A post goes in as text that holds its link, or as a
// chat and message numbers; the rest of its album comes along.
func registerSaveRoutes(mux *http.ServeMux, a *App) {
	mux.Handle("GET /api/save", a.requireAdmin(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": version.AppVersion})
	})))
	mux.Handle("GET /api/extension.zip", a.requireAdmin(http.HandlerFunc(a.handleExtension)))
	mux.HandleFunc("GET /save.user.js", a.handleUserscript)
	mux.HandleFunc("GET /save.plugin", a.handlePlugin)
	mux.Handle("POST /api/save", a.requireAdmin(http.HandlerFunc(a.handleSave)))
	mux.Handle("POST /api/save/have", a.requireAdmin(http.HandlerFunc(a.handleSaveHave)))
}

var errNoLink = errors.New("No link to a Telegram post in this text")

// postInText finds the first link to a post. Apps share a title or a comment
// along with the link.
func postInText(text string) (chat string, message int, single bool, err error) {
	err = errNoLink
	for _, found := range telegramLinkText.FindAllString(text, saveMaxLinks) {
		found = strings.TrimRight(found, ".,;:!?)]}»”’")
		link, parseErr := telegram.ParseMessageLink(found)
		if parseErr != nil {
			if errors.Is(err, errNoLink) {
				err = parseErr
			}
			continue
		}
		if u, urlErr := url.Parse(found); urlErr == nil {
			single = u.Query().Has("single")
		}
		return link.ChatRef, link.MessageID, single, nil
	}
	return "", 0, false, err
}

func validChatRef(chat string) bool {
	if name, ok := strings.CutPrefix(chat, "@"); ok {
		return len(name) >= 4 && len(name) <= 32 && strings.IndexFunc(name, func(r rune) bool {
			return r != '_' && (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z')
		}) < 0
	}
	id, err := strconv.ParseInt(chat, 10, 64)
	return err == nil && id != 0
}

func readPostIDs(chat string, ids []int) ([]int, bool) {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	return ids, validChatRef(chat) && len(ids) > 0 && len(ids) <= viewMaxPick && ids[0] > 0 && ids[len(ids)-1] <= 1<<31-1
}

func (a *App) handleSave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL        string `json:"url"`
		Chat       string `json:"chat"`
		MessageIDs []int  `json:"messageIds"`
		Single     bool   `json:"single"`
		Date       int64  `json:"date"` // of the first message, in unix seconds
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	chat, ids, single := body.Chat, body.MessageIDs, body.Single
	if chat == "" {
		ref, message, one, err := postInText(body.URL)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "NO_LINK"})
			return
		}
		chat, ids, single = ref, []int{message}, one
	}
	ids, ok := readPostIDs(chat, ids)
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "Provide url, or chat and messageIds")
		return
	}
	picked, err := a.queuePicked(r.Context(), chat, func(session *engine.MessageSession, dialog telegram.Dialog) ([]*telegram.RefreshedMessage, error) {
		posts, err := readPosts(session, dialog, ids, single)
		if err != nil || body.Date == 0 {
			return posts, err
		}
		// Accounts number the messages of private chats and small groups
		// each in their own way.
		for _, m := range posts {
			if slices.Contains(ids, m.Message.ID) && int64(m.Message.Date) == body.Date {
				return posts, nil
			}
		}
		return nil, errNotSentFromHere
	})
	switch {
	case errors.Is(err, errShuttingDown):
		writeJSONError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, errNotSentFromHere), body.Date != 0 && errors.Is(err, errViewGone):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "No connected account has this message", "code": "OTHER_ACCOUNT"})
	case errors.Is(err, errViewGone):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "This post does not exist (any more)", "code": "GONE"})
	case err != nil:
		a.writeViewError(w, r, err)
	case len(picked.present)+len(picked.queued) == 0:
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "There is no file in this post", "code": "NO_MEDIA"})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"success": true, "chat": picked.groupID, "name": picked.name, "queued": picked.queued, "present": picked.present})
	}
}

// POST /api/save/have {chat, messageIds} says which posts are in the library
// or on their way. It asks the database only, never Telegram.
func (a *App) handleSaveHave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Chat       string `json:"chat"`
		MessageIDs []int  `json:"messageIds"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON body")
		return
	}
	ids, ok := readPostIDs(body.Chat, body.MessageIDs)
	if !ok {
		writeJSONError(w, http.StatusBadRequest, "Provide chat and messageIds")
		return
	}
	cfg, err := a.config.Load(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Internal error")
		return
	}
	here, waiting := []int64{}, []int64{}
	// A chat by name that is not in the settings has no files either.
	if chat := viewGroupID(cfg, body.Chat); !strings.HasPrefix(chat, "@") {
		items := make([]viewItem, len(ids))
		for i, id := range ids {
			items[i].MessageID = int64(id)
		}
		if err := a.markHave(r.Context(), chat, items); err != nil {
			writeJSONError(w, http.StatusInternalServerError, "Internal error")
			return
		}
		for _, item := range items {
			switch item.Have {
			case haveHere:
				here = append(here, item.MessageID)
			case haveQueued:
				waiting = append(waiting, item.MessageID)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"here": here, "waiting": waiting})
}
