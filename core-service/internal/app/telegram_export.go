package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
)

// Reading an export made by Telegram Desktop (result.json). It is read as a
// stream, so its size does not matter. The format is that of tdesktop's
// export_output_json.cpp; fields of other versions are read as far as they go.

const (
	// Messages from before a group became a supergroup are exported with their
	// number minus a billion. Here they get numbers above all others of the
	// chat; the date still puts them first.
	exportOldGroup = 1_000_000_000
	exportOldID    = 2_000_000_000
	exportMaxID    = 1<<31 - 1
	// A chat that is not known by its number in Telegram gets one below this:
	// far from all of Telegram's, and still exact in the browser.
	exportOwnChat = -8_000_000_000_000_000
)

// exportLeftOut is what stands in place of a file that was not exported.
var exportLeftOut = regexp.MustCompile(`\((?:File|Photo) (?:not included|exceeds maximum size|unavailable)`)

var errNotExport = errors.New("no chats in this file")

// exportHead is what an export says about a chat before its messages.
type exportHead struct {
	Name, Type string
	ID         int64
	self       int64 // whose export it is, 0 when it does not say

	// An export made of web pages does not say which chat it is.
	page     string // the folder of its pages, "" for result.json
	selfName string
	target   string // the chat it goes to, when that is not the one it is from
}

// key tells the chats of an export apart.
func (h exportHead) key() string {
	if h.page != "" {
		return "page:" + h.page
	}
	return h.groupID()
}

// aim says which chat of this server the messages belong to.
func (h *exportHead) aim(id, kind string) {
	h.target, h.ID = id, 0
	switch n, _ := strconv.ParseInt(id, 10, 64); {
	case n <= exportOwnChat:
		h.Type = map[string]string{"group": "private_group", "bot": "bot_chat", "channel": "own_channel"}[kind]
	case n < -1000000000000:
		if h.ID, h.Type = -1000000000000-n, "private_supergroup"; kind == "channel" {
			h.Type = "private_channel"
		}
	case n < 0:
		h.ID, h.Type = -n, "private_group"
	default:
		if h.ID, h.Type = n, "personal_chat"; kind == "bot" {
			h.Type = "bot_chat"
		}
	}
}

func (h exportHead) channel() bool {
	return strings.HasSuffix(h.Type, "_channel") || strings.HasSuffix(h.Type, "_supergroup")
}

func (h exportHead) groupID() string {
	switch {
	case h.page != "" || h.target != "":
		return h.target
	case h.channel():
		return strconv.FormatInt(-1000000000000-h.ID, 10)
	case h.Type == "private_group":
		return strconv.FormatInt(-h.ID, 10)
	}
	return strconv.FormatInt(h.ID, 10)
}

// kind is the chat's type as the rest of the program names it.
func (h exportHead) kind() string {
	switch {
	case strings.HasSuffix(h.Type, "_channel"):
		return "channel"
	case strings.HasSuffix(h.Type, "group"):
		return "group"
	case h.Type == "bot_chat":
		return "bot"
	}
	return "user"
}

func (h exportHead) title() string {
	switch {
	case strings.TrimSpace(h.Name) != "":
		return h.Name
	case h.Type == "saved_messages":
		return "Saved Messages"
	case h.Type == "replies":
		return "Replies"
	}
	return "Deleted account"
}

type exportPart struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	Href     string          `json:"href"`
	Language string          `json:"language"`
	User     json.RawMessage `json:"user_id"`
}

type exportMessage struct {
	ID            int64           `json:"id"`
	Type          string          `json:"type"`
	Date          string          `json:"date"`
	Unix          string          `json:"date_unixtime"`
	Edited        string          `json:"edited"`
	EditedUnix    string          `json:"edited_unixtime"`
	From          string          `json:"from"`
	FromID        json.RawMessage `json:"from_id"`
	Actor         string          `json:"actor"`
	ActorID       json.RawMessage `json:"actor_id"`
	Action        string          `json:"action"`
	Title         string          `json:"title"`
	NewTitle      string          `json:"new_title"`
	Members       []string        `json:"members"`
	Author        string          `json:"author"`
	ForwardedFrom *string         `json:"forwarded_from"`
	ForwardedID   json.RawMessage `json:"forwarded_from_id"`
	ReplyTo       int64           `json:"reply_to_message_id"`
	ReplyPeer     json.RawMessage `json:"reply_to_peer_id"`
	Photo         string          `json:"photo"`
	File          string          `json:"file"`
	FileName      string          `json:"file_name"`
	MediaType     string          `json:"media_type"`
	Mime          string          `json:"mime_type"`
	Width         int             `json:"width"`
	Height        int             `json:"height"`
	Seconds       int64           `json:"duration_seconds"`
	Place         string          `json:"place_name"`
	Location      json.RawMessage `json:"location_information"`
	Contact       *struct {
		First string `json:"first_name"`
		Last  string `json:"last_name"`
	} `json:"contact_information"`
	Poll *struct {
		Question json.RawMessage `json:"question"`
		Answers  []struct {
			Text json.RawMessage `json:"text"`
		} `json:"answers"`
	} `json:"poll"`
	Todo *struct {
		Title   json.RawMessage `json:"title"`
		Answers []struct {
			Text json.RawMessage `json:"text"`
		} `json:"answers"`
	} `json:"todo_list"`
	Game     string          `json:"game_title"`
	Text     json.RawMessage `json:"text"`
	Entities json.RawMessage `json:"text_entities"`
	Rich     json.RawMessage `json:"rich_message"`

	words string // a web page's sentence about the chat
}

