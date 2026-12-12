package telegram

import (
	"context"
	"errors"
	"testing"

	"github.com/gotd/td/tg"
)

func commentsFull(linked int64, source, group *tg.Channel) *tg.MessagesChatFull {
	info := &tg.ChannelFull{ID: source.ID}
	if linked != 0 {
		info.SetLinkedChatID(linked)
	}
	chats := []tg.ChatClass{source}
	if group != nil {
		chats = append(chats, group)
	}
	return &tg.MessagesChatFull{FullChat: info, Chats: chats}
}

func TestLinkedCommentsFindsTheDiscussionGroup(t *testing.T) {
	ctx := context.Background()
	channel := &tg.Channel{ID: 10, Title: "News", Broadcast: true, AccessHash: 1}
	group := &tg.Channel{ID: 20, Title: "News chat", Megagroup: true, AccessHash: 2, Left: true}
	group.SetUsername("news_chat")
	chat, input, err := linkedComments(ctx, commentsFull(20, channel, group), 10, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if chat.ID != "-1000000000020" || chat.Name != "News chat" || chat.Username != "news_chat" || chat.Member {
		t.Fatalf("chat %+v", chat)
	}
	if input.ChannelID != 20 || input.AccessHash != 2 {
		t.Fatalf("input %+v", input)
	}
	group.Left = false
	if chat, _, _ = linkedComments(ctx, commentsFull(20, channel, group), 10, nil, 0); !chat.Member {
		t.Fatal("a member was reported as outside the group")
	}
}

func TestLinkedCommentsRefusesChatsWithoutComments(t *testing.T) {
	ctx := context.Background()
	channel := &tg.Channel{ID: 10, Broadcast: true}
	group := &tg.Channel{ID: 20, Megagroup: true}
	supergroup := &tg.Channel{ID: 30, Megagroup: true}
	broadcast := &tg.Channel{ID: 40, Broadcast: true}
	for name, full := range map[string]*tg.MessagesChatFull{
		"comments off":              commentsFull(0, channel, nil),
		"linked group missing":      commentsFull(20, channel, nil),
		"linked group not returned": commentsFull(21, channel, group),
		"supergroup with a channel": commentsFull(40, supergroup, broadcast),
		"linked chat is a channel":  commentsFull(40, channel, broadcast),
		"no reply":                  nil,
	} {
		id := int64(10)
		if full != nil {
			id = full.FullChat.(*tg.ChannelFull).ID
		}
		if _, _, err := linkedComments(ctx, full, id, nil, 0); !errors.Is(err, ErrNoComments) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
