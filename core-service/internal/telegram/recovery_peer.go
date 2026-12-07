package telegram

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/gotd/td/tg"
)

type peerRecoveryAPI interface {
	MessagesGetHistory(context.Context, *tg.MessagesGetHistoryRequest) (tg.MessagesMessagesClass, error)
	ContactsResolveUsername(context.Context, *tg.ContactsResolveUsernameRequest) (*tg.ContactsResolvedPeer, error)
}

func (a *Account) ProbeDialog(ctx context.Context, dialog Dialog) error {
	return probeDialog(ctx, a.API(), dialog)
}

func probeDialog(ctx context.Context, api peerRecoveryAPI, dialog Dialog) error {
	if dialog.peer == nil {
		return errors.New("dialog has no reusable access hash")
	}
	result, err := api.MessagesGetHistory(ctx, &tg.MessagesGetHistoryRequest{Peer: dialog.peer, Limit: 1})
	if err != nil {
		return err
	}
	switch result.(type) {
	case *tg.MessagesMessages, *tg.MessagesMessagesSlice, *tg.MessagesChannelMessages:
		return nil
	default:
		return fmt.Errorf("unexpected Telegram probe response %T", result)
	}
}

func (a *Account) ResolveDialog(ctx context.Context, query string) (Dialog, error) {
	return resolveDialog(ctx, a.API(), a.state, a.selfID, query)
}

func resolveDialog(ctx context.Context, api peerRecoveryAPI, state *UpdateState, selfID int64, query string) (Dialog, error) {
	if id, err := strconv.ParseInt(query, 10, 64); err == nil {
		dialog := Dialog{ID: query, Name: query}
		switch {
		case id < -1000000000000:
			channel := -1000000000000 - id
			hash, found, err := state.GetChannelAccessHash(ctx, selfID, channel)
			if err != nil {
				return Dialog{}, err
			}
			if !found {
				return Dialog{}, errors.New("channel access hash is missing")
			}
			dialog.Type, dialog.peer = "channel", &tg.InputPeerChannel{ChannelID: channel, AccessHash: hash}
		case id < 0:
			dialog.Type, dialog.peer = "group", &tg.InputPeerChat{ChatID: -id}
		default:
			if id <= 0 {
				return Dialog{}, errors.New("invalid user id")
			}
			dialog.Type = "user"
			if id == selfID {
				dialog.peer = &tg.InputPeerSelf{}
				return dialog, nil
			}
			hash, found, err := state.userAccessHash(ctx, selfID, id)
			if err != nil {
				return Dialog{}, err
			}
			if !found {
				return Dialog{}, errors.New("user is absent from the dialog index; username required")
			}
			dialog.peer = &tg.InputPeerUser{UserID: id, AccessHash: hash}
		}
		return dialog, nil
	}
	result, err := api.ContactsResolveUsername(ctx, &tg.ContactsResolveUsernameRequest{Username: strings.TrimPrefix(query, "@")})
	if err != nil {
		return Dialog{}, err
	}
	if result == nil || result.Peer == nil {
		return Dialog{}, errors.New("username returned no peer")
	}
	dialogs := mapDialogPage([]tg.DialogClass{&tg.Dialog{Peer: result.Peer}}, result.Chats, result.Users)
	if len(dialogs) != 1 || dialogs[0].peer == nil {
		return Dialog{}, errors.New("username returned no usable peer")
	}
	if err := state.cacheStoryPeers(ctx, selfID, result.Chats, result.Users); err != nil {
		return Dialog{}, err
	}
	return dialogs[0], nil
}

type peerInfoAPI interface {
	ChannelsGetChannels(context.Context, []tg.InputChannelClass) (tg.MessagesChatsClass, error)
	MessagesGetChats(context.Context, []int64) (tg.MessagesChatsClass, error)
	UsersGetUsers(context.Context, []tg.InputUserClass) ([]tg.UserClass, error)
}

// DialogInfo asks Telegram for the current name, photo and state of a chat
// resolved by ResolveDialog, for chats the dialog list did not return
// (an archive folder Telegram could not page through, #136).
func (a *Account) DialogInfo(ctx context.Context, dialog Dialog) (Dialog, error) {
	return dialogInfo(ctx, a.API(), dialog)
}

func dialogInfo(ctx context.Context, api peerInfoAPI, dialog Dialog) (Dialog, error) {
	var (
		peer  tg.PeerClass
		chats []tg.ChatClass
		users []tg.UserClass
		err   error
	)
	switch input := dialog.peer.(type) {
	case *tg.InputPeerChannel:
		peer = &tg.PeerChannel{ChannelID: input.ChannelID}
		var result tg.MessagesChatsClass
		if result, err = api.ChannelsGetChannels(ctx, []tg.InputChannelClass{&tg.InputChannel{ChannelID: input.ChannelID, AccessHash: input.AccessHash}}); err == nil {
			chats = result.GetChats()
		}
	case *tg.InputPeerChat:
		peer = &tg.PeerChat{ChatID: input.ChatID}
		var result tg.MessagesChatsClass
		if result, err = api.MessagesGetChats(ctx, []int64{input.ChatID}); err == nil {
			chats = result.GetChats()
		}
	case *tg.InputPeerUser:
		peer = &tg.PeerUser{UserID: input.UserID}
		users, err = api.UsersGetUsers(ctx, []tg.InputUserClass{&tg.InputUser{UserID: input.UserID, AccessHash: input.AccessHash}})
	default:
		return Dialog{}, errors.New("dialog has no reusable access hash")
	}
	if err != nil {
		return Dialog{}, err
	}
	items := mapDialogPage([]tg.DialogClass{&tg.Dialog{Peer: peer}}, chats, users)
	if len(items) != 1 || items[0].ID != dialog.ID {
		return Dialog{}, errors.New("Telegram returned no matching chat")
	}
	item := items[0]
	if item.peer == nil {
		item.peer = dialog.peer
	}
	return item, nil
}
