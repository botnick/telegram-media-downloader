package app

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gotd/td/tg"
)

func likedMsg(id, date int, album int64, views int, counts ...int) *tg.Message {
	m := postMsg(id, date, album, "")
	m.Views = views
	var results []tg.ReactionCount
	for _, n := range counts {
		results = append(results, tg.ReactionCount{Reaction: &tg.ReactionEmoji{Emoticon: "👍"}, Count: n})
	}
	results = append(results, tg.ReactionCount{Reaction: &tg.ReactionPaid{}, Count: 5000})
	m.SetReactions(tg.MessageReactions{Results: results})
	return m
}

func TestReactionsAreKeptAndSorted(t *testing.T) {
	ctx := context.Background()
	a, err := newConfiguredTestApp(ctx, Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	token, err := a.sessions.Create(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	for id, name := range []string{"never", "few", "album1", "album2", "seen", "many"} {
		postRow(t, a, archiveGroup, id+1, name, 1)
	}
	a.recordPosts(ctx, []tg.MessageClass{
		likedMsg(2, 1000, 0, 10, 2, 1), likedMsg(3, 1000, 7, 10, 8), likedMsg(4, 1000, 7, 10), likedMsg(5, 1000, 0, 900), likedMsg(6, 1000, 0, 10, 40),
	})
	liked := func() string {
		return strings.Join(galleryNames(t, a, token, "/api/downloads/all?sort=liked"), " ")
	}
	if got := liked(); got != "many album2 album1 few seen never" {
		t.Fatal(got)
	}
	// Part of an album read again does not take the album's number away; a
	// post of its own can lose reactions.
	a.recordPosts(ctx, []tg.MessageClass{likedMsg(4, 1000, 7, 11), likedMsg(6, 1000, 0, 10, 1)})
	if got := liked(); got != "album2 album1 few many seen never" {
		t.Fatal(got)
	}
	var plan strings.Builder
	rows, err := a.db.Reader.Query(`EXPLAIN QUERY PLAN SELECT DISTINCT group_id FROM downloads WHERE `+dueWhere, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(detail)
	}
	if !strings.Contains(plan.String(), "idx_downloads_uncounted") {
		t.Fatalf("looking for posts to read goes through the whole library: %s", &plan)
	}
}

func TestPostsAreCountedAgainOnceSettled(t *testing.T) {
	ctx := context.Background()
	a, err := newConfiguredTestApp(ctx, Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	now := time.Now()
	old, young := int(now.Add(-60*time.Hour).Unix()), int(now.Add(-time.Hour).Unix())
	for id := 1; id <= 4; id++ {
		postRow(t, a, archiveGroup, id, "f", 1)
	}
	a.recordPosts(ctx, []tg.MessageClass{likedMsg(2, old, 0, 1), likedMsg(3, young, 0, 1), likedMsg(4, old, 0, 1)})
	if _, err := a.db.Writer.Exec(`UPDATE downloads SET counted_at=posted_at+60 WHERE message_id=4`); err != nil {
		t.Fatal(err)
	}
	// 1 was never read, 4 was read right after it was posted.
	if due, err := a.dueMessages(ctx, archiveGroup); err != nil || !slices.Equal(due, []int{4, 1}) {
		t.Fatal(due, err)
	}
	a.recordPosts(ctx, []tg.MessageClass{likedMsg(1, old, 0, 1), likedMsg(4, old, 0, 1)})
	if due, err := a.dueMessages(ctx, archiveGroup); err != nil || len(due) != 0 {
		t.Fatal(due, err)
	}
}

func TestMinimumOfReactions(t *testing.T) {
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	message := func(id int, album int64, age time.Duration, count int) *tg.Message {
		m := ruleMessage(id, album, "", "", "image/png", 4, 0)
		m.Date = int(time.Now().Add(-age).Unix())
		m.SetReactions(tg.MessageReactions{Results: []tg.ReactionCount{{Reaction: &tg.ReactionEmoji{}, Count: count}}})
		return m
	}
	const rules = `{"minReactions":10}`
	const week = 7 * 24 * time.Hour
	first, second := message(20, 5, week, 30), message(21, 5, week, 0)
	a.albums.fetch = func(context.Context, string, *tg.Message) ([]*tg.Message, error) {
		return []*tg.Message{first, second}, nil
	}
	for name, c := range map[string]struct {
		m    *tg.Message
		want string
	}{
		"few":         {message(1, 0, week, 9), rejectReactions},
		"enough":      {message(2, 0, week, 10), ""},
		"still young": {message(3, 0, time.Hour, 0), ""},
		"liked album": {second, ""},
	} {
		if got := verdict(t, a, rules, c.m); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	for _, bad := range []any{"10", -1.0, 1e12} {
		if _, err := normalizedRules(map[string]any{"minReactions": bad}); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
}
