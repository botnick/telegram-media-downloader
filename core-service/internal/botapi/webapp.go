package botapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// SetMenuButton makes the button beside the message field open a page inside
// Telegram. Without a page it lists the commands again.
func (c Client) SetMenuButton(ctx context.Context, chatID int64, text, page string) error {
	button := map[string]any{"type": "default"}
	if page != "" {
		button = map[string]any{"type": "web_app", "text": text, "web_app": WebApp{page}}
	}
	return c.call(ctx, "setChatMenuButton", map[string]any{"chat_id": chatID, "menu_button": button}, nil)
}

// WebApp is a page a button opens inside Telegram; it has to be HTTPS.
type WebApp struct {
	URL string `json:"url"`
}

// Opened is who opened a page inside Telegram, and when.
type Opened struct {
	UserID int64
	At     time.Time
}

// OpenedBy reads the data Telegram gives such a page and checks that it was
// signed for the bot with this token.
// https://core.telegram.org/bots/webapps#validating-data-received-via-the-mini-app
func OpenedBy(token, data string) (Opened, bool) {
	values, err := url.ParseQuery(data)
	if err != nil {
		return Opened{}, false
	}
	sum, err := hex.DecodeString(values.Get("hash"))
	if err != nil {
		return Opened{}, false
	}
	var lines []string
	for key, all := range values {
		if len(all) != 1 {
			return Opened{}, false
		}
		if key != "hash" {
			lines = append(lines, key+"="+all[0])
		}
	}
	slices.Sort(lines)
	sign := func(key, text string) []byte {
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write([]byte(text))
		return mac.Sum(nil)
	}
	if !hmac.Equal(sum, sign(string(sign("WebAppData", token)), strings.Join(lines, "\n"))) {
		return Opened{}, false
	}
	var user User
	at, err := strconv.ParseInt(values.Get("auth_date"), 10, 64)
	if err != nil || json.Unmarshal([]byte(values.Get("user")), &user) != nil || user.ID == 0 {
		return Opened{}, false
	}
	return Opened{UserID: user.ID, At: time.Unix(at, 0)}, true
}
