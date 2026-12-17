package telegram

import (
	"context"
	"errors"
	"strconv"

	"github.com/gotd/td/tg"
)

// CommentsChat is the discussion group that holds a channel's comments
// (#141). Every comment under every post is an ordinary message there, so
// once it is a configured chat the monitor and backfills download the
// files posted in comments.
type CommentsChat struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Username string `json:"username,omitempty"`
	Member   bool   `json:"member"`
}

// ErrNoComments: the chat is not a channel with comments turned on.
var ErrNoComments = errors.New("this chat has no comments")

type commentsAPI interface {
	ChannelsGetFullChannel(context.Context, tg.InputChannelClass) (*tg.MessagesChatFull, error)
	ChannelsJoinChannel(context.Context, *tg.ChannelsJoinChannelRequest) (tg.MessagesChatInviteJoinResultClass, error)
}

// CommentsChat finds the discussion group linked to channelID and caches
// its access hash, so the group resolves by ID afterwards.
func (a *Account) CommentsChat(ctx context.Context, channelID string) (CommentsChat, error) {
	chat, _, err := commentsChat(ctx, a.API(), a.state, a.selfID, channelID)
	return chat, err
}

// JoinComments joins the discussion group of channelID. Live updates
// reach only members, and a private discussion group can be read only by
// its members.
func (a *Account) JoinComments(ctx context.Context, channelID string) (CommentsChat, error) {
	api := a.API()
	chat, input, err := commentsChat(ctx, api, a.state, a.selfID, channelID)
	if err != nil || chat.Member {
		return chat, err
	}
	if _, err = api.ChannelsJoinChannel(ctx, &tg.ChannelsJoinChannelRequest{Channel: input}); err != nil && !tg.IsUserAlreadyParticipant(err) {
		return CommentsChat{}, err
	}
	chat.Member = true
	return chat, nil
}

func commentsChat(ctx context.Context, api interface {
	commentsAPI
	peerRecoveryAPI
}, state *UpdateState, selfID int64, channelID string) (CommentsChat, *tg.InputChannel, error) {
	dialog, err := resolveDialog(ctx, api, state, selfID, channelID)
	if err != nil {
		return CommentsChat{}, nil, err
	}
	peer, ok := dialog.peer.(*tg.InputPeerChannel)
	if !ok {
		return CommentsChat{}, nil, ErrNoComments
	}
	full, err := api.ChannelsGetFullChannel(ctx, &tg.InputChannel{ChannelID: peer.ChannelID, AccessHash: peer.AccessHash})
	if err != nil {
		return CommentsChat{}, nil, err
	}
	return linkedComments(ctx, full, peer.ChannelID, state, selfID)
}

func linkedComments(ctx context.Context, full *tg.MessagesChatFull, channelID int64, state *UpdateState, selfID int64) (CommentsChat, *tg.InputChannel, error) {
	if full == nil {
		return CommentsChat{}, nil, ErrNoComments
	}
	info, ok := full.FullChat.(*tg.ChannelFull)
	if !ok || info.ID != channelID {
		return CommentsChat{}, nil, ErrNoComments
	}
	linkedID, ok := info.GetLinkedChatID()
	if !ok || linkedID == 0 {
		return CommentsChat{}, nil, ErrNoComments
	}
	var source, linked *tg.Channel
	for _, raw := range full.Chats {
		if c, ok := raw.(*tg.Channel); ok {
			switch c.ID {
			case channelID:
				source = c
			case linkedID:
				linked = c
			}
		}
	}
	// A supergroup's linked chat is the channel it discusses; only a
	// broadcast channel has comments.
	if source == nil || !source.Broadcast || linked == nil || !linked.Megagroup {
		return CommentsChat{}, nil, ErrNoComments
	}
	if state != nil {
		if err := state.cacheStoryPeers(ctx, selfID, full.Chats, full.Users); err != nil {
			return CommentsChat{}, nil, err
		}
	}
	chat := CommentsChat{ID: strconv.FormatInt(-1000000000000-linkedID, 10), Name: linked.Title, Member: !linked.Left}
	chat.Username, _ = linked.GetUsername()
	return chat, &tg.InputChannel{ChannelID: linked.ID, AccessHash: linked.AccessHash}, nil
}
