package telegram

import (
	"context"
	"testing"

	"github.com/gotd/td/tg"
)

func TestAlbumMessagesKeepsOnlyTheAlbum(t *testing.T) {
	item := func(id int, album int64, peer tg.PeerClass) *tg.Message {
		m := &tg.Message{ID: id, PeerID: peer}
		if album != 0 {
			m.SetGroupedID(album)
		}
		return m
	}
	chat := &tg.PeerChat{ChatID: 5}
	asked := 0
	api := lookupAPI{message: func(_ context.Context, ids []tg.InputMessageClass) (tg.MessagesMessagesClass, error) {
		asked = len(ids)
		if ids[0].(*tg.InputMessageID).ID != 1 {
			t.Fatalf("first id %+v", ids[0])
		}
		return &tg.MessagesMessages{Messages: []tg.MessageClass{
			item(1, 0, chat), item(2, 7, chat), item(3, 7, chat), item(4, 8, chat), item(5, 7, &tg.PeerUser{UserID: 5}), &tg.MessageEmpty{ID: 6},
		}}, nil
	}}
	list, err := albumMessages(context.Background(), api, nil, 1, item(3, 7, chat))
	if err != nil || asked != 12 || len(list) != 2 || list[0].ID != 2 || list[1].ID != 3 {
		t.Fatalf("asked %d, got %v, %v", asked, list, err)
	}
	asked = 0
	if list, err = albumMessages(context.Background(), api, nil, 1, item(3, 0, chat)); err != nil || asked != 0 || len(list) != 1 {
		t.Fatalf("a single message asked Telegram: %d %v %v", asked, list, err)
	}
}
