package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tg"
)

// Message archive (#126).
//
// A chat with archiveMessages on keeps every message in tgdl_chat_messages:
// text with formatting, sender, reply, forward origin, forum topic, album,
// service events and which media it had. History backfill fills it for the
// range it reads (all messages, not only those the media filters accept),
// and the live monitor adds new and edited messages. A message deleted on
// Telegram stays, with deleted_at set. The conversation view and exports
// read only this table and the media catalog, so they work offline.

// archiveMessagesOn reports whether a chat archives its messages.
func archiveMessagesOn(cfg map[string]any, groupID string) bool {
	group := configuredGroups(cfg)[groupID]
	return group != nil && group["archiveMessages"] == true
}

// peerGroupID maps a message peer to the catalog's chat ID.
func peerGroupID(peer tg.PeerClass) (groupID string, channelID int64) {
	switch p := peer.(type) {
	case *tg.PeerChannel:
		return strconv.FormatInt(-1000000000000-p.ChannelID, 10), p.ChannelID
	case *tg.PeerChat:
		return strconv.FormatInt(-p.ChatID, 10), 0
	case *tg.PeerUser:
		return strconv.FormatInt(p.UserID, 10), 0
	}
	return "", 0
}

// archiveNames resolves sender and forward names from the users and chats
// Telegram sent with the messages.
type archiveNames struct {
	users map[int64]string
	chats map[int64]string
}

func newArchiveNames(users []tg.UserClass, chats []tg.ChatClass) archiveNames {
	n := archiveNames{users: map[int64]string{}, chats: map[int64]string{}}
	for _, raw := range users {
		u, ok := raw.(*tg.User)
		if !ok {
			continue
		}
		name := strings.TrimSpace(u.FirstName + " " + u.LastName)
		if name == "" && u.Username != "" {
			name = "@" + u.Username
		}
		if name == "" && u.Deleted {
			name = "Deleted account"
		}
		if name != "" {
			n.users[u.ID] = name
		}
	}
	for _, raw := range chats {
		switch c := raw.(type) {
		case *tg.Channel:
			n.chats[c.ID] = c.Title
		case *tg.Chat:
			n.chats[c.ID] = c.Title
		case *tg.ChannelForbidden:
			n.chats[c.ID] = c.Title
		case *tg.ChatForbidden:
			n.chats[c.ID] = c.Title
		}
	}
	return n
}

func archiveNamesFromUpdates(u tg.UpdatesClass) archiveNames {
	switch v := u.(type) {
	case *tg.Updates:
		return newArchiveNames(v.Users, v.Chats)
	case *tg.UpdatesCombined:
		return newArchiveNames(v.Users, v.Chats)
	}
	return newArchiveNames(nil, nil)
}

func (n archiveNames) peer(p tg.PeerClass) (id, name string) {
	switch v := p.(type) {
	case *tg.PeerUser:
		return strconv.FormatInt(v.UserID, 10), n.users[v.UserID]
	case *tg.PeerChannel:
		return strconv.FormatInt(-1000000000000-v.ChannelID, 10), n.chats[v.ChannelID]
	case *tg.PeerChat:
		return strconv.FormatInt(-v.ChatID, 10), n.chats[v.ChatID]
	}
	return "", ""
}

// archivedMessage is one row of tgdl_chat_messages.
type archivedMessage struct {
	groupID, accountID   string
	channelID            int64
	messageID            int
	date, editDate       int
	senderID, senderName string
	postAuthor           string
	text                 string
	entities             string
	replyTo, topicID     int
	forward              string
	groupedID            int64
	service              string
	mediaKind, mediaName string
}

type archiveEntity struct {
	Type   string `json:"t"`
	Offset int    `json:"o"`
	Length int    `json:"l"`
	URL    string `json:"u,omitempty"`
	Lang   string `json:"lang,omitempty"`
	User   int64  `json:"user,omitempty"`
}

