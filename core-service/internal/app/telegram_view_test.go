package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// viewTestAccount is a Telegram with one channel of photos, 20 … 1.
type viewTestAccount struct {
	urlTestAccount
	mu       sync.Mutex
	asked    telegram.MediaRequest
	pages    error
	pictures int  // small pictures sent
	expired  bool // the next picture's address has expired
}

func (a *viewTestAccount) message(id int) *tg.Message {
	return &tg.Message{ID: id, Date: 1000 + id, PeerID: &tg.PeerChannel{ChannelID: 42}, Message: fmt.Sprintf("photo %d", id), Media: &tg.MessageMediaPhoto{Photo: &tg.Photo{ID: int64(100 + id), DCID: 2, Sizes: []tg.PhotoSizeClass{
		&tg.PhotoSize{Type: "m", W: 320, H: 240, Size: 3}, &tg.PhotoSize{Type: "y", W: 1280, H: 960, Size: 4}}}}}
}

func (a *viewTestAccount) MediaPage(_ context.Context, d telegram.Dialog, r telegram.MediaRequest) (telegram.MediaPage, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.asked = r
	page := telegram.MediaPage{Dialog: d, Total: 20}
	for id := 20; id > 0; id-- {
		if r.OffsetID == 0 || id < r.OffsetID {
			page.Messages, page.NextOffset = append(page.Messages, a.message(id)), id
		}
	}
	page.Done = page.NextOffset == 0
	return page, a.pages
}

func (a *viewTestAccount) ReadMessageBatch(_ context.Context, d telegram.Dialog, ids []int) ([]*telegram.RefreshedMessage, error) {
	var out []*telegram.RefreshedMessage
	for _, id := range ids {
		if id <= 20 {
			out = append(out, &telegram.RefreshedMessage{Message: a.message(id), Entities: &tg.Updates{}, Dialog: &d})
		}
	}
	return out, nil
}

