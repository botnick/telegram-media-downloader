package app

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/download"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tg"
)

// Forum-topic folders (#128).
//
// download.folderLayout picks where files go: "chat_type" (default,
// <chat>/<type>/), "chat_topic_type" (<chat>/<topic>/<type>/) or
// "chat_type_topic" (<chat>/<type>/<topic>/). A chat's own folderLayout
// overrides it. Topic layouts only change files from forum topics; other
// chats keep <chat>/<type>/.
//
// Topic names come from Telegram's topic list, cached per chat so a busy
// forum costs one lookup per topicCacheTTL. With the default layout the
// list is never fetched: the catalog then records the topic ID, plus the
// name only when it is already cached.

const (
	topicCacheTTL   = 30 * time.Minute
	topicRetryAfter = 2 * time.Minute
	topicNewRetry   = 15 * time.Second
	// Telegram's General topic of a forum. Its messages carry no topic
	// header, so a message without one in a forum belongs here.
	generalTopicID = 1
)

type topicCacheEntry struct {
	names     map[int64]string
	forum     bool
	fetchedAt time.Time
	triedAt   time.Time
	failed    bool
}

type topicNameCache struct {
	mu      sync.Mutex
	entries map[string]*topicCacheEntry
}

// topicLister lists a forum's topics; tests replace it.
type topicLister func(ctx context.Context, accountID, groupID string) ([]telegram.ForumTopic, error)

func (a *App) listForumTopics(ctx context.Context, accountID, groupID string) ([]telegram.ForumTopic, error) {
	if a.topicListerOverride != nil {
		return a.topicListerOverride(ctx, accountID, groupID)
	}
	if a.monitor == nil {
		return nil, nil
	}
	return a.monitor.ForumTopics(ctx, accountID, groupID)
}

// folderLayout returns the effective layout of a chat.
func folderLayout(cfg map[string]any, groupID string) string {
	if group := configuredGroups(cfg)[groupID]; group != nil {
		if v, _ := group["folderLayout"].(string); download.ValidLayout(v) {
			return v
		}
	}
	dl, _ := cfg["download"].(map[string]any)
	if v, _ := dl["folderLayout"].(string); download.ValidLayout(v) {
		return v
	}
	return download.LayoutChatType
}

// topicEntry returns the cached topic list of a chat, refreshing it when
// fetch is set and it is missing, stale, or lacks wantID. Failed lookups
// are retried at most every topicRetryAfter.
func (a *App) topicEntry(ctx context.Context, accountID, groupID string, wantID int64, fetch bool) *topicCacheEntry {
	c := &a.topicNames
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[string]*topicCacheEntry{}
	}
	e := c.entries[groupID]
	now := time.Now()
	fresh := e != nil && !e.fetchedAt.IsZero() && now.Sub(e.fetchedAt) < topicCacheTTL
	known := e != nil && (wantID == 0 || e.names[wantID] != "")
	// A topic missing from a fresh list is usually brand new: look again,
	// but at most every topicNewRetry. A failed lookup waits topicRetryAfter.
	wait := topicNewRetry
	if e != nil && e.failed {
		wait = topicRetryAfter
	}
	if !fetch || (fresh && known) || (e != nil && now.Sub(e.triedAt) < wait) {
		c.mu.Unlock()
		return e
	}
	if e == nil {
		e = &topicCacheEntry{}
		c.entries[groupID] = e
	}
	e.triedAt = now
	c.mu.Unlock()

	topics, err := a.listForumTopics(ctx, accountID, groupID)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		e.failed = true
		if a.output != nil {
			a.logf("topic folders: topic list unavailable: %v", err)
		}
		return e
	}
	e.failed = false
	names := make(map[int64]string, len(topics))
	for _, t := range topics {
		names[int64(t.ID)] = strings.TrimSpace(t.Name)
	}
	e.names, e.forum, e.fetchedAt = names, len(topics) > 0, time.Now()
	return e
}

// applyTopicFolder sets the topic and folder layout of an item.
func (a *App) applyTopicFolder(ctx context.Context, cfg map[string]any, item *download.Item, message *tg.Message, accountID string) {
	if item == nil || message == nil {
		return
	}
	layout := folderLayout(cfg, item.GroupID)
	item.Layout = layout
	topicLayout := layout != download.LayoutChatType
	topicID := int64(telegram.MessageTopicID(message))
	if topicID == 0 {
		if !topicLayout {
			return
		}
		e := a.topicEntry(ctx, accountID, item.GroupID, 0, true)
		if e == nil || !e.forum {
			return
		}
		topicID = generalTopicID
	}
	item.TopicID = topicID
	if e := a.topicEntry(ctx, accountID, item.GroupID, topicID, topicLayout); e != nil {
		item.TopicName = e.names[topicID]
	}
	if item.TopicName == "" && topicID == generalTopicID {
		item.TopicName = "General"
	}
	if topicLayout {
		item.TopicFolder = a.existingTopicFolder(ctx, item.GroupID, topicID)
	}
	if item.TopicName == "" {
		// Not in Telegram's list right now: keep the last known name.
		_ = a.db.Reader.QueryRowContext(ctx, `SELECT topic_name FROM downloads WHERE group_id=? AND topic_id=? AND topic_name IS NOT NULL ORDER BY id DESC LIMIT 1`, item.GroupID, topicID).Scan(&item.TopicName)
	}
}

// existingTopicFolder returns the topic folder an earlier download of the
// topic used ("<name> (<id>)"), so a renamed topic is not split.
func (a *App) existingTopicFolder(ctx context.Context, groupID string, topicID int64) string {
	var stored string
	if err := a.db.Reader.QueryRowContext(ctx, `SELECT COALESCE(file_path,archive_path) FROM downloads WHERE group_id=? AND topic_id=? AND COALESCE(file_path,archive_path) IS NOT NULL ORDER BY id LIMIT 1`, groupID, topicID).Scan(&stored); err != nil {
		return ""
	}
	suffix := " (" + strconv.FormatInt(topicID, 10) + ")"
	for _, part := range strings.Split(strings.ReplaceAll(stored, "\\", "/"), "/") {
		if strings.HasSuffix(part, suffix) {
			return part
		}
	}
	return ""
}
