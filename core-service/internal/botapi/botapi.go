// Package botapi is the small part of Telegram's HTTPS Bot API that alerts
// need. A user's own account cannot push a notification to itself, and an
// account that was signed out cannot send at all, so alerts use a bot.
package botapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const DefaultBase = "https://api.telegram.org"

var tokenPattern = regexp.MustCompile(`^[0-9]{5,20}:[A-Za-z0-9_-]{30,80}$`)

// ValidToken checks the shape BotFather hands out, before any request.
func ValidToken(token string) bool { return tokenPattern.MatchString(token) }

type Client struct {
	HTTP  *http.Client
	Base  string
	Token string
}

// Error is an answer from Telegram. Network failures are plain errors.
type Error struct {
	Code        int
	Description string
	RetryAfter  time.Duration
	MigrateTo   int64
}

func (e *Error) Error() string { return "Telegram: " + e.Description }

type User struct {
	ID       int64  `json:"id"`
	Name     string `json:"first_name"`
	Username string `json:"username"`
}

type Chat struct {
	ID        int64  `json:"id"`
	Type      string `json:"type"`
	Title     string `json:"title"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

func (c Chat) DisplayName() string {
	if c.Title != "" {
		return c.Title
	}
	return strings.TrimSpace(c.FirstName + " " + c.LastName)
}

type update struct {
	Message *struct {
		Text string `json:"text"`
		Chat Chat   `json:"chat"`
	} `json:"message"`
}

func (c Client) Me(ctx context.Context) (User, error) {
	var user User
	err := c.call(ctx, "getMe", map[string]any{}, &user)
	return user, err
}

func (c Client) Send(ctx context.Context, chatID int64, text string) error {
	return c.call(ctx, "sendMessage", map[string]any{
		"chat_id": chatID, "text": text, "link_preview_options": map[string]any{"is_disabled": true},
	}, nil)
}

// Reply answers a message and returns the answer's ID, for Edit.
func (c Client) Reply(ctx context.Context, chatID, to int64, text string) (int64, error) {
	var sent struct {
		ID int64 `json:"message_id"`
	}
	err := c.call(ctx, "sendMessage", map[string]any{
		"chat_id": chatID, "text": text, "link_preview_options": map[string]any{"is_disabled": true},
		"reply_parameters": map[string]any{"message_id": to, "allow_sending_without_reply": true},
	}, &sent)
	return sent.ID, err
}

func (c Client) Edit(ctx context.Context, chatID, message int64, text string) error {
	return c.call(ctx, "editMessageText", map[string]any{
		"chat_id": chatID, "message_id": message, "text": text, "link_preview_options": map[string]any{"is_disabled": true},
	}, nil)
}

// Button is one under a message: it opens URL, or sends Data back.
type Button struct {
	Text string `json:"text"`
	URL  string `json:"url,omitempty"`
	Data string `json:"callback_data,omitempty"` // at most 64 bytes

	App *WebApp `json:"web_app,omitempty"` // only in a chat with one person
}

// Entity marks a part of a text, counted in UTF-16 units like Telegram does.
type Entity struct {
	Type   string `json:"type"` // bold, text_link
	Offset int    `json:"offset"`
	Length int    `json:"length"`
	URL    string `json:"url,omitempty"`
}

// Post is an answer with buttons and perhaps a file.
type Post struct {
	ReplyTo  int64  // 0: a message of its own
	Text     string // the caption when there is a file
	Entities []Entity
	Buttons  [][]Button

	Kind string // photo, video, audio or document
	Name string
	File io.Reader // read once
}

// SendPost sends a text, or a file of at most MaxUpload bytes. The client's
// timeout covers the upload.
func (c Client) SendPost(ctx context.Context, chatID int64, p Post) error {
	fields := map[string]any{"chat_id": chatID}
	if p.ReplyTo != 0 {
		fields["reply_parameters"] = map[string]any{"message_id": p.ReplyTo, "allow_sending_without_reply": true}
	}
	if len(p.Buttons) > 0 {
		fields["reply_markup"] = map[string]any{"inline_keyboard": p.Buttons}
	}
	if p.File == nil {
		fields["text"] = p.Text
		if len(p.Entities) > 0 {
			fields["entities"] = p.Entities
		}
		fields["link_preview_options"] = map[string]any{"is_disabled": true}
		return c.call(ctx, "sendMessage", fields, nil)
	}
	if p.Text != "" {
		fields["caption"] = p.Text
	}
	if p.Kind == "video" {
		fields["supports_streaming"] = true
	}
	reader, writer := io.Pipe()
	defer reader.Close() // ends the writer when the request failed early
	form := multipart.NewWriter(writer)
	go func() {
		for name, value := range fields {
			raw, err := json.Marshal(value)
			if err == nil {
				if text, ok := value.(string); ok {
					raw = []byte(text)
				}
				err = form.WriteField(name, string(raw))
			}
			if err != nil {
				writer.CloseWithError(err)
				return
			}
		}
		part, err := form.CreateFormFile(p.Kind, p.Name)
		if err == nil {
			_, err = io.Copy(part, p.File)
		}
		if err == nil {
			err = form.Close()
		}
		writer.CloseWithError(err)
	}()
	return c.request(ctx, "send"+strings.ToUpper(p.Kind[:1])+p.Kind[1:], form.FormDataContentType(), reader, nil)
}

// MaxUpload is what a bot may send.
const MaxUpload = 50_000_000

// Answer ends the waiting sign on a pressed button; a text is shown briefly.
func (c Client) Answer(ctx context.Context, press, text string) error {
	return c.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": press, "text": text}, nil)
}

// Busy shows "sending a photo…" and the like for a few seconds.
func (c Client) Busy(ctx context.Context, chatID int64, action string) error {
	return c.call(ctx, "sendChatAction", map[string]any{"chat_id": chatID, "action": action}, nil)
}

// Command is an entry of the bot's menu.
type Command struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

func (c Client) SetCommands(ctx context.Context, chatID int64, commands []Command) error {
	return c.call(ctx, "setMyCommands", map[string]any{"commands": commands, "scope": map[string]any{"type": "chat", "chat_id": chatID}}, nil)
}

// Update is a message somebody sent to the bot, or a button they pressed.
type Update struct {
	ID      int64    `json:"update_id"`
	Message *Message `json:"message"`
	Press   *Press   `json:"callback_query"`
}

type Press struct {
	ID      string   `json:"id"`
	From    User     `json:"from"`
	Data    string   `json:"data"`
	Message *Message `json:"message"` // the one with the button
}

type Message struct {
	ID       int64    `json:"message_id"`
	Date     int64    `json:"date"`
	Chat     Chat     `json:"chat"`
	Text     string   `json:"text"`
	Entities []Entity `json:"entities"`
	AlbumID  string   `json:"media_group_id"`
	ReplyTo  *Message `json:"reply_to_message"`
	Origin   *struct {
		Type      string `json:"type"`
		Chat      Chat   `json:"chat"`
		MessageID int64  `json:"message_id"`
	} `json:"forward_origin"`

	Photo     json.RawMessage `json:"photo"`
	Video     json.RawMessage `json:"video"`
	Document  json.RawMessage `json:"document"`
	Audio     json.RawMessage `json:"audio"`
	Voice     json.RawMessage `json:"voice"`
	VideoNote json.RawMessage `json:"video_note"`
	Animation json.RawMessage `json:"animation"`
	Sticker   json.RawMessage `json:"sticker"`
}

func (m Message) HasMedia() bool {
	for _, media := range []json.RawMessage{m.Photo, m.Video, m.Document, m.Audio, m.Voice, m.VideoNote, m.Animation, m.Sticker} {
		if len(media) > 0 {
			return true
		}
	}
	return false
}

// Updates waits up to wait for messages from offset on; asking for an offset
// tells Telegram that everything before it was handled.
func (c Client) Updates(ctx context.Context, offset int64, wait time.Duration) ([]Update, error) {
	var updates []Update
	err := c.call(ctx, "getUpdates", map[string]any{"offset": offset, "limit": 100, "timeout": int(wait / time.Second), "allowed_updates": []string{"message", "callback_query"}}, &updates)
	return updates, err
}

// FindStart returns the chat that sent "/start <code>", or nil when nobody
// has yet. Only the newest updates are read.
func (c Client) FindStart(ctx context.Context, code string) (*Chat, error) {
	var updates []update
	if err := c.call(ctx, "getUpdates", map[string]any{"offset": -100, "limit": 100, "timeout": 0, "allowed_updates": []string{"message"}}, &updates); err != nil {
		return nil, err
	}
	for i := len(updates) - 1; i >= 0; i-- {
		message := updates[i].Message
		if message == nil {
			continue
		}
		fields := strings.Fields(message.Text)
		if len(fields) == 2 && (fields[0] == "/start" || strings.HasPrefix(fields[0], "/start@")) && fields[1] == code {
			return &message.Chat, nil
		}
	}
	return nil, nil
}

func (c Client) call(ctx context.Context, method string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return c.request(ctx, method, "application/json", bytes.NewReader(raw), out)
}

func (c Client) request(ctx context.Context, method, contentType string, body io.Reader, out any) error {
	base := c.Base
	if base == "" {
		base = DefaultBase
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/bot"+c.Token+"/"+method, body)
	if err != nil {
		return errors.New("invalid bot request")
	}
	request.Header.Set("Content-Type", contentType)
	response, err := c.HTTP.Do(request)
	if err != nil {
		// The URL holds the token: never pass on the *url.Error itself.
		var wrapped *url.Error
		if errors.As(err, &wrapped) {
			err = wrapped.Err
		}
		return fmt.Errorf("cannot reach Telegram: %s", strings.ReplaceAll(err.Error(), c.Token, "***"))
	}
	defer response.Body.Close()
	var answer struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Code        int             `json:"error_code"`
		Description string          `json:"description"`
		Parameters  struct {
			RetryAfter int   `json:"retry_after"`
			MigrateTo  int64 `json:"migrate_to_chat_id"`
		} `json:"parameters"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&answer); err != nil {
		return fmt.Errorf("unexpected answer from Telegram (HTTP %d)", response.StatusCode)
	}
	if !answer.OK {
		return &Error{Code: answer.Code, Description: answer.Description, RetryAfter: time.Duration(answer.Parameters.RetryAfter) * time.Second, MigrateTo: answer.Parameters.MigrateTo}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(answer.Result, out); err != nil {
		return errors.New("unexpected answer from Telegram")
	}
	return nil
}
