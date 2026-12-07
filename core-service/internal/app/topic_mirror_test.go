package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tgerr"
)

const (
	mirrorSource = "-1000000000123"
	mirrorDest   = "-1000000000456"
)

type fakeForums struct {
	mu      sync.Mutex
	topics  map[string][]telegram.ForumTopic
	created []string
	next    int
	listErr error
}

func (f *fakeForums) install(a *App) {
	a.topicListerOverride = func(_ context.Context, _, groupID string) ([]telegram.ForumTopic, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.listErr != nil {
			return nil, f.listErr
		}
		return append([]telegram.ForumTopic(nil), f.topics[groupID]...), nil
	}
	a.topicCreatorOverride = func(_ context.Context, _, groupID, title string) (telegram.ForumTopic, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.next++
		topic := telegram.ForumTopic{ID: 100 + f.next, Name: title}
		f.topics[groupID] = append(f.topics[groupID], topic)
		f.created = append(f.created, title)
		return topic, nil
	}
}

func mirrorRoute() map[string]any {
	return map[string]any{"sourceTopicId": float64(0), "destinationGroupId": mirrorDest, "destinationTopicId": float64(0), "mirrorTopics": true}
}

func TestMirrorTopicsFindsCreatesAndRemembers(t *testing.T) {
	a, _ := forwardTestApp(t, map[string]any{"enabled": true, "routes": []any{mirrorRoute()}})
	forums := &fakeForums{topics: map[string][]telegram.ForumTopic{
		mirrorSource: {{ID: 1, Name: "General"}, {ID: 5, Name: "Cats"}, {ID: 7, Name: "Dogs"}, {ID: 9, Name: "dogs"}},
		mirrorDest:   {{ID: 1, Name: "General"}, {ID: 33, Name: "Dogs"}},
	}}
	forums.install(a)
	ctx := context.Background()
	topic := func(source int) int {
		t.Helper()
		id, err := a.routeTopicID(ctx, &forwardJob{groupID: mirrorSource, topicID: source}, "", mirrorRoute(), mirrorDest)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	if got := topic(0); got != 0 {
		t.Fatalf("message outside topics went to %d, want General", got)
	}
	if got := topic(1); got != 0 {
		t.Fatalf("General went to %d", got)
	}
	if got := topic(7); got != 33 {
		t.Fatalf("Dogs went to %d, want the existing topic 33", got)
	}
	cats := topic(5)
	if cats <= 100 || len(forums.created) != 1 || forums.created[0] != "Cats" {
		t.Fatalf("Cats -> %d, created %v", cats, forums.created)
	}
	// A second source topic with the same name gets its own destination topic.
	if got := topic(9); got == 33 || got <= 100 {
		t.Fatalf("second dogs topic reused %d", got)
	}
	// Remembered: a renamed source topic, or a failing topic list, changes nothing.
	forums.listErr = errors.New("offline")
	if got := topic(5); got != cats || len(forums.created) != 2 {
		t.Fatalf("Cats -> %d after restart of lookup, created %v", got, forums.created)
	}
	// A route without the flag keeps its fixed topic.
	id, err := a.routeTopicID(ctx, &forwardJob{groupID: mirrorSource, topicID: 5}, "", map[string]any{"destinationTopicId": float64(12)}, mirrorDest)
	if err != nil || id != 12 {
		t.Fatalf("fixed topic=%d err=%v", id, err)
	}
}

func TestMirrorTopicsCreatesATopicOnceUnderConcurrency(t *testing.T) {
	a, _ := forwardTestApp(t, map[string]any{"enabled": true, "routes": []any{mirrorRoute()}})
	forums := &fakeForums{topics: map[string][]telegram.ForumTopic{
		mirrorSource: {{ID: 1, Name: "General"}, {ID: 5, Name: "Cats"}},
		mirrorDest:   {{ID: 1, Name: "General"}},
	}}
	forums.install(a)
	var wg sync.WaitGroup
	ids := make([]int, 8)
	for i := range ids {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ids[i], _ = a.routeTopicID(context.Background(), &forwardJob{groupID: mirrorSource, topicID: 5}, "", mirrorRoute(), mirrorDest)
		}(i)
	}
	wg.Wait()
	for _, id := range ids {
		if id != ids[0] || id == 0 {
			t.Fatalf("ids=%v", ids)
		}
	}
	if len(forums.created) != 1 {
		t.Fatalf("created %v", forums.created)
	}
}