func (a *viewTestAccount) DownloadMedia(_ context.Context, media telegram.Attachment, w io.Writer) error {
	if location := media.Location.(*tg.InputPhotoFileLocation); location.ThumbSize == "y" {
		_, err := w.Write([]byte("live"))
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.expired {
		a.expired = false
		return tgerr.New(400, "FILE_REFERENCE_EXPIRED")
	}
	a.pictures++
	return jpeg.Encode(w, image.NewRGBA(image.Rect(0, 0, 8, 8)), nil)
}

func TestTelegramViewLooksPicksAndKnowsWhatIsThere(t *testing.T) {
	const group = "-1000000000042"
	account := &viewTestAccount{}
	factory := func(c engine.AccountConfig, _ *telegram.UpdateState, handler func(context.Context, tg.UpdatesClass) error, _ func(int64)) (engine.Account, error) {
		account.recoveryTestAccount = recoveryTestAccount{id: c.ID, fixtureAccount: fixtureAccount{handle: handler}}
		account.read = func(context.Context, telegram.Dialog, int) (*telegram.RefreshedMessage, error) {
			return nil, errors.New("not used")
		}
		return account, nil
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: factory})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	configureMonitor(t, a)
	cfg, _ := a.config.Load(context.Background())
	cfg["groups"] = []any{}
	if err = a.config.Save(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := a.db.Writer.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	// 20 is here, 19's file was deleted, 18 came from another chat, 17 waits.
	if err = os.WriteFile(filepath.Join(a.downloadsDir, "have.jpg"), []byte("live"), 0o600); err != nil {
		t.Fatal(err)
	}
	const row = `INSERT INTO downloads(group_id,group_name,message_id,file_name,file_path,file_size,file_type,status,telegram_media_kind,telegram_media_id) VALUES(?,?,?,?,?,4,'photo','completed','photo',?)`
	exec(row, group, "Mine", 20, "have.jpg", "have.jpg", "120")
	exec(row, group, "Mine", 19, "lost.jpg", "lost.jpg", "119")
	exec(row, "-77", "Other chat", 5, "have.jpg", "have.jpg", "118")
	exec(`UPDATE tgdl_queue_state SET paused=1`)

	media := func(query string) (map[string]any, map[int]map[string]any) {
		t.Helper()
		answer := historyHTTP(t, a, "GET", "/api/telegram/"+group+"/media?"+query, "")
		items := map[int]map[string]any{}
		for _, raw := range answer["items"].([]any) {
			item := raw.(map[string]any)
			items[int(item["messageId"].(float64))] = item
		}
		return answer, items
	}
	pick := func(ids string) map[string]any {
		t.Helper()
		return historyHTTP(t, a, "POST", "/api/telegram/"+group+"/download", `{"messageIds":[`+ids+`]}`)
	}
	if got := pick("17"); len(got["queued"].([]any)) != 1 || got["added"].(float64) != 1 {
		t.Fatalf("first pick %v", got)
	}
	answer, items := media("kind=photos&q=sea&until=5000")
	if account.asked != (telegram.MediaRequest{Kind: "photos", Query: "sea", Before: 5000, Limit: viewPageSize}) {
		t.Fatalf("asked %+v", account.asked)
	}
	if len(items) != 20 || answer["total"].(float64) != 20 || answer["next"].(float64) != 1 || answer["groupId"] != group {
		t.Fatalf("page %v", answer)
	}
	for id, want := range map[int]any{20: haveHere, 19: haveMissing, 18: haveElsewhere, 17: haveQueued, 16: nil} {
		if items[id]["have"] != want {
			t.Errorf("message %d: %v, want %v", id, items[id]["have"], want)
		}
	}
	if file := items[18]["file"].(map[string]any); file["group"] != "Other chat" || file["path"] != "have.jpg" {
		t.Errorf("file from elsewhere %v", file)
	}
	if items[16]["caption"] != "photo 16" || items[16]["link"] != "https://t.me/channel/16" || items[16]["width"].(float64) != 1280 {
		t.Errorf("item %v", items[16])
	}

	// Pictures: one transfer however often asked, and again after the
	// address expired or a restart forgot it.
	token, err := a.sessions.Create(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	picture := func(id string) []byte {
		t.Helper()
		rec := requestPurge(a, token, "GET", "/api/telegram/"+group+"/picture/"+id, "")
		if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/jpeg" {
			t.Fatalf("picture %s: %d %s", id, rec.Code, rec.Body)
		}
		return rec.Body.Bytes()
	}
	first := picture("16")
	if !bytes.Equal(first, picture("16")) || account.pictures != 1 {
		t.Fatalf("%d transfers", account.pictures)
	}
	account.expired = true
	picture("15")
	a.view.mu.Lock()
	a.view.refs, a.view.refOrder = map[string]pictureRefs{}, nil
	a.view.mu.Unlock()
	picture("14")
	if rec := requestPurge(a, token, "GET", "/api/telegram/"+group+"/picture/900", ""); rec.Code != 404 {
		t.Fatalf("missing message: %d", rec.Code)
	}

	// Picking: what is here stays, a lost file is fetched again, a gone
	// message is told.
	got := pick("20,19,16,17,900,16")
	if fmt.Sprint(got["queued"], got["present"], got["gone"], got["added"]) != "[16 17 19] [20] [900] 2" {
		t.Fatalf("picked %v", got)
	}
	exec(`UPDATE tgdl_queue_state SET paused=0`)
	for _, id := range []int{16, 17, 19} {
		waitURLWork(t, a, id)
	}
	_, items = media("")
	for _, id := range []int{16, 17, 19} {
		if items[id]["have"] != haveHere {
			t.Errorf("message %d after its download: %v", id, items[id]["have"])
		}
	}
	files := historyHTTP(t, a, "POST", "/api/telegram/"+group+"/have", `{"messageIds":[16,900]}`)["files"].(map[string]any)
	if len(files) != 1 || files["16"].(map[string]any)["type"] != "photo" {
		t.Fatalf("files %v", files)
	}
	var posted int
	if err = a.db.Reader.QueryRow(`SELECT posted_at FROM downloads WHERE group_id=? AND message_id=20`, group).Scan(&posted); err != nil || posted != 1020 {
		t.Fatalf("post date %d %v", posted, err)
	}

	// Refusals.
	cfg, _ = a.config.Load(context.Background())
	configuredGroups(cfg)[group]["completed"] = true
	if err = a.config.Save(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if rec := requestPurge(a, token, "POST", "/api/telegram/"+group+"/download", `{"messageIds":[3]}`); rec.Code != 409 || decodeRecorder(t, rec.Body.Bytes())["code"] != chatCompletedCode {
		t.Fatalf("completed chat: %d %s", rec.Code, rec.Body)
	}
	account.pages = tgerr.New(420, "FLOOD_WAIT_90")
	if rec := requestPurge(a, token, "GET", "/api/telegram/"+group+"/media", ""); rec.Code != 429 || decodeRecorder(t, rec.Body.Bytes())["wait"].(float64) != 90 {
		t.Fatalf("flood: %d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{"/api/telegram/abc/media", "/api/telegram/" + group + "/media?kind=all", "/api/telegram/" + group + "/media?before=-1", "/api/telegram/" + group + "/picture/0"} {
		if rec := requestPurge(a, token, "GET", path, ""); rec.Code != 400 {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
	guest, _ := a.sessions.Create(context.Background(), "guest")
	if rec := requestPurge(a, guest, "GET", "/api/telegram/"+group+"/media", ""); rec.Code != 403 {
		t.Errorf("guest: %d", rec.Code)
	}
}

// playTestAccount has one video, at message 7, and a PDF at 8.
type playTestAccount struct {
	viewTestAccount
	data    []byte
	asked   []int64
	old     bool // the first address has expired
	reads   int
	refused error
}

func (a *playTestAccount) ReadMessageBatch(_ context.Context, d telegram.Dialog, ids []int) ([]*telegram.RefreshedMessage, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reads++
	mime := map[int]string{7: "video/quicktime", 8: "application/pdf"}[ids[0]]
	if mime == "" {
		return nil, nil
	}
	doc := &tg.Document{ID: int64(ids[0]), DCID: 2, Size: int64(len(a.data)), MimeType: mime, FileReference: []byte{byte(a.reads)}, Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: "clip.mov"}}}
	if ids[0] == 7 {
		doc.Attributes = append(doc.Attributes, &tg.DocumentAttributeVideo{Duration: 60, W: 640, H: 360})
	}
	return []*telegram.RefreshedMessage{{Message: &tg.Message{ID: ids[0], Date: 1000, PeerID: &tg.PeerChannel{ChannelID: 42}, Media: &tg.MessageMediaDocument{Document: doc}}, Entities: &tg.Updates{}, Dialog: &d}}, nil
}

func (a *playTestAccount) FilePart(_ context.Context, media telegram.Attachment, index int64) ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.refused != nil {
		return nil, a.refused
	}
	if a.old && media.Location.(*tg.InputDocumentFileLocation).FileReference[0] == 1 {
		return nil, tgerr.New(400, "FILE_REFERENCE_EXPIRED")
	}
	a.asked = append(a.asked, index)
	from := index * telegram.FilePartSize
	return a.data[from:min(from+telegram.FilePartSize, int64(len(a.data)))], nil
}

func TestPlayFromTelegram(t *testing.T) {
	const group = "-1000000000042"
	account := &playTestAccount{data: make([]byte, 6*telegram.FilePartSize+500), old: true}
	for i := range account.data {
		account.data[i] = byte(i * 7 >> 3)
	}
	factory := func(c engine.AccountConfig, _ *telegram.UpdateState, handler func(context.Context, tg.UpdatesClass) error, _ func(int64)) (engine.Account, error) {
		account.recoveryTestAccount = recoveryTestAccount{id: c.ID, fixtureAccount: fixtureAccount{handle: handler}}
		return account, nil
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: factory})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	configureMonitor(t, a)
	token, err := a.sessions.Create(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	get := func(token, message, ranges string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/telegram/"+group+"/play/"+message, nil)
		r.AddCookie(&http.Cookie{Name: a.sessions.CookieName(), Value: token})
		if ranges != "" {
			r.Header.Set("Range", ranges)
		}
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		return w
	}
	size := len(account.data)

	// The end of the file first, as players do; only the part it is in.
	w := get(token, "7", fmt.Sprintf("bytes=%d-", size-100))
	if w.Code != http.StatusPartialContent || !bytes.Equal(w.Body.Bytes(), account.data[size-100:]) || w.Header().Get("Content-Type") != "video/mp4" {
		t.Fatalf("end: %d %v %d bytes", w.Code, w.Header(), w.Body.Len())
	}
	if !slices.Equal(account.asked, []int64{6}) || account.reads != 2 {
		t.Fatalf("asked for %v, read the message %d times", account.asked, account.reads)
	}
	// Across two parts.
	from, to := telegram.FilePartSize-10, telegram.FilePartSize+9
	w = get(token, "7", fmt.Sprintf("bytes=%d-%d", from, to))
	if w.Code != http.StatusPartialContent || !bytes.Equal(w.Body.Bytes(), account.data[from:to+1]) {
		t.Fatalf("middle: %d %d bytes", w.Code, w.Body.Len())
	}
	// All of it, every part asked for once in the whole test.
	w = get(token, "7", "")
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), account.data) {
		t.Fatalf("whole: %d %d bytes", w.Code, w.Body.Len())
	}
	account.mu.Lock()
	slices.Sort(account.asked)
	if !slices.Equal(account.asked, []int64{0, 1, 2, 3, 4, 5, 6}) {
		t.Errorf("asked for %v", account.asked)
	}
	account.refused = tgerr.New(420, "FLOOD_WAIT_37")
	account.mu.Unlock()

	if w = get(token, "8", ""); w.Code != http.StatusUnsupportedMediaType {
		t.Errorf("a PDF: %d", w.Code)
	}
	if w = get(token, "9", ""); w.Code != http.StatusNotFound {
		t.Errorf("a deleted post: %d %s", w.Code, w.Body)
	}
	if w = get("wrong", "7", ""); w.Code != http.StatusUnauthorized {
		t.Errorf("without signing in: %d", w.Code)
	}
	a.plays.mu.Lock()
	a.plays.parts, a.plays.order, a.plays.bytes = nil, nil, 0
	a.plays.mu.Unlock()
	if w = get(token, "7", "bytes=0-"); w.Code != http.StatusTooManyRequests {
		t.Errorf("Telegram asks to wait: %d %s", w.Code, w.Body)
	}
}

