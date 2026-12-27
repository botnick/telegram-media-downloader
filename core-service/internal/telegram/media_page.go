package telegram

import (
	"context"
	"errors"
	"fmt"

	"github.com/gotd/td/telegram/thumbnail"
	"github.com/gotd/td/tg"
)

// Looking through a chat's media on Telegram before anything is downloaded.

// The kinds a media page can be limited to, as Telegram's own search does.
const (
	MediaVisual = "visual" // photos and videos
	MediaPhotos = "photos"
	MediaVideos = "videos"
	MediaFiles  = "files"
	MediaMusic  = "music"
	MediaVoice  = "voice" // voice and round video messages
	MediaGIFs   = "gifs"
)

func mediaFilter(kind string) tg.MessagesFilterClass {
	switch kind {
	case MediaVisual:
		return &tg.InputMessagesFilterPhotoVideo{}
	case MediaPhotos:
		return &tg.InputMessagesFilterPhotos{}
	case MediaVideos:
		return &tg.InputMessagesFilterVideo{}
	case MediaFiles:
		return &tg.InputMessagesFilterDocument{}
	case MediaMusic:
		return &tg.InputMessagesFilterMusic{}
	case MediaVoice:
		return &tg.InputMessagesFilterRoundVoice{}
	case MediaGIFs:
		return &tg.InputMessagesFilterGif{}
	}
	return nil
}

// ValidMediaKind reports whether kind names one of the media kinds.
func ValidMediaKind(kind string) bool { return mediaFilter(kind) != nil }

// MediaRequest asks for the newest messages of one kind older than OffsetID
// (0 = from the newest), sent before Before (unix seconds, 0 = any time) and
// containing Query.
type MediaRequest struct {
	Kind, Query             string
	OffsetID, Before, Limit int
}

// MediaPage is one page, newest first. NextOffset continues after it.
type MediaPage struct {
	Messages   []*tg.Message
	Dialog     Dialog // the chat, with its current name
	Total      int    // how many Telegram counts in all
	NextOffset int
	Done       bool
}

type searchAPI interface {
	MessagesSearch(context.Context, *tg.MessagesSearchRequest) (tg.MessagesMessagesClass, error)
}

func (a *Account) MediaPage(ctx context.Context, dialog Dialog, request MediaRequest) (MediaPage, error) {
	page, err := fetchMediaPage(ctx, a.API(), dialog, request)
	err = retryLostConnection(ctx, err, func() (e error) {
		page, e = fetchMediaPage(ctx, a.API(), dialog, request)
		return e
	})
	return page, err
}

func fetchMediaPage(ctx context.Context, api searchAPI, dialog Dialog, request MediaRequest) (MediaPage, error) {
	var page MediaPage
	filter := mediaFilter(request.Kind)
	if filter == nil {
		return page, fmt.Errorf("unknown media kind %q", request.Kind)
	}
	peer, err := dialogPeer(dialog)
	if err != nil {
		return page, err
	}
	if request.OffsetID < 0 || request.Before < 0 {
		return page, errors.New("invalid media bounds")
	}
	limit := request.Limit
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	result, err := api.MessagesSearch(ctx, &tg.MessagesSearchRequest{Peer: dialog.peer, Q: request.Query, Filter: filter,
		MaxDate: request.Before, OffsetID: request.OffsetID, Limit: limit})
	if err != nil {
		return page, err
	}
	raw, users, chats, err := historyMessages(result)
	if err != nil {
		return page, err
	}
	page.Dialog = namedDialog(dialog, peer, users, chats)
	switch result := result.(type) {
	case *tg.MessagesMessages:
		page.Total, page.Done = len(raw), true
	case *tg.MessagesMessagesSlice:
		page.Total = result.Count
	case *tg.MessagesChannelMessages:
		page.Total = result.Count
	}
	for _, message := range raw {
		if message == nil {
			continue
		}
		id := message.GetID()
		if id <= 0 || request.OffsetID > 0 && id >= request.OffsetID {
			continue
		}
		if page.NextOffset == 0 || id < page.NextOffset {
			page.NextOffset = id
		}
		if m, ok := message.(*tg.Message); ok && samePeer(m.PeerID, peer) {
			page.Messages = append(page.Messages, m)
		}
	}
	if page.NextOffset == 0 {
		page.Done = true // nothing older came back
	}
	return page, nil
}

// PreviewAttachment is a small picture of a message's media: the smallest
// size at least want pixels wide or high, or the largest there is. It
// reports false when Telegram has none.
func PreviewAttachment(message *tg.Message, want int) (Attachment, bool) {
	media, err := MessageAttachment(message)
	if err != nil {
		return Attachment{}, false
	}
	var sizes []tg.PhotoSizeClass
	photo, doc := messageMedia(message)
	if doc != nil {
		sizes = doc.Thumbs
	} else if photo != nil {
		sizes = photo.Sizes
	}
	name, bytes, best := "", 0, 0
	for _, raw := range sizes {
		var kind string
		var side, size int
		switch s := raw.(type) {
		case *tg.PhotoSize:
			kind, side, size = s.Type, max(s.W, s.H), s.Size
		case *tg.PhotoSizeProgressive:
			kind, side = s.Type, max(s.W, s.H)
			for _, n := range s.Sizes {
				size = max(size, n)
			}
		}
		if kind == "" || size <= 0 || side <= 0 {
			continue
		}
		if best == 0 || best < want && side > best || side >= want && side < best {
			name, bytes, best = kind, size, side
		}
	}
	if name == "" {
		return Attachment{}, false
	}
	out := Attachment{Identity: MediaIdentity{Kind: "photo", ID: media.Identity.ID, Size: int64(bytes)}, GroupID: media.GroupID, MessageID: media.MessageID, DC: media.DC}
	if doc != nil {
		out.Location = doc.AsInputDocumentFileLocation(name)
	} else {
		out.Location = &tg.InputPhotoFileLocation{ID: photo.ID, AccessHash: photo.AccessHash, FileReference: photo.FileReference, ThumbSize: name}
	}
	return out, true
}

// BlurredJPEG is the tiny picture Telegram sends inside the message itself.
func (f MediaFacts) BlurredJPEG() []byte {
	if len(f.Thumb) == 0 {
		return nil
	}
	data, err := thumbnail.Expand(f.Thumb)
	if err != nil {
		return nil
	}
	return data
}
