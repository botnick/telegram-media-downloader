package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tg"
)

func TestSelfOwnedGroupIsAccepted(t *testing.T) {
	ctx := context.Background()
	a, err := newConfiguredTestApp(ctx, Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	self := "11111111-1111-4111-8111-111111111111"
	if _, err = a.db.Writer.ExecContext(ctx, `INSERT OR REPLACE INTO kv(key,value,updated_at) VALUES('peer_id',?,0)`, `"`+self+`"`); err != nil {
		t.Fatal(err)
	}
	cfg, err := a.config.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg["groups"] = []any{map[string]any{"id": "-1000000000042", "name": "self-owned", "enabled": true, "ownerPeerId": self}}
	if err = a.config.Save(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	u := updateFixture()
	m := u.Updates[0].(*tg.UpdateNewChannelMessage).Message.(*tg.Message)
	_, allowed, err := a.monitorFilter(ctx, "one", m, u)
	if err != nil {
		t.Fatal(err)
	}
	if !allowed {
		t.Fatal("explicitly self-owned group was silently rejected")
	}
}

func TestMonitorUsesPublicMediaFilterSwitches(t *testing.T) {
	ctx := context.Background()
	a, err := newConfiguredTestApp(ctx, Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for _, tc := range []struct {
		name    string
		mime    string
		attrs   []tg.DocumentAttributeClass
		filters map[string]any
		allowed bool
	}{
		{name: "disabled files", mime: "application/pdf", filters: map[string]any{"files": false}},
		{name: "enabled files", mime: "application/pdf", filters: map[string]any{"files": true}, allowed: true},
		{name: "voice off music on", mime: "audio/ogg", attrs: []tg.DocumentAttributeClass{&tg.DocumentAttributeAudio{Voice: true}}, filters: map[string]any{"voice": false, "audio": true}},
		{name: "voice on music off", mime: "audio/ogg", attrs: []tg.DocumentAttributeClass{&tg.DocumentAttributeAudio{Voice: true}}, filters: map[string]any{"voice": true, "audio": false}, allowed: true},
		{name: "music independent of voice", mime: "audio/mpeg", filters: map[string]any{"voice": false, "audio": true}, allowed: true},
		{name: "disabled music", mime: "audio/mpeg", filters: map[string]any{"voice": true, "audio": false}},
		{name: "photo sent as document", mime: "image/png", filters: map[string]any{"photos": false, "files": true}},
		{name: "gif independent of photos", mime: "image/gif", filters: map[string]any{"photos": false, "gifs": true}, allowed: true},
		{name: "sticker opt in", mime: "video/webm", attrs: []tg.DocumentAttributeClass{&tg.DocumentAttributeSticker{}}, filters: map[string]any{"videos": true}},
		{name: "enabled sticker", mime: "video/webm", attrs: []tg.DocumentAttributeClass{&tg.DocumentAttributeSticker{}}, filters: map[string]any{"videos": false, "stickers": true}, allowed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := a.config.Load(ctx)
			if err != nil {
				t.Fatal(err)
			}
			cfg["groups"] = []any{map[string]any{"id": "-1000000000042", "name": "Filters", "enabled": true, "filters": tc.filters}}
			if err = a.config.Save(ctx, cfg); err != nil {
				t.Fatal(err)
			}
			message := &tg.Message{ID: 12, PeerID: &tg.PeerChannel{ChannelID: 42}, Media: &tg.MessageMediaDocument{Document: &tg.Document{ID: 123, DCID: 2, Size: 4, MimeType: tc.mime, Attributes: tc.attrs}}}
			_, allowed, err := a.monitorFilter(ctx, "one", message, &tg.Updates{})
			if err != nil || allowed != tc.allowed {
				t.Fatalf("allowed=%t want=%t error=%v", allowed, tc.allowed, err)
			}
		})
	}
}

func TestMonitorRejectsDisabledMediaBeforeQueueAndTransfer(t *testing.T) {
	ctx := context.Background()
	var account *fixtureAccount
	var transfers atomic.Int64
	factory := func(_ engine.AccountConfig, _ *telegram.UpdateState, handle func(context.Context, tg.UpdatesClass) error, _ func(int64)) (engine.Account, error) {
		account = &fixtureAccount{handle: handle, download: func(_ context.Context, _ telegram.Attachment, w io.Writer) error {
			transfers.Add(1)
			_, err := w.Write([]byte("live"))
			return err
		}}
		return account, nil
	}
	a, err := newConfiguredTestApp(ctx, Config{DataDir: t.TempDir(), AccountFactory: factory})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	configureMonitor(t, a)
	cfg, err := a.config.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg["groups"].([]any)[0].(map[string]any)["filters"] = map[string]any{"files": false, "voice": false, "photos": false, "audio": true}
	if err = a.config.Save(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if response := monitorRequest(t, a, "/api/monitor/start"); response.Code != 200 {
		t.Fatal(response.Body.String())
	}
	for i, mime := range []string{"application/pdf", "audio/ogg", "image/png", "audio/mpeg"} {
		u := updateFixture()
		message := u.Updates[0].(*tg.UpdateNewChannelMessage).Message.(*tg.Message)
		message.ID += i
		doc := message.Media.(*tg.MessageMediaDocument).Document.(*tg.Document)
		doc.ID += int64(i)
		doc.MimeType = mime
		if i == 1 {
			doc.Attributes = append(doc.Attributes, &tg.DocumentAttributeAudio{Voice: true})
		}
		if err := account.handle(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	waitCompleted(t, a)
	var work, downloaded, messageID int
	if err := a.db.Reader.QueryRow(`SELECT count(*) FROM tgdl_work`).Scan(&work); err != nil {
		t.Fatal(err)
	}
	if err := a.db.Reader.QueryRow(`SELECT count(*),message_id FROM downloads`).Scan(&downloaded, &messageID); err != nil {
		t.Fatal(err)
	}
	if work != 1 || downloaded != 1 || messageID != 13 || transfers.Load() != 1 {
		t.Fatalf("work=%d catalog=%d message=%d transfers=%d", work, downloaded, messageID, transfers.Load())
	}
}

func TestMonitorEnforcesMaxMediaSize(t *testing.T) {
	ctx := context.Background()
	a, err := newConfiguredTestApp(ctx, Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	const gib = int64(1) << 30
	for _, tc := range []struct {
		name, mime string
		size       int64
		origin     string
		allowed    bool
		exempt     []any
	}{
		{name: "video over limit", mime: "video/mp4", size: 1606206234},
		{name: "video at limit", mime: "video/mp4", size: gib, allowed: true},
		{name: "video under limit", mime: "video/mp4", size: 500 << 20, allowed: true},
		{name: "history video over limit", mime: "video/mp4", size: 2 * gib, origin: "history"},
		{name: "explicit link ignores limit", mime: "video/mp4", size: 2 * gib, origin: "url", allowed: true},
		{name: "image over limit", mime: "image/png", size: 20 << 20},
		{name: "image under limit", mime: "image/png", size: 5 << 20, allowed: true},
		{name: "second exempt group video", mime: "video/mp4", size: 2 * gib, exempt: []any{"-1000000000999", "-1000000000042"}, allowed: true},
		{name: "exempt history image", mime: "image/png", size: 20 << 20, origin: "history", exempt: []any{"-1000000000042"}, allowed: true},
		{name: "other group remains limited", mime: "video/mp4", size: 2 * gib, exempt: []any{"-1000000000999"}},
		{name: "other files unlimited", mime: "application/zip", size: 4 * gib, allowed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := a.config.Load(ctx)
			if err != nil {
				t.Fatal(err)
			}
			cfg["diskManagement"] = map[string]any{"maxVideoSize": "1GB", "maxImageSize": "10MB", "sizeLimitExemptGroups": tc.exempt}
			cfg["groups"] = []any{map[string]any{"id": "-1000000000042", "name": "Sizes", "enabled": true, "filters": map[string]any{"files": true}}}
			if err = a.config.Save(ctx, cfg); err != nil {
				t.Fatal(err)
			}
			c := ctx
			if tc.origin != "" {
				c = engine.WithOrigin(ctx, tc.origin)
			}
			message := &tg.Message{ID: 12, PeerID: &tg.PeerChannel{ChannelID: 42}, Media: &tg.MessageMediaDocument{Document: &tg.Document{ID: 123, DCID: 2, Size: tc.size, MimeType: tc.mime}}}
			_, allowed, err := a.monitorFilter(c, "one", message, &tg.Updates{})
			if err != nil || allowed != tc.allowed {
				t.Fatalf("allowed=%t want=%t error=%v", allowed, tc.allowed, err)
			}
		})
	}
}

func TestQueuedWorkRechecksMaxMediaSize(t *testing.T) {
	ctx := context.Background()
	a, err := newConfiguredTestApp(ctx, Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	cfg, err := a.config.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// The limit is saved after the item was queued.
	cfg["diskManagement"] = map[string]any{"maxVideoSize": "1GB"}
	cfg["groups"] = []any{map[string]any{"id": "-1000000000042", "name": "Sizes", "enabled": true}}
	if err = a.config.Save(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	message := &tg.Message{ID: 12, PeerID: &tg.PeerChannel{ChannelID: 42}, Media: &tg.MessageMediaDocument{Document: &tg.Document{ID: 123, DCID: 2, Size: 1606206234, MimeType: "video/mp4"}}}
	for _, origin := range []string{"live", "history"} {
		work := &engine.Work{ID: 1, MessageID: 12, AccountID: "one", GroupID: "-1000000000042", GroupName: "Sizes", Origin: origin}
		if err := a.ingestWork(ctx, work, message, nil); err != engine.ErrFiltered {
			t.Fatalf("%s: err=%v, want ErrFiltered", origin, err)
		}
	}
	// Adding an exception after queueing must also affect the worker's recheck.
	cfg["diskManagement"] = map[string]any{"maxVideoSize": "1GB", "sizeLimitExemptGroups": []any{"-1000000000999", "-1000000000042"}}
	if err = a.config.Save(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	transferReached := errors.New("transfer reached")
	transport := mediaTransport(func(context.Context, telegram.Attachment, io.Writer) error { return transferReached })
	for _, origin := range []string{"live", "history"} {
		work := &engine.Work{ID: 1, MessageID: 12, AccountID: "one", GroupID: "-1000000000042", GroupName: "Sizes", Origin: origin}
		if err := a.ingestWork(ctx, work, message, transport); !errors.Is(err, transferReached) {
			t.Fatalf("%s: err=%v, want transfer to start", origin, err)
		}
	}
}

func TestCommentsChatSkipsTheChannelPostsCopiedIntoIt(t *testing.T) {
	ctx := context.Background()
	a, err := newConfiguredTestApp(ctx, Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for _, put := range []struct {
		body string
		code int
	}{
		{`{"name":"News · Comments","enabled":true,"commentsOf":"-1000000000042","filters":{"photos":true,"files":true}}`, http.StatusOK},
		{`{"commentsOf":"42"}`, http.StatusBadRequest},
		{`{"commentsOf":7}`, http.StatusBadRequest},
	} {
		token, err := a.sessions.Create(ctx, "admin")
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPut, "/api/groups/-1000000000043", strings.NewReader(put.body))
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: a.sessions.CookieName(), Value: token})
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		if w.Code != put.code {
			t.Fatalf("%s: %d %s", put.body, w.Code, w.Body.String())
		}
	}
	file := func(id int, fwd *tg.MessageFwdHeader) *tg.Message {
		m := &tg.Message{ID: id, PeerID: &tg.PeerChannel{ChannelID: 43}, Media: &tg.MessageMediaDocument{Document: &tg.Document{ID: int64(id), DCID: 2, Size: 1000, MimeType: "application/zip"}}}
		if fwd != nil {
			m.SetFwdFrom(*fwd)
		}
		return m
	}
	auto := &tg.MessageFwdHeader{FromID: &tg.PeerChannel{ChannelID: 42}, ChannelPost: 7, SavedFromPeer: &tg.PeerChannel{ChannelID: 42}, SavedFromMsgID: 7}
	shared := &tg.MessageFwdHeader{FromID: &tg.PeerChannel{ChannelID: 42}, ChannelPost: 9}
	otherAuto := &tg.MessageFwdHeader{FromID: &tg.PeerChannel{ChannelID: 50}, ChannelPost: 3, SavedFromPeer: &tg.PeerChannel{ChannelID: 50}}
	for _, tc := range []struct {
		name    string
		message *tg.Message
		origin  string
		allowed bool
	}{
		{"comment with a file", file(1, nil), "", true},
		{"copied channel post", file(2, auto), "", false},
		{"copied channel post in a backfill", file(3, auto), "history", false},
		{"channel post shared by a commenter", file(4, shared), "", true},
		{"another channel's copied post", file(5, otherAuto), "", true},
		{"explicit link to the copied post", file(6, auto), "url", true},
	} {
		c := ctx
		if tc.origin != "" {
			c = engine.WithOrigin(ctx, tc.origin)
		}
		if _, allowed, err := a.monitorFilter(c, "one", tc.message, &tg.Updates{}); err != nil || allowed != tc.allowed {
			t.Errorf("%s: allowed=%t want %t (%v)", tc.name, allowed, tc.allowed, err)
		}
	}
}
