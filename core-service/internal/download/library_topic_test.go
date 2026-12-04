package download

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
)

func TestTopicFolderName(t *testing.T) {
	for _, tc := range []struct {
		id   int64
		name string
		want string
	}{
		{1, "General", "General (1)"},
		{42, "", "Topic (42)"},
		{7, "a/b: c?", "a_b_ c_ (7)"},
		{9, "  spaced. ", "spaced (9)"},
	} {
		if got := TopicFolder(tc.id, tc.name); got != tc.want {
			t.Fatalf("TopicFolder(%d,%q)=%q want %q", tc.id, tc.name, got, tc.want)
		}
	}
	long := TopicFolder(123, strings.Repeat("ท", 200))
	if len(long) > 120 || !strings.HasSuffix(long, " (123)") {
		t.Fatalf("long name %d bytes: %q", len(long), long)
	}
}

func TestLibraryTopicLayouts(t *testing.T) {
	library, db := openTestLibrary(t, t.TempDir())
	// Distinct bytes per message: equal content would reuse the first file.
	client := clientFunc(func(_ context.Context, id telegram.MediaIdentity, w io.Writer) error {
		_, err := w.Write([]byte("byte" + id.ID))
		return err
	})
	for i, tc := range []struct {
		layout, folder string
		topic          int64
		want           string
	}{
		{LayoutChatType, "", 5, "Forum/images/"},
		{LayoutChatTopicType, "", 5, "Forum/Cats (5)/images/"},
		{LayoutChatTypeTopic, "", 5, "Forum/images/Cats (5)/"},
		{LayoutChatTopicType, "", 0, "Forum/images/"},
		// A renamed topic keeps the folder it already has.
		{LayoutChatTopicType, "Old cats (5)", 5, "Forum/Old cats (5)/images/"},
		// A placeholder folder is left once the name is known.
		{LayoutChatTopicType, "Topic (5)", 5, "Forum/Cats (5)/images/"},
		// A folder of another topic is never reused.
		{LayoutChatTopicType, "Dogs (6)", 5, "Forum/Cats (5)/images/"},
	} {
		item := Item{GroupID: "-100", GroupName: "Forum", MessageID: int64(i + 1), Name: "p.jpg", Type: "photo",
			Identity: telegram.MediaIdentity{Kind: "photo", ID: string(rune('a' + i)), Size: 5}, TopicID: tc.topic, TopicName: "Cats", Layout: tc.layout, TopicFolder: tc.folder}
		if tc.topic == 0 {
			item.TopicName = ""
		}
		record, err := library.Ingest(context.Background(), item, client)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(record.Path, tc.want) {
			t.Fatalf("case %d: path %q, want prefix %q", i, record.Path, tc.want)
		}
		var topicID any
		var topicName any
		if err := db.Reader.QueryRow(`SELECT topic_id,topic_name FROM downloads WHERE id=?`, record.ID).Scan(&topicID, &topicName); err != nil {
			t.Fatal(err)
		}
		if tc.topic > 0 && (topicID != tc.topic || topicName != "Cats") || tc.topic == 0 && (topicID != nil || topicName != nil) {
			t.Fatalf("case %d: catalog topic %v %v", i, topicID, topicName)
		}
	}
}