// decodeLoose forgives a field of an unexpected type: the rest of the value
// is read all the same.
func decodeLoose(dec *json.Decoder, v any) error {
	err := dec.Decode(v)
	var other *json.UnmarshalTypeError
	if errors.As(err, &other) {
		return nil
	}
	return err
}

// readExport calls chat for every chat in the file. chat returns what to do
// with each message, or nil to pass over them.
func readExport(r io.Reader, chat func(exportHead) (func(*exportMessage) error, error)) error {
	dec := json.NewDecoder(r)
	var self int64
	chats := 0
	readChat := func(head exportHead) (func(key string) (bool, error), func() exportHead) {
		return func(key string) (bool, error) {
			switch key {
			case "name":
				return true, decodeLoose(dec, &head.Name)
			case "type":
				return true, decodeLoose(dec, &head.Type)
			case "id":
				return true, decodeLoose(dec, &head.ID)
			case "messages":
				chats++
				head.self = self
				each, err := chat(head)
				if err != nil {
					return true, err
				}
				return true, exportList(dec, func() error {
					if each == nil {
						var skip json.RawMessage
						return dec.Decode(&skip)
					}
					m := &exportMessage{}
					if err := decodeLoose(dec, m); err != nil {
						return err
					}
					return each(m)
				})
			}
			return false, nil
		}, func() exportHead { return head }
	}
	single, _ := readChat(exportHead{})
	err := exportObject(dec, func(key string) (bool, error) {
		switch key {
		case "personal_information":
			var me struct {
				ID int64 `json:"user_id"`
			}
			err := decodeLoose(dec, &me)
			self = me.ID
			return true, err
		case "chats", "left_chats":
			return true, exportObject(dec, func(key string) (bool, error) {
				if key != "list" {
					return false, nil
				}
				return true, exportList(dec, func() error {
					one, _ := readChat(exportHead{})
					return exportObject(dec, one)
				})
			})
		}
		return single(key)
	})
	if err == nil && chats == 0 {
		return errNotExport
	}
	return err
}

// exportObject calls field for each key of the object that comes next; field
// says whether it read the value.
func exportObject(dec *json.Decoder, field func(key string) (bool, error)) error {
	if t, err := dec.Token(); err != nil {
		return err
	} else if t != json.Delim('{') {
		return errNotExport
	}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		read, err := field(t.(string))
		if err == nil && !read {
			var skip json.RawMessage
			err = dec.Decode(&skip)
		}
		if err != nil {
			return err
		}
	}
	_, err := dec.Token()
	return err
}

func exportList(dec *json.Decoder, item func() error) error {
	if t, err := dec.Token(); err != nil {
		return err
	} else if t != json.Delim('[') {
		return errNotExport
	}
	for dec.More() {
		if err := item(); err != nil {
			return err
		}
	}
	_, err := dec.Token()
	return err
}

// exportPeer turns "user12", "channel12" or "chat12" into the ID used here.
// Exports from before 2021 have the bare number of a user.
func exportPeer(raw json.RawMessage) string {
	id := strings.Trim(string(raw), `"`)
	number := strings.TrimLeftFunc(id, unicode.IsLetter)
	n, err := strconv.ParseInt(number, 10, 64)
	if err != nil || n <= 0 {
		return ""
	}
	switch strings.TrimSuffix(id, number) {
	case "channel":
		n = -1000000000000 - n
	case "chat":
		n = -n
	}
	return strconv.FormatInt(n, 10)
}

// exportTime prefers the unix time; older exports only have the local time of
// the computer that made them.
func exportTime(unix, local string) int {
	if n, err := strconv.Atoi(unix); err == nil {
		return n
	}
	if t, err := time.ParseInLocation("2006-01-02T15:04:05", local, time.Local); err == nil && t.Unix() > 0 {
		return int(t.Unix())
	}
	return 0
}

