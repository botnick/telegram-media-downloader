package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tg"
)

func (a *App) monitorFilter(ctx context.Context, accountID string, message *tg.Message, updates tg.UpdatesClass) (engine.Target, bool, error) {
	cfg, err := a.config.Load(ctx)
	if err != nil {
		return engine.Target{}, false, err
	}
	return a.monitorFilterConfig(ctx, cfg, accountID, message, updates)
}

func (a *App) monitorFilterConfig(ctx context.Context, cfg map[string]any, accountID string, message *tg.Message, updates tg.UpdatesClass) (engine.Target, bool, error) {
	target, reason, err := a.monitorVerdict(ctx, cfg, accountID, message, updates)
	return target, err == nil && reason == "", err
}

// monitorVerdict decides whether a message is downloaded: an empty reason
// accepts it, otherwise reason is one of the reject… codes.
func (a *App) monitorVerdict(ctx context.Context, cfg map[string]any, accountID string, message *tg.Message, updates tg.UpdatesClass) (engine.Target, string, error) {
	media, err := telegram.MessageAttachment(message)
	if err != nil {
		return engine.Target{}, "", err
	}
	var rawID string
	switch peer := message.PeerID.(type) {
	case *tg.PeerChannel:
		rawID = strconv.FormatInt(peer.ChannelID, 10)
	case *tg.PeerChat:
		rawID = strconv.FormatInt(peer.ChatID, 10)
	case *tg.PeerUser:
		rawID = strconv.FormatInt(peer.UserID, 10)
	}
	groups, _ := cfg["groups"].([]any)
	var group map[string]any
	// Prefer an exact marked ID over historical unsigned IDs.
	for _, raw := range groups {
		g, ok := raw.(map[string]any)
		if ok && toString(g["id"]) == media.GroupID {
			group = g
			break
		}
	}
	if group == nil {
		for _, raw := range groups {
			g, ok := raw.(map[string]any)
			if ok && toString(g["id"]) == rawID {
				group = g
				break
			}
		}
	}
	if group == nil || (group["enabled"] != true && engine.Origin(ctx) != "history" && engine.Origin(ctx) != "url" && engine.Origin(ctx) != "stories") || group["suspended"] == true || chatCompleted(group) {
		return engine.Target{}, rejectOff, nil
	}
	if pin := toString(group["monitorAccount"]); pin != "" && pin != accountID {
		return engine.Target{}, rejectOff, nil
	}
	if peer := toString(group["ownerPeerId"]); peer != "" && peer != "local" {
		var raw string
		err := a.db.Reader.QueryRowContext(ctx, `SELECT value FROM kv WHERE key='peer_id'`).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return engine.Target{}, "", err
		}
		var self string
		if err == nil {
			if err = json.Unmarshal([]byte(raw), &self); err != nil {
				return engine.Target{}, "", err
			}
		}
		if self != peer {
			away, err := a.peerAway(ctx, cfg, peer)
			if err != nil || !away {
				return engine.Target{}, rejectOff, err
			}
		}
	}
	// An explicit message link selects its media regardless of subscription
	// filters. Account pinning, suspension and peer ownership still apply.
	if engine.Origin(ctx) == "url" || engine.Origin(ctx) == "stories" {
		return engine.Target{ID: toString(group["id"]), Name: toString(group["name"])}, "", nil
	}
	if channel := commentsChannelID(toString(group["commentsOf"])); channel != 0 && isAutomaticForward(message, channel) {
		return engine.Target{}, rejectComments, nil
	}
	if has, err := a.peerHas(ctx, cfg, media); err != nil || has {
		return engine.Target{}, rejectPeer, err
	}
	filters, _ := group["filters"].(map[string]any)
	key := media.FilterKey()
	if filters[key] == false || (key == "stickers" && filters[key] != true) {
		return engine.Target{}, rejectType, nil
	}
	if oversized(cfg, key, media, toString(group["id"])) {
		return engine.Target{}, rejectSizeLimit, nil
	}
	users, _ := group["trackUsers"].(map[string]any)
	if users["enabled"] == true && users["mode"] != "all" {
		sender := ""
		if peer, ok := message.FromID.(*tg.PeerUser); ok {
			sender = strconv.FormatInt(peer.UserID, 10)
		}
		username := ""
		var entities []tg.UserClass
		switch u := updates.(type) {
		case *tg.Updates:
			entities = u.Users
		case *tg.UpdatesCombined:
			entities = u.Users
		}
		for _, entity := range entities {
			if user, ok := entity.(*tg.User); ok && strconv.FormatInt(user.ID, 10) == sender {
				username = user.Username
				break
			}
		}
		tracked := false
		for _, value := range []any{users["users"], cfg["globalTrackedUsers"]} {
			list, _ := value.([]any)
			for _, raw := range list {
				if u, ok := raw.(map[string]any); ok {
					if sender != "" && toString(u["id"]) == sender || username != "" && strings.EqualFold(strings.TrimPrefix(toString(u["username"]), "@"), username) {
						tracked = true
					}
				}
			}
		}
		if users["mode"] == "whitelist" && !tracked || users["mode"] == "blacklist" && tracked {
			return engine.Target{}, rejectSender, nil
		}
	}
	topics, _ := group["topics"].(map[string]any)
	if reply, ok := message.ReplyTo.(*tg.MessageReplyHeader); ok && reply.ForumTopic && topics["enabled"] == true {
		topic := reply.ReplyToMsgID
		if reply.ReplyToTopID != 0 {
			topic = reply.ReplyToTopID
		}
		listed := false
		ids, _ := topics["ids"].([]any)
		for _, id := range ids {
			if int(number(id, 0)) == topic {
				listed = true
				break
			}
		}
		if topics["mode"] == "whitelist" && !listed || topics["mode"] == "blacklist" && listed {
			return engine.Target{}, rejectTopic, nil
		}
	}
	if reason := a.rulesReject(ctx, group, accountID, media, message); reason != "" {
		return engine.Target{}, reason, nil
	}
	return engine.Target{ID: toString(group["id"]), Name: toString(group["name"])}, "", nil
}