func TestPlayKeepsLittleInMemory(t *testing.T) {
	var p telegramPlays
	for i := range 80 {
		p.keep(fmt.Sprint(i), make([]byte, telegram.FilePartSize))
		p.remember(fmt.Sprint(i), playFile{})
		p.part("0")
	}
	if p.bytes > playCacheBytes || len(p.parts) != len(p.order) || p.part("0") == nil || p.part("1") != nil || len(p.files) != playFiles {
		t.Fatalf("%d bytes, %d parts, %d files", p.bytes, len(p.parts), len(p.files))
	}
}

func TestViewAccountsPreferThePinAndTheLastReader(t *testing.T) {
	a := &App{}
	cfg := map[string]any{"accounts": []any{map[string]any{"id": "c"}, map[string]any{"id": "a"}, map[string]any{"id": "off", "disabled": true}, map[string]any{"id": "b"}},
		"groups": []any{map[string]any{"id": "-1", "monitorAccount": "b"}}}
	if got := a.viewAccounts(cfg, "-1"); !slices.Equal(got, []string{"b"}) {
		t.Errorf("pinned %v", got)
	}
	if got := a.viewAccounts(cfg, "-2"); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Errorf("any %v", got)
	}
	a.view.remember("-2", "c", nil)
	if got := a.viewAccounts(cfg, "-2"); !slices.Equal(got, []string{"c", "a", "b"}) {
		t.Errorf("last first %v", got)
	}
	if got := a.viewAccounts(map[string]any{}, "-2"); !slices.Equal(got, []string{""}) {
		t.Errorf("no list %v", got)
	}
}
