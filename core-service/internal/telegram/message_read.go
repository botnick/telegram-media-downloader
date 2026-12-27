package telegram

import (
	"context"
	"errors"
	"strconv"

	"github.com/gotd/td/tg"
)

func (a *Account) ReadMessage(ctx context.Context, dialog Dialog, id int) (*RefreshedMessage, error) {
	return readMessage(ctx, a.API(), dialog, id)
}

func readMessage(ctx context.Context, api messageAPI, dialog Dialog, id int) (*RefreshedMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if id <= 0 || int64(id) > 2147483647 {
		return nil, errors.New("invalid Telegram message id")
	}
	peer, result, err := requestMessages(ctx, api, dialog, []int{id})
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	messages, users, chats, err := historyMessages(result)
	if err != nil {
		return nil, err
	}
	if len(messages) != 1 || messages[0] == nil || messages[0].GetID() != id {
		return nil, errors.New("Telegram message is no longer available")
	}
	message, ok := messages[0].(*tg.Message)
	if !ok {
		if service, ok := messages[0].(*tg.MessageService); ok && samePeer(service.PeerID, peer) {
			return nil, ErrNoMedia
		}
		return nil, errors.New("Telegram message is no longer available")
	}
	if !samePeer(message.PeerID, peer) {
		return nil, errors.New("Telegram message lookup returned another peer")
	}
	fresh := refreshedMessages([]*tg.Message{message}, dialog, peer, result, users, chats)
	return fresh[0], nil
}

// refreshedMessages wraps messages read from one chat in one answer, with
// the chat's current name.
func refreshedMessages(list []*tg.Message, dialog Dialog, peer tg.PeerClass, result tg.MessagesMessagesClass, users []tg.UserClass, chats []tg.ChatClass) []*RefreshedMessage {
	dialog = namedDialog(dialog, peer, users, chats)
	pts := 0
	if channel, ok := result.(*tg.MessagesChannelMessages); ok {
		pts = channel.Pts
	}
	entities := &tg.Updates{Users: users, Chats: chats}
	out := make([]*RefreshedMessage, len(list))
	for i, message := range list {
		out[i] = &RefreshedMessage{Message: message, Entities: entities, Dialog: &dialog, PTS: pts}
	}
	return out
}

func namedDialog(dialog Dialog, peer tg.PeerClass, users []tg.UserClass, chats []tg.ChatClass) Dialog {
	if dialogs := mapDialogPage([]tg.DialogClass{&tg.Dialog{Peer: peer}}, chats, users); len(dialogs) == 1 {
		if dialogs[0].Name != dialogs[0].ID {
			dialog.Name = dialogs[0].Name
		}
		if dialogs[0].Username != "" {
			dialog.Username = dialogs[0].Username
		}
	}
	return dialog
}

func dialogPeer(dialog Dialog) (tg.PeerClass, error) {
	var peer tg.PeerClass
	switch p := dialog.peer.(type) {
	case *tg.InputPeerChannel:
		peer = &tg.PeerChannel{ChannelID: p.ChannelID}
	case *tg.InputPeerChat:
		peer = &tg.PeerChat{ChatID: p.ChatID}
	case *tg.InputPeerUser:
		peer = &tg.PeerUser{UserID: p.UserID}
	case *tg.InputPeerSelf: // Saved Messages
		id, err := strconv.ParseInt(dialog.ID, 10, 64)
		if err != nil {
			return nil, errors.New("message dialog does not match its peer")
		}
		peer = &tg.PeerUser{UserID: id}
	default:
		return nil, errors.New("message dialog has no account-specific peer")
	}
	if markedHistoryPeer(peer) != dialog.ID {
		return nil, errors.New("message dialog does not match its peer")
	}
	return peer, nil
}

// requestMessages asks for messages of a chat by ID.
func requestMessages(ctx context.Context, api messageAPI, dialog Dialog, ids []int) (tg.PeerClass, tg.MessagesMessagesClass, error) {
	peer, err := dialogPeer(dialog)
	if err != nil {
		return nil, nil, err
	}
	list := make([]tg.InputMessageClass, len(ids))
	for i, id := range ids {
		list[i] = &tg.InputMessageID{ID: id}
	}
	var result tg.MessagesMessagesClass
	if channel, ok := dialog.peer.(*tg.InputPeerChannel); ok {
		result, err = api.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{Channel: &tg.InputChannel{ChannelID: channel.ChannelID, AccessHash: channel.AccessHash}, ID: list})
	} else {
		result, err = api.MessagesGetMessages(ctx, list)
	}
	if err != nil {
		return nil, nil, err
	}
	return peer, result, nil
}

// ReadMessages returns the messages of a chat with these IDs (at most 100)
// that still exist.
func (a *Account) ReadMessages(ctx context.Context, dialog Dialog, ids []int) ([]*tg.Message, error) {
	fresh, err := a.ReadMessageBatch(ctx, dialog, ids)
	if err != nil {
		return nil, err
	}
	list := make([]*tg.Message, len(fresh))
	for i, f := range fresh {
		list[i] = f.Message
	}
	return list, nil
}

// ReadMessageBatch is ReadMessages with what a download needs besides.
func (a *Account) ReadMessageBatch(ctx context.Context, dialog Dialog, ids []int) ([]*RefreshedMessage, error) {
	list, err := readMessages(ctx, a.API(), dialog, ids)
	err = retryLostConnection(ctx, err, func() (e error) {
		list, e = readMessages(ctx, a.API(), dialog, ids)
		return e
	})
	return list, err
}

func readMessages(ctx context.Context, api messageAPI, dialog Dialog, ids []int) ([]*RefreshedMessage, error) {
	peer, result, err := requestMessages(ctx, api, dialog, ids)
	if err != nil {
		return nil, err
	}
	messages, users, chats, err := historyMessages(result)
	if err != nil {
		return nil, err
	}
	list := make([]*tg.Message, 0, len(messages))
	for _, raw := range messages {
		if m, ok := raw.(*tg.Message); ok && samePeer(m.PeerID, peer) {
			list = append(list, m)
		}
	}
	return refreshedMessages(list, dialog, peer, result, users, chats), nil
}