// oversized applies diskManagement.maxVideoSize / maxImageSize (#131).
// Videos and photos sent as files count too. Explicit links and stories
// return before this check, so a user can still fetch one big file on purpose.
func oversized(cfg map[string]any, key string, media telegram.Attachment, groupID string) bool {
	dm, _ := cfg["diskManagement"].(map[string]any)
	if dm == nil || media.Identity.Size <= 0 {
		return false
	}
	if ids, ok := dm["sizeLimitExemptGroups"].([]any); ok {
		for _, raw := range ids {
			if id, ok := raw.(string); ok && id != "" && (id == groupID || id == media.GroupID) {
				return false
			}
		}
	}
	mime := strings.ToLower(media.Facts.Mime)
	var limit int64
	switch {
	case key == "videos" || key == "files" && strings.HasPrefix(mime, "video/"):
		limit = parseDiskSize(dm["maxVideoSize"])
	case key == "photos" || key == "files" && strings.HasPrefix(mime, "image/"):
		limit = parseDiskSize(dm["maxImageSize"])
	}
	return limit > 0 && media.Identity.Size > limit
}

// commentsChannelID reads a marked channel id (-100…) or 0.
func commentsChannelID(marked string) int64 {
	id, err := strconv.ParseInt(marked, 10, 64)
	if err != nil || id >= -1000000000000 {
		return 0
	}
	return -1000000000000 - id
}

// isAutomaticForward reports the copy of a channel post that Telegram puts
// in the channel's discussion group, so comments can be read under it. A
// comments chat (#141) downloads the comments, not the posts again.
func isAutomaticForward(message *tg.Message, channel int64) bool {
	fwd, ok := message.GetFwdFrom()
	if !ok || fwd.ChannelPost == 0 {
		return false
	}
	from, ok := fwd.FromID.(*tg.PeerChannel)
	if !ok || from.ChannelID != channel {
		return false
	}
	saved, ok := fwd.SavedFromPeer.(*tg.PeerChannel)
	return ok && saved.ChannelID == channel
}
