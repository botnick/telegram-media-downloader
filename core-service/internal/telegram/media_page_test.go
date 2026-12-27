package telegram

import (
	"context"
	"testing"

	"github.com/gotd/td/tg"
)

type searchFunc func(*tg.MessagesSearchRequest) (tg.MessagesMessagesClass, error)

func (f searchFunc) MessagesSearch(_ context.Context, r *tg.MessagesSearchRequest) (tg.MessagesMessagesClass, error) {
	return f(r)
}

func TestMediaPageAsksTelegramAndContinues(t *testing.T) {
	d := Dialog{ID: "-1000000000042", Name: "-1000000000042", peer: &tg.InputPeerChannel{ChannelID: 42, AccessHash: 7}}
	mine := func(id int) *tg.Message { return &tg.Message{ID: id, PeerID: &tg.PeerChannel{ChannelID: 42}} }
	var asked *tg.MessagesSearchRequest
	answer := []tg.MessageClass{mine(30), &tg.MessageEmpty{ID: 25}, &tg.Message{ID: 24, PeerID: &tg.PeerUser{UserID: 9}}, mine(20)}
	api := searchFunc(func(r *tg.MessagesSearchRequest) (tg.MessagesMessagesClass, error) {
		asked = r
		return &tg.MessagesChannelMessages{Count: 500, Messages: answer, Chats: []tg.ChatClass{&tg.Channel{ID: 42, AccessHash: 7, Title: "Photos", Username: "pics"}}}, nil
	})
	page, err := fetchMediaPage(context.Background(), api, d, MediaRequest{Kind: MediaVideos, Query: "sea", OffsetID: 31, Before: 1000, Limit: 60})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := asked.Filter.(*tg.InputMessagesFilterVideo); !ok || asked.Q != "sea" || asked.OffsetID != 31 || asked.MaxDate != 1000 || asked.Limit != 60 {
		t.Fatalf("asked %+v", asked)
	}
	if len(page.Messages) != 2 || page.Messages[1].ID != 20 || page.NextOffset != 20 || page.Total != 500 || page.Done || page.Dialog.Name != "Photos" || page.Dialog.Username != "pics" {
		t.Fatalf("page %+v", page)
	}
	// Nothing older than the last message: that was all.
	if page, err = fetchMediaPage(context.Background(), api, d, MediaRequest{Kind: MediaVisual, OffsetID: 20}); err != nil || !page.Done || len(page.Messages) != 0 {
		t.Fatalf("last page %+v %v", page, err)
	}
	if _, err = fetchMediaPage(context.Background(), api, d, MediaRequest{Kind: "everything"}); err == nil {
		t.Fatal("unknown kind accepted")
	}
	// Saved Messages: the account's own chat.
	self := Dialog{ID: "9", peer: &tg.InputPeerSelf{}}
	answer = []tg.MessageClass{&tg.Message{ID: 3, PeerID: &tg.PeerUser{UserID: 9}}}
	if page, err = fetchMediaPage(context.Background(), api, self, MediaRequest{Kind: MediaFiles}); err != nil || len(page.Messages) != 1 {
		t.Fatalf("saved messages %+v %v", page, err)
	}
}

func TestPreviewAttachmentPicksTheRightSize(t *testing.T) {
	photo := &tg.Message{ID: 1, PeerID: &tg.PeerChat{ChatID: 5}, Media: &tg.MessageMediaPhoto{Photo: &tg.Photo{ID: 77, DCID: 2, Sizes: []tg.PhotoSizeClass{
		&tg.PhotoStrippedSize{Type: "i", Bytes: []byte{1, 40, 30, 9}},
		&tg.PhotoSizeProgressive{Type: "y", W: 960, H: 1280, Sizes: []int{10, 90000}},
		&tg.PhotoSize{Type: "s", W: 75, H: 100, Size: 900},
		&tg.PhotoSize{Type: "m", W: 240, H: 320, Size: 9000},
	}}}}
	for want, name := range map[int]string{50: "s", 300: "m", 1200: "y", 5000: "y"} {
		got, ok := PreviewAttachment(photo, want)
		if location, _ := got.Location.(*tg.InputPhotoFileLocation); !ok || location == nil || location.ThumbSize != name || got.DC != 2 {
			t.Errorf("want %d px: %+v %v", want, got, ok)
		}
	}
	video := &tg.Message{ID: 2, PeerID: &tg.PeerChat{ChatID: 5}, Media: &tg.MessageMediaDocument{Document: &tg.Document{ID: 8, DCID: 4, Size: 1 << 30, MimeType: "video/mp4",
		Thumbs: []tg.PhotoSizeClass{&tg.PhotoSize{Type: "m", W: 320, H: 180, Size: 7000}}}}}
	got, ok := PreviewAttachment(video, 1200)
	if location, _ := got.Location.(*tg.InputDocumentFileLocation); !ok || location == nil || location.ThumbSize != "m" || got.Identity.Size != 7000 {
		t.Errorf("video %+v %v", got, ok)
	}
	video.Media.(*tg.MessageMediaDocument).Document.(*tg.Document).Thumbs = nil
	if _, ok := PreviewAttachment(video, 300); ok {
		t.Error("a file without a picture has a preview")
	}
}
