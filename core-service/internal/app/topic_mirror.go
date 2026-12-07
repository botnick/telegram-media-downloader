package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tgerr"
)

// Copy forum topics (#134).
//
// A forward route with "mirrorTopics": true (source topic "all topics",
// destination topic "General") sends each message into the destination topic
// that has the same name as its source topic. The first message of a topic
// looks for a destination topic with that name and creates it when there is
// none; the pair is then kept in tgdl_topic_mirror, so later messages, renames
// and restarts keep using the same destination topic. Messages of the source's
// General topic (or of a chat without topics) go to the destination's General.

// topicCreator creates a forum topic; tests replace it.
type topicCreator func(ctx context.Context, accountID, groupID, title string) (telegram.ForumTopic, error)

// Telegram's longest topic title.
const maxTopicTitle = 128

func (a *App) createForumTopic(ctx context.Context, accountID, groupID, title string) (telegram.ForumTopic, error) {
	if a.topicCreatorOverride != nil {
		return a.topicCreatorOverride(ctx, accountID, groupID, title)
	}
	if a.monitor == nil {
		return telegram.ForumTopic{}, errors.New("the Telegram engine is not running")
	}
	return a.monitor.CreateForumTopic(ctx, accountID, groupID, title)
}

// mirrorsTopics reports whether a route copies source topics.
func mirrorsTopics(settings map[string]any) bool { return settings["mirrorTopics"] == true }

// routeTopicID returns the destination topic of a message for one route: the
// route's fixed topic, or with mirrorTopics the destination topic paired with
// the message's source topic (found or created on first use).
func (a *App) routeTopicID(ctx context.Context, job *forwardJob, accountID string, settings map[string]any, destination string) (int, error) {
	if !mirrorsTopics(settings) {
		return int(number(settings["destinationTopicId"], 0)), nil
	}
	source := job.topicID
	if source <= generalTopicID {
		return 0, nil
	}
	destination = strings.TrimSpace(destination)
	if id, ok, err := a.mirroredTopic(ctx, job.groupID, source, destination); err != nil || ok {
		return id, err
	}
	// One creator at a time: two messages of a new topic must not create it twice.
	a.topicMirrorMu.Lock()
	defer a.topicMirrorMu.Unlock()
	if id, ok, err := a.mirroredTopic(ctx, job.groupID, source, destination); err != nil || ok {
		return id, err
	}
	title, err := a.sourceTopicTitle(ctx, accountID, job.groupID, source)
	if err != nil {
		return 0, err
	}
	topics, err := a.listForumTopics(ctx, accountID, destination)
	if err != nil {
		return 0, fmt.Errorf("copy topics: list the destination's topics: %w", err)
	}
	if len(topics) == 0 {
		return 0, errors.New("copy topics: the destination is not a group with Topics turned on")
	}
	taken, err := a.mirroredDestinationTopics(ctx, job.groupID, destination)
	if err != nil {
		return 0, err
	}
	destTopic := 0
	for _, topic := range topics {
		if topic.ID > generalTopicID && !taken[topic.ID] && strings.EqualFold(strings.TrimSpace(topic.Name), title) {
			destTopic = topic.ID
			break
		}
	}
	if destTopic == 0 {
		created, err := a.createForumTopic(ctx, accountID, destination, title)
		if err != nil {
			return 0, fmt.Errorf("copy topics: create topic %q: %w", title, err)
		}
		destTopic = created.ID
		a.logf("copy topics: created topic %q (%d) in %s for source topic %d", title, destTopic, destination, source)
	}
	if _, err := a.db.Writer.ExecContext(ctx, `INSERT INTO tgdl_topic_mirror(source_group,source_topic,dest_group,dest_topic,title,created_at) VALUES(?,?,?,?,?,?)
		ON CONFLICT(source_group,source_topic,dest_group) DO UPDATE SET dest_topic=excluded.dest_topic,title=excluded.title,created_at=excluded.created_at`,
		job.groupID, source, destination, destTopic, title, time.Now().UnixMilli()); err != nil {
		return 0, err
	}
	return destTopic, nil
}

func (a *App) mirroredTopic(ctx context.Context, sourceGroup string, sourceTopic int, destination string) (int, bool, error) {
	var id int
	err := a.db.Writer.QueryRowContext(ctx, `SELECT dest_topic FROM tgdl_topic_mirror WHERE source_group=? AND source_topic=? AND dest_group=?`, sourceGroup, sourceTopic, destination).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}

// mirroredDestinationTopics lists destination topics already paired with
// another topic of the same source, so two source topics with one name keep
// two destination topics.
func (a *App) mirroredDestinationTopics(ctx context.Context, sourceGroup, destination string) (map[int]bool, error) {
	rows, err := a.db.Writer.QueryContext(ctx, `SELECT dest_topic FROM tgdl_topic_mirror WHERE source_group=? AND dest_group=?`, sourceGroup, destination)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// sourceTopicTitle names a source topic. A topic missing from a list that
// loaded fine (deleted, or beyond the 500 listed) is named "Topic <id>".
func (a *App) sourceTopicTitle(ctx context.Context, accountID, groupID string, topicID int) (string, error) {
	entry := a.topicEntry(ctx, accountID, groupID, int64(topicID), true)
	a.topicNames.mu.Lock()
	var title string
	if entry != nil && !entry.fetchedAt.IsZero() {
		title = strings.TrimSpace(entry.names[int64(topicID)])
	}
	a.topicNames.mu.Unlock()
	if title == "" {
		// The cached list may predate a brand-new topic: ask Telegram once more.
		topics, err := a.listForumTopics(ctx, accountID, groupID)
		if err != nil {
			return "", fmt.Errorf("copy topics: the source chat's topic list is not available: %w", err)
		}
		for _, topic := range topics {
			if topic.ID == topicID {
				title = strings.TrimSpace(topic.Name)
			}
		}
	}
	if title == "" {
		title = fmt.Sprintf("Topic %d", topicID)
	}
	for utf8.RuneCountInString(title) > maxTopicTitle {
		_, size := utf8.DecodeLastRuneInString(title)
		title = title[:len(title)-size]
	}
	return title, nil
}

// forgetDeletedMirrorTopic drops a pair whose destination topic was deleted,
// so the retry creates a new one.
func (a *App) forgetDeletedMirrorTopic(ctx context.Context, job *forwardJob, settings map[string]any, destination string, err error) {
	if err == nil || !mirrorsTopics(settings) || !tgerr.Is(err, "TOPIC_DELETED") {
		return
	}
	_, _ = a.db.Writer.ExecContext(ctx, `DELETE FROM tgdl_topic_mirror WHERE source_group=? AND source_topic=? AND dest_group=?`, job.groupID, job.topicID, strings.TrimSpace(destination))
}