func encodeEntities(list []tg.MessageEntityClass) string {
	out := make([]archiveEntity, 0, len(list))
	for _, raw := range list {
		e := archiveEntity{Offset: raw.GetOffset(), Length: raw.GetLength()}
		switch v := raw.(type) {
		case *tg.MessageEntityBold:
			e.Type = "bold"
		case *tg.MessageEntityItalic:
			e.Type = "italic"
		case *tg.MessageEntityUnderline:
			e.Type = "underline"
		case *tg.MessageEntityStrike:
			e.Type = "strike"
		case *tg.MessageEntitySpoiler:
			e.Type = "spoiler"
		case *tg.MessageEntityCode:
			e.Type = "code"
		case *tg.MessageEntityPre:
			e.Type, e.Lang = "pre", v.Language
		case *tg.MessageEntityTextURL:
			e.Type, e.URL = "text_url", v.URL
		case *tg.MessageEntityURL:
			e.Type = "url"
		case *tg.MessageEntityEmail:
			e.Type = "email"
		case *tg.MessageEntityMention:
			e.Type = "mention"
		case *tg.MessageEntityMentionName:
			e.Type, e.User = "mention_name", v.UserID
		case *tg.MessageEntityHashtag:
			e.Type = "hashtag"
		case *tg.MessageEntityBlockquote:
			e.Type = "blockquote"
		default:
			continue
		}
		out = append(out, e)
	}
	if len(out) == 0 {
		return ""
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// serviceText describes a service message as {"a": action, ...details}.
func serviceText(action tg.MessageActionClass, names archiveNames) string {
	m := map[string]any{}
	switch v := action.(type) {
	case *tg.MessageActionChatCreate:
		m["a"], m["title"] = "create", v.Title
	case *tg.MessageActionChannelCreate:
		m["a"], m["title"] = "create", v.Title
	case *tg.MessageActionChatEditTitle:
		m["a"], m["title"] = "title", v.Title
	case *tg.MessageActionChatEditPhoto:
		m["a"] = "photo"
	case *tg.MessageActionChatDeletePhoto:
		m["a"] = "photo_removed"
	case *tg.MessageActionChatAddUser:
		var who []string
		for _, id := range v.Users {
			if name := names.users[id]; name != "" {
				who = append(who, name)
			}
		}
		m["a"], m["users"] = "join", who
	case *tg.MessageActionChatJoinedByLink, *tg.MessageActionChatJoinedByRequest:
		m["a"] = "join"
	case *tg.MessageActionChatDeleteUser:
		m["a"], m["users"] = "leave", []string{names.users[v.UserID]}
	case *tg.MessageActionPinMessage:
		m["a"] = "pin"
	case *tg.MessageActionTopicCreate:
		m["a"], m["title"] = "topic_create", v.Title
	case *tg.MessageActionTopicEdit:
		m["a"], m["title"] = "topic_edit", v.Title
	case *tg.MessageActionChatMigrateTo, *tg.MessageActionChannelMigrateFrom:
		m["a"] = "migrate"
	case *tg.MessageActionGroupCall:
		m["a"] = "call"
	case *tg.MessageActionHistoryClear:
		m["a"] = "history_clear"
	default:
		name := strings.TrimPrefix(action.TypeName(), "messageAction")
		m["a"], m["raw"] = "other", name
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// mediaOf names what a message carries, for the conversation view.
func mediaOf(message *tg.Message) (kind, name, extra string) {
	if message.Media == nil {
		return "", "", ""
	}
	if attachment, err := telegram.MessageAttachment(message); err == nil {
		return attachment.Type, attachment.Name, ""
	}
	switch v := message.Media.(type) {
	case *tg.MessageMediaPoll:
		var b strings.Builder
		b.WriteString(v.Poll.Question.Text)
		for _, answer := range v.Poll.Answers {
			b.WriteString("\n• ")
			b.WriteString(answer.GetText().Text)
		}
		return "poll", "", b.String()
	case *tg.MessageMediaGeo, *tg.MessageMediaGeoLive:
		return "location", "", ""
	case *tg.MessageMediaVenue:
		return "location", v.Title, ""
	case *tg.MessageMediaContact:
		return "contact", strings.TrimSpace(v.FirstName + " " + v.LastName), ""
	case *tg.MessageMediaDice:
		return "dice", v.Emoticon, ""
	case *tg.MessageMediaWebPage, *tg.MessageMediaEmpty:
		return "", "", ""
	}
	return "other", "", ""
}

// archiveRow turns a Telegram message into a row; ok is false for messages
// that cannot be archived (empty or unknown peers).
func archiveRow(accountID string, raw tg.MessageClass, names archiveNames) (archivedMessage, bool) {
	r := archivedMessage{accountID: accountID}
	switch m := raw.(type) {
	case *tg.Message:
		r.groupID, r.channelID = peerGroupID(m.PeerID)
		r.messageID, r.date = m.ID, m.Date
		if edit, ok := m.GetEditDate(); ok && !m.EditHide {
			r.editDate = edit
		}
		r.text = m.Message
		r.entities = encodeEntities(m.Entities)
		switch {
		case m.FromID != nil:
			r.senderID, r.senderName = names.peer(m.FromID)
		case m.Out:
			// Sent by the archiving account itself.
			r.senderID = "self"
		default:
			// Channel posts and private chats name the peer.
			r.senderID, r.senderName = names.peer(m.PeerID)
		}
		r.postAuthor = m.PostAuthor
		if reply, ok := m.ReplyTo.(*tg.MessageReplyHeader); ok {
			// A forum message "replies" to its topic's first message; only
			// a reply inside the topic is a real reply.
			if !reply.ForumTopic || reply.ReplyToTopID != 0 {
				r.replyTo = reply.ReplyToMsgID
			}
		}
		r.topicID = telegram.MessageTopicID(m)
		if fwd, ok := m.GetFwdFrom(); ok {
			f := map[string]any{"date": fwd.Date}
			if fwd.FromID != nil {
				id, name := names.peer(fwd.FromID)
				f["id"] = id
				if name != "" {
					f["name"] = name
				}
			}
			if fwd.FromName != "" {
				f["name"] = fwd.FromName
			}
			if fwd.PostAuthor != "" {
				f["author"] = fwd.PostAuthor
			}
			b, _ := json.Marshal(f)
			r.forward = string(b)
		}
		r.groupedID = m.GroupedID
		var extra string
		r.mediaKind, r.mediaName, extra = mediaOf(m)
		if extra != "" && r.text == "" {
			r.text = extra
		}
	case *tg.MessageService:
		r.groupID, r.channelID = peerGroupID(m.PeerID)
		r.messageID, r.date = m.ID, m.Date
		if m.FromID != nil {
			r.senderID, r.senderName = names.peer(m.FromID)
		}
		if reply, ok := m.ReplyTo.(*tg.MessageReplyHeader); ok && reply.ForumTopic {
			r.topicID = reply.ReplyToMsgID
			if reply.ReplyToTopID != 0 {
				r.topicID = reply.ReplyToTopID
			}
		}
		r.service = serviceText(m.Action, names)
	default:
		return r, false
	}
	return r, r.groupID != "" && r.messageID > 0
}

type execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func nullText(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func nullNum[T int | int64](v T) any {
	if v == 0 {
		return nil
	}
	return v
}

// storeArchived inserts or updates one message. An edit replaces text,
// formatting and media; the first date, deletion mark and known sender name
// are kept, and a trigger files the text from before under
// tgdl_message_edits. A copy older than the stored one (a history page that
// was read before the edit came in) changes no text.
func storeArchived(ctx context.Context, db execer, r archivedMessage, now int64) error {
	_, err := db.ExecContext(ctx, `INSERT INTO tgdl_chat_messages(group_id,message_id,account_id,channel_id,date,edit_date,sender_id,sender_name,post_author,text,entities,reply_to,topic_id,forward,grouped_id,service,media_kind,media_name,archived_at)
		VALUES(?,?,?,?,?,?,?,COALESCE(?,(SELECT sender_name FROM tgdl_chat_messages WHERE group_id=? AND sender_id=? AND sender_name IS NOT NULL ORDER BY date DESC LIMIT 1)),?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(group_id,message_id) DO UPDATE SET
			edit_date=NULLIF(MAX(COALESCE(excluded.edit_date,0),COALESCE(edit_date,0)),0), sender_id=COALESCE(excluded.sender_id,sender_id),
			sender_name=COALESCE(excluded.sender_name,sender_name), post_author=COALESCE(excluded.post_author,post_author),
			text=CASE WHEN COALESCE(excluded.edit_date,0)<COALESCE(edit_date,0) THEN text ELSE excluded.text END,
			entities=CASE WHEN COALESCE(excluded.edit_date,0)<COALESCE(edit_date,0) THEN entities ELSE excluded.entities END, reply_to=COALESCE(excluded.reply_to,reply_to), topic_id=COALESCE(excluded.topic_id,topic_id),
			forward=COALESCE(excluded.forward,forward), grouped_id=COALESCE(excluded.grouped_id,grouped_id), service=COALESCE(excluded.service,service),
			media_kind=COALESCE(excluded.media_kind,media_kind), media_name=COALESCE(excluded.media_name,media_name)`,
		r.groupID, r.messageID, r.accountID, r.channelID, r.date, nullNum(r.editDate), nullText(r.senderID), nullText(r.senderName), r.groupID, r.senderID,
		nullText(r.postAuthor), r.text, nullText(r.entities), nullNum(r.replyTo), nullNum(r.topicID), nullText(r.forward), nullNum(r.groupedID),
		nullText(r.service), nullText(r.mediaKind), nullText(r.mediaName), now)
	return err
}

// archiveMessages stores the messages of chats that archive them. Errors are
// logged, never returned: the archive must not stop downloads.
func (a *App) archiveMessages(ctx context.Context, accountID string, list []tg.MessageClass, names archiveNames) int {
	if len(list) == 0 {
		return 0
	}
	cfg, err := a.config.Load(ctx)
	if err != nil {
		return 0
	}
	var rows []archivedMessage
	for _, raw := range list {
		r, ok := archiveRow(accountID, raw, names)
		if ok && archiveMessagesOn(cfg, r.groupID) {
			rows = append(rows, r)
		}
	}
	if len(rows) == 0 {
		return 0
	}
	tx, err := a.db.Writer.BeginTx(ctx, nil)
	if err != nil {
		a.logf("message archive: %v", err)
		return 0
	}
	now := time.Now().UnixMilli()
	for _, r := range rows {
		if err := storeArchived(ctx, tx, r, now); err != nil {
			_ = tx.Rollback()
			a.logf("message archive: %v", err)
			return 0
		}
	}
	if err := tx.Commit(); err != nil {
		a.logf("message archive: %v", err)
		return 0
	}
	a.notifyUnseen() // unseen badges (#148)
	return len(rows)
}

// archiveLiveMessage is the engine's MessageArchiver.
func (a *App) archiveLiveMessage(ctx context.Context, accountID string, message tg.MessageClass, updates tg.UpdatesClass) {
	a.albums.note(message)
	a.unsent.remember(ctx, accountID, message, updates)
	a.archiveMessages(ctx, accountID, []tg.MessageClass{message}, archiveNamesFromUpdates(updates))
	a.recordPosts(ctx, []tg.MessageClass{message})
}

// archiveHistoryPage stores a backfill page.
func (a *App) archiveHistoryPage(ctx context.Context, accountID string, page telegram.HistoryPage) {
	var names archiveNames
	if page.Entities != nil {
		names = newArchiveNames(page.Entities.Users, page.Entities.Chats)
	} else {
		names = newArchiveNames(nil, nil)
	}
	a.archiveMessages(ctx, accountID, page.Messages, names)
	a.recordPosts(ctx, page.Messages)
}

// markArchivedDeleted keeps deleted messages and marks them. Channel IDs are
// global; other message IDs are per account.
func (a *App) markArchivedDeleted(ctx context.Context, account string, channel int64, ids []int) {
	now := time.Now().UnixMilli()
	for start := 0; start < len(ids); start += 500 {
		part := ids[start:min(start+500, len(ids))]
		marks := make([]string, 0, len(part))
		args := []any{now}
		for _, id := range part {
			if id > 0 {
				marks = append(marks, "?")
				args = append(args, id)
			}
		}
		if len(marks) == 0 {
			continue
		}
		where := `message_id IN (` + strings.Join(marks, ",") + `) AND channel_id=?`
		args = append(args, channel)
		if channel == 0 {
			where += ` AND account_id=?`
			args = append(args, account)
		}
		if _, err := a.db.Writer.ExecContext(ctx, `UPDATE tgdl_chat_messages SET deleted_at=COALESCE(deleted_at,?) WHERE `+where, args...); err != nil {
			a.logf("message archive: mark deleted: %v", err)
		}
	}
}
