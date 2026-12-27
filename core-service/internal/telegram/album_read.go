package telegram

import (
	"context"
	"fmt"

	"github.com/gotd/td/tg"
)

// albumReach is the most messages an album has on either side of one of its
// messages: Telegram sends at most ten together, with consecutive IDs.
const albumReach = 9

// AlbumMessages reads the messages that were sent as one album with message.
func (a *Account) AlbumMessages(ctx context.Context, message *tg.Message) ([]*tg.Message, error) {
	list, err := albumMessages(ctx, a.API(), a.state, a.selfID, message)
	err = retryLostConnection(ctx, err, func() (e error) {
		list, e = albumMessages(ctx, a.API(), a.state, a.selfID, message)
		return e
	})
	return list, err
}

func albumMessages(ctx context.Context, api messageAPI, state *UpdateState, userID int64, message *tg.Message) ([]*tg.Message, error) {
	album, ok := message.GetGroupedID()
	if !ok {
		return []*tg.Message{message}, nil
	}
	ids := make([]tg.InputMessageClass, 0, 2*albumReach+1)
	for id := max(1, message.ID-albumReach); id <= message.ID+albumReach; id++ {
		ids = append(ids, &tg.InputMessageID{ID: id})
	}
	var result tg.MessagesMessagesClass
	var err error
	if peer, ok := message.PeerID.(*tg.PeerChannel); ok {
		hash, found, e := state.GetChannelAccessHash(ctx, userID, peer.ChannelID)
		if e != nil {
			return nil, e
		}
		if !found {
			return nil, fmt.Errorf("channel %d access hash is missing", peer.ChannelID)
		}
		result, err = api.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{Channel: &tg.InputChannel{ChannelID: peer.ChannelID, AccessHash: hash}, ID: ids})
	} else {
		result, err = api.MessagesGetMessages(ctx, ids)
	}
	if err != nil {
		return nil, err
	}
	messages, _, _, err := historyMessages(result)
	if err != nil {
		return nil, err
	}
	out := make([]*tg.Message, 0, 10)
	for _, raw := range messages {
		if m, ok := raw.(*tg.Message); ok && m.GroupedID == album && samePeer(m.PeerID, message.PeerID) {
			out = append(out, m)
		}
	}
	return out, nil
}