// exportText reads a text: a string, or a list of strings and formatted parts.
func exportText(raw json.RawMessage) (string, string) {
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return plain, ""
	}
	var parts []json.RawMessage
	if json.Unmarshal(raw, &parts) != nil {
		return "", ""
	}
	var text strings.Builder
	var entities []archiveEntity
	at := 0
	for _, one := range parts {
		var p exportPart
		if json.Unmarshal(one, &p.Text) != nil {
			p = exportPart{}
			_ = json.Unmarshal(one, &p)
		}
		text.WriteString(p.Text)
		length := len(utf16.Encode([]rune(p.Text)))
		e := archiveEntity{Type: p.Type, Offset: at, Length: length}
		at += length
		switch p.Type {
		case "bold", "italic", "underline", "spoiler", "code", "email", "mention", "hashtag", "blockquote":
		case "strikethrough":
			e.Type = "strike"
		case "pre":
			e.Lang = p.Language
		case "link":
			e.Type = "url"
		case "text_link":
			e.Type, e.URL = "text_url", p.Href
		case "mention_name":
			e.User, _ = strconv.ParseInt(strings.Trim(string(p.User), `"`), 10, 64)
		default:
			continue
		}
		if length > 0 {
			entities = append(entities, e)
		}
	}
	if len(entities) == 0 {
		return text.String(), ""
	}
	b, _ := json.Marshal(entities)
	return text.String(), string(b)
}

// exportRichText collects the words of an article-like message.
func exportRichText(raw json.RawMessage) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	var out []string
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, one := range v {
				walk(one)
			}
		case map[string]any:
			if s, ok := v["text"].(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			} else {
				walk(v["text"])
			}
			for _, key := range []string{"title", "blocks", "items", "content", "caption"} {
				walk(v[key])
			}
		}
	}
	walk(v)
	return strings.Join(out, "\n")
}

var exportActions = map[string]string{
	"create_group": "create", "create_channel": "create", "edit_group_title": "title", "edit_group_photo": "photo", "delete_group_photo": "photo_removed",
	"invite_members": "join", "join_group_by_link": "join", "join_group_by_request": "join", "join_group_via_community": "join", "remove_members": "leave",
	"pin_message": "pin", "topic_created": "topic_create", "topic_edit": "topic_edit", "migrate_to_supergroup": "migrate", "migrate_from_group": "migrate",
	"group_call": "call", "clear_history": "history_clear",
}