func TestMirrorTopicsErrors(t *testing.T) {
	a, _ := forwardTestApp(t, map[string]any{"enabled": true, "routes": []any{mirrorRoute()}})
	forums := &fakeForums{topics: map[string][]telegram.ForumTopic{
		mirrorSource: {{ID: 1, Name: "General"}, {ID: 5, Name: strings.Repeat("é", 200)}},
	}}
	forums.install(a)
	ctx := context.Background()
	if _, err := a.routeTopicID(ctx, &forwardJob{groupID: mirrorSource, topicID: 5}, "", mirrorRoute(), mirrorDest); err == nil || !strings.Contains(err.Error(), "Topics turned on") {
		t.Fatalf("destination without topics: %v", err)
	}
	forums.topics[mirrorDest] = []telegram.ForumTopic{{ID: 1, Name: "General"}}
	if _, err := a.routeTopicID(ctx, &forwardJob{groupID: mirrorSource, topicID: 5}, "", mirrorRoute(), mirrorDest); err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(forums.created[0])); n != maxTopicTitle {
		t.Fatalf("title has %d characters", n)
	}
	// Unknown topic (deleted from the source) is named by its ID.
	if _, err := a.routeTopicID(ctx, &forwardJob{groupID: mirrorSource, topicID: 77}, "", mirrorRoute(), mirrorDest); err != nil || forums.created[1] != "Topic 77" {
		t.Fatalf("created=%v err=%v", forums.created, err)
	}
	// A deleted destination topic is forgotten, so the retry creates a new one.
	a.forgetDeletedMirrorTopic(ctx, &forwardJob{groupID: mirrorSource, topicID: 77}, mirrorRoute(), mirrorDest, tgerr.New(400, "TOPIC_DELETED"))
	if _, ok, _ := a.mirroredTopic(ctx, mirrorSource, 77, mirrorDest); ok {
		t.Fatal("deleted topic still mapped")
	}
	a.forgetDeletedMirrorTopic(ctx, &forwardJob{groupID: mirrorSource, topicID: 5}, mirrorRoute(), mirrorDest, errors.New("other"))
	if _, ok, _ := a.mirroredTopic(ctx, mirrorSource, 5, mirrorDest); !ok {
		t.Fatal("unrelated error dropped the pair")
	}
}

func TestMirrorTopicsUploadGoesToPairedTopic(t *testing.T) {
	a, fake := forwardTestApp(t, map[string]any{"enabled": true, "routes": []any{mirrorRoute()}})
	forums := &fakeForums{topics: map[string][]telegram.ForumTopic{
		mirrorSource: {{ID: 1, Name: "General"}, {ID: 5, Name: "Cats"}},
		mirrorDest:   {{ID: 1, Name: "General"}},
	}}
	forums.install(a)
	if err := os.MkdirAll(a.downloadsDir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.bin", "b.bin", "c.bin"} {
		if err := os.WriteFile(filepath.Join(a.downloadsDir, name), []byte("media"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	a.forward(context.Background(), forwardJob{groupID: mirrorSource, path: "a.bin", topicID: 5})
	a.forward(context.Background(), forwardJob{groupID: mirrorSource, path: "b.bin", topicID: 5})
	a.forward(context.Background(), forwardJob{groupID: mirrorSource, path: "c.bin", topicID: 0})
	calls := fake.calls()
	if len(calls) != 3 {
		t.Fatalf("calls=%v", calls)
	}
	if calls[0].req.TopicID != 101 || calls[1].req.TopicID != 101 || calls[2].req.TopicID != 0 {
		t.Fatalf("topics %d %d %d", calls[0].req.TopicID, calls[1].req.TopicID, calls[2].req.TopicID)
	}
	if len(forums.created) != 1 {
		t.Fatalf("created %v", forums.created)
	}
}

func TestMirrorTopicsValidation(t *testing.T) {
	ok := func(route map[string]any) error {
		_, err := normalizedAutoForward(nil, map[string]any{"routes": []any{route}})
		return err
	}
	if err := ok(mirrorRoute()); err != nil {
		t.Fatal(err)
	}
	bad := []map[string]any{
		{"sourceTopicId": float64(5), "destinationGroupId": mirrorDest, "mirrorTopics": true},
		{"sourceTopicId": float64(0), "destinationGroupId": mirrorDest, "destinationTopicId": float64(3), "mirrorTopics": true},
		{"sourceTopicId": float64(0), "destinationGroupId": "storage", "mirrorTopics": true},
		{"sourceTopicId": float64(0), "destinationGroupId": mirrorDest, "mirrorTopics": "yes"},
	}
	for _, route := range bad {
		if err := ok(route); err == nil {
			t.Errorf("accepted %v", route)
		}
	}
	got, err := normalizedAutoForward(nil, map[string]any{"routes": []any{map[string]any{"sourceTopicId": float64(0), "destinationGroupId": mirrorDest, "mirrorTopics": false}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, present := got["routes"].([]any)[0].(map[string]any)["mirrorTopics"]; present {
		t.Fatal("false flag kept")
	}
	plain := map[string]any{"routes": []any{map[string]any{"sourceTopicId": 0, "destinationGroupId": mirrorDest}}}
	if forwardRoutingSignature(plain) == forwardRoutingSignature(map[string]any{"routes": []any{mirrorRoute()}}) {
		t.Fatal("turning on copy topics was not seen as a routing change")
	}
}
