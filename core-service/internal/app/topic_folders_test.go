package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/download"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tg"
)

func topicMessage(topic int) *tg.Message {
	m := &tg.Message{ID: 10}
	if topic > 0 {
		m.ReplyTo = &tg.MessageReplyHeader{ForumTopic: true, ReplyToMsgID: topic}
	}
	return m
}

func TestTopicFolderLayoutAndNames(t *testing.T) {
	a, _ := socketTestApp(t)
	ctx := context.Background()
	calls := 0
	topics := []telegram.ForumTopic{{ID: 1, Name: "General"}, {ID: 5, Name: "Cats"}}
	a.topicListerOverride = func(_ context.Context, _, groupID string) ([]telegram.ForumTopic, error) {
		calls++
		if groupID == "-200" {
			return nil, nil // not a forum
		}
		return topics, nil
	}
	global := map[string]any{"download": map[string]any{"folderLayout": "chat_topic_type"}, "groups": []any{
		map[string]any{"id": "-300", "folderLayout": "chat_type"},
	}}
	apply := func(cfg map[string]any, group string, topic int) download.Item {
		item := download.Item{GroupID: group}
		a.applyTopicFolder(ctx, cfg, &item, topicMessage(topic), "")
		return item
	}

	// Default layout: no lookup, topic ID only.
	if it := apply(map[string]any{}, "-100", 5); it.Layout != download.LayoutChatType || it.TopicID != 5 || it.TopicName != "" || calls != 0 {
		t.Fatalf("default layout %+v calls=%d", it, calls)
	}
	// Topic layout: the name is looked up once and cached.
	if it := apply(global, "-100", 5); it.Layout != download.LayoutChatTopicType || it.TopicID != 5 || it.TopicName != "Cats" || calls != 1 {
		t.Fatalf("topic layout %+v calls=%d", it, calls)
	}
	// A message without a topic header in a forum belongs to General.
	if it := apply(global, "-100", 0); it.TopicID != 1 || it.TopicName != "General" || calls != 1 {
		t.Fatalf("general %+v calls=%d", it, calls)
	}
	// Once cached, the default layout records the name too.
	if it := apply(map[string]any{}, "-100", 5); it.TopicName != "Cats" || calls != 1 {
		t.Fatalf("cached name %+v calls=%d", it, calls)
	}
	// A chat that is not a forum keeps <chat>/<type>.
	if it := apply(global, "-200", 0); it.TopicID != 0 || calls != 2 {
		t.Fatalf("plain chat %+v calls=%d", it, calls)
	}
	// A per-chat override wins over the global layout.
	if it := apply(global, "-300", 5); it.Layout != download.LayoutChatType {
		t.Fatalf("override %+v", it)
	}
	// An unknown topic refreshes the list, but failed lookups are not
	// retried within topicRetryAfter.
	a.topicNames.entries["-100"].triedAt = time.Now().Add(-topicNewRetry)
	a.topicListerOverride = func(context.Context, string, string) ([]telegram.ForumTopic, error) {
		calls++
		return nil, errors.New("FLOOD_WAIT")
	}
	before := calls
	apply(global, "-100", 9)
	apply(global, "-100", 9)
	if calls != before+1 {
		t.Fatalf("lookups after failure: %d", calls-before)
	}
}

func TestTopicFolderReusesExistingFolder(t *testing.T) {
	a, _ := socketTestApp(t)
	ctx := context.Background()
	if _, err := a.db.Writer.Exec(`INSERT INTO downloads(group_id,message_id,file_name,file_path,file_size,file_type,topic_id,topic_name) VALUES('-100',1,'a.jpg','Forum/Old name (5)/images/a.jpg',1,'photo',5,'Old name')`); err != nil {
		t.Fatal(err)
	}
	a.topicListerOverride = func(context.Context, string, string) ([]telegram.ForumTopic, error) {
		return []telegram.ForumTopic{{ID: 5, Name: "New name"}}, nil
	}
	item := download.Item{GroupID: "-100"}
	a.applyTopicFolder(ctx, map[string]any{"download": map[string]any{"folderLayout": "chat_topic_type"}}, &item, topicMessage(5), "")
	if item.TopicName != "New name" || item.TopicFolder != "Old name (5)" {
		t.Fatalf("renamed topic %+v", item)
	}
	// Telegram unavailable: the last known name is kept.
	a.topicNames = topicNameCache{}
	a.topicListerOverride = func(context.Context, string, string) ([]telegram.ForumTopic, error) {
		return nil, errors.New("offline")
	}
	item = download.Item{GroupID: "-100"}
	a.applyTopicFolder(ctx, map[string]any{"download": map[string]any{"folderLayout": "chat_topic_type"}}, &item, topicMessage(5), "")
	if item.TopicName != "Old name" || item.TopicFolder != "Old name (5)" {
		t.Fatalf("offline lookup %+v", item)
	}
}