func (m *exportMessage) service() string {
	out := map[string]any{}
	if a := exportActions[m.Action]; a != "" {
		out["a"] = a
	} else {
		words := strings.Split(m.Action, "_")
		for i, w := range words {
			if w != "" {
				words[i] = strings.ToUpper(w[:1]) + w[1:]
			}
		}
		if out["a"], out["raw"] = "other", strings.Join(words, ""); m.words != "" {
			out["raw"], out["text"] = "", m.words
		}
	}
	if title := firstNonEmpty(m.NewTitle, m.Title); title != "" {
		out["title"] = title
	}
	if a := out["a"]; (a == "join" || a == "leave") && len(m.Members) > 0 {
		out["users"] = m.Members
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// exportFile is the file of a message: where it is in the export, "" when it
// was left out.
type exportFile struct {
	rel, name, kind, mime string
	width, height         int
	durationMs            int64
}

// media names what the message carries as mediaOf does for live messages.
func (m *exportMessage) media() (kind, name, extra string, file exportFile) {
	stored := func(p string) string {
		if exportLeftOut.MatchString(p) {
			return ""
		}
		return path.Clean(strings.ReplaceAll(p, `\`, "/"))
	}
	lines := func(head json.RawMessage, texts []json.RawMessage) string {
		out, _ := exportText(head)
		for _, t := range texts {
			line, _ := exportText(t)
			out += "\n• " + line
		}
		return out
	}
	switch {
	case m.Photo != "":
		f := exportFile{rel: stored(m.Photo), kind: "photo", width: m.Width, height: m.Height}
		if f.rel != "" {
			f.name = path.Base(f.rel)
		}
		return "photo", "", "", f
	case m.File != "":
		f := exportFile{rel: stored(m.File), name: m.FileName, mime: m.Mime, width: m.Width, height: m.Height, durationMs: m.Seconds * 1000}
		mime, _, _ := strings.Cut(strings.ToLower(m.Mime), "/")
		switch {
		case m.MediaType == "sticker":
			f.kind = "sticker"
		case m.MediaType == "animation" || m.Mime == "image/gif":
			f.kind = "gif"
		case m.MediaType == "video_message" || m.MediaType == "video_file" || mime == "video":
			f.kind = "video"
		case m.MediaType == "voice_message" || m.MediaType == "audio_file" || mime == "audio":
			f.kind = "audio"
		case mime == "image":
			f.kind = "photo"
		default:
			f.kind = "document"
		}
		if f.name == "" && f.rel != "" {
			f.name = path.Base(f.rel)
		}
		return f.kind, f.name, "", f
	case m.Poll != nil:
		answers := make([]json.RawMessage, 0, len(m.Poll.Answers))
		for _, a := range m.Poll.Answers {
			answers = append(answers, a.Text)
		}
		return "poll", "", lines(m.Poll.Question, answers), file
	case m.Todo != nil:
		tasks := make([]json.RawMessage, 0, len(m.Todo.Answers))
		for _, a := range m.Todo.Answers {
			tasks = append(tasks, a.Text)
		}
		return "other", "", lines(m.Todo.Title, tasks), file
	case len(m.Location) > 0 || m.Place != "":
		return "location", m.Place, "", file
	case m.Contact != nil:
		return "contact", strings.TrimSpace(m.Contact.First + " " + m.Contact.Last), "", file
	case m.Game != "":
		return "other", m.Game, m.Game, file
	}
	return "", "", "", file
}

// exportRows turns the messages of one chat, in their order, into rows.
type exportRows struct {
	head   exportHead
	self   map[string]bool   // the accounts here, and whose export it is
	names  map[string]string // for messages that say a name only: whose it is
	topics map[int]int       // message → its topic, once the chat has topics
}

func exportID(id int64, old bool) int {
	switch {
	case id < 0:
		id += exportOldGroup + exportOldID
	case old && id > 0:
		id += exportOldID
	}
	if id <= 0 || id > exportMaxID {
		return 0
	}
	return int(id)
}

func (x *exportRows) row(m *exportMessage) (archivedMessage, exportFile, bool) {
	r := archivedMessage{groupID: x.head.groupID(), messageID: exportID(m.ID, false), date: exportTime(m.Unix, m.Date), editDate: exportTime(m.EditedUnix, m.Edited)}
	if x.head.channel() && x.head.ID > 0 && m.ID > 0 {
		r.channelID = x.head.ID
	}
	if r.messageID == 0 || r.date == 0 || m.Type != "message" && m.Type != "service" {
		return r, exportFile{}, false
	}
	if len(m.ReplyPeer) == 0 {
		r.replyTo = exportID(m.ReplyTo, m.ID < 0)
	}
	if m.Action == "topic_created" {
		if x.topics == nil {
			x.topics = map[int]int{}
		}
		x.topics[r.messageID], r.topicID, r.replyTo = r.messageID, r.messageID, 0
	} else if topic := x.topics[r.replyTo]; topic != 0 {
		// The first message of a topic is what its messages "reply" to.
		x.topics[r.messageID], r.topicID = topic, topic
		if r.replyTo == topic {
			r.replyTo = 0
		}
	}
	from, name := m.FromID, m.From
	if m.Type == "service" {
		from, name = m.ActorID, m.Actor
	}
	if r.senderID, r.senderName = exportPeer(from), name; r.senderID == "" {
		r.senderID = x.names[name]
	}
	if x.self[r.senderID] {
		r.senderID = "self"
	}
	if m.Type == "service" {
		r.service = m.service()
		return r, exportFile{}, true
	}
	r.postAuthor = m.Author
	if m.ForwardedFrom != nil || len(m.ForwardedID) > 0 {
		f := map[string]any{}
		if id := exportPeer(m.ForwardedID); id != "" {
			f["id"] = id
		}
		if m.ForwardedFrom != nil && *m.ForwardedFrom != "" {
			f["name"] = *m.ForwardedFrom
		} else if f["id"] == nil {
			f["name"] = "Deleted account"
		}
		b, _ := json.Marshal(f)
		r.forward = string(b)
	}
	r.text, r.entities = exportText(m.Entities)
	if r.text == "" {
		r.text, r.entities = exportText(m.Text)
	}
	if r.text == "" && len(m.Rich) > 0 {
		r.text = exportRichText(m.Rich)
	}
	kind, mediaName, extra, file := m.media()
	r.mediaKind, r.mediaName = kind, mediaName
	if r.text == "" {
		r.text = extra
	}
	return r, file, true
}

// exportProblem is a reason the page has words of its own for.
type exportProblem struct{ code, text string }

func (p exportProblem) Error() string { return p.text }

func describeExportError(err error) error {
	var syntax *json.SyntaxError
	switch {
	case errors.Is(err, errNotExport):
		return exportProblem{"not_export", "this is not an export of Telegram Desktop"}
	case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &syntax) || errors.Is(err, errCutPage):
		return exportProblem{"broken", fmt.Sprintf("the export ends early or is damaged: %v", err)}
	}
	return err
}
