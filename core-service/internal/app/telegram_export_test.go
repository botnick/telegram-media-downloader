package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type exportTest struct {
	*testing.T
	a     *App
	token string
}

func newExportTest(t *testing.T) *exportTest {
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	token, err := a.sessions.Create(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	return &exportTest{t, a, token}
}

func (x *exportTest) call(want int, method, path string, body any) map[string]any {
	x.Helper()
	b, _ := json.Marshal(body)
	w := requestPurge(x.a, x.token, method, path, string(b))
	if w.Code != want {
		x.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

// wait returns the job once it stops.
func (x *exportTest) wait(state string) exportJob {
	x.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		w := requestPurge(x.a, x.token, "GET", "/api/telegram-export", "")
		var out struct{ Job *exportJob }
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Job == nil {
			x.Fatalf("status: %s", w.Body)
		}
		if !out.Job.running() {
			if out.Job.State != state {
				x.Fatalf("ended as %+v", out.Job)
			}
			return *out.Job
		}
	}
	x.Fatal("still running")
	return exportJob{}
}

func (x *exportTest) one(query string, args ...any) string {
	x.Helper()
	var got string
	if err := x.a.db.Reader.QueryRow(query, args...).Scan(&got); err != nil {
		x.Fatalf("%s: %v", query, err)
	}
	return got
}

func (x *exportTest) write(files map[string]string) string {
	x.Helper()
	dir := x.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			x.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			x.Fatal(err)
		}
	}
	return dir
}

const exportOneChat = `{
 "name": "Hikers", "type": "private_supergroup", "id": 77,
 "messages": [
  {"id": -999999995, "type": "message", "date": "2019-01-01T10:00:00", "date_unixtime": "1546300800", "from": "Ann", "from_id": "user5", "text": "from the old group", "text_entities": []},
  {"id": -999999994, "type": "message", "date": "2019-01-01T10:01:00", "date_unixtime": "1546300860", "from": "Bo", "from_id": "user6", "reply_to_message_id": -999999995, "text": "yes", "text_entities": [{"type": "plain", "text": "yes"}]},
  {"id": 1, "type": "service", "date": "2020-01-01T10:00:00", "date_unixtime": "1577836800", "actor": "Ann", "actor_id": "user5", "action": "migrate_from_group", "title": "Hikers", "text": "", "text_entities": []},
  {"id": 2, "type": "service", "date": "2020-01-01T10:01:00", "date_unixtime": "1577836860", "actor": "Ann", "actor_id": "user5", "action": "topic_created", "title": "Routes", "text": "", "text_entities": []},
  {"id": 3, "type": "message", "date": "2020-01-01T10:02:00", "date_unixtime": "1577836920", "edited_unixtime": "1577836999", "from": "Ann", "from_id": "user5", "reply_to_message_id": 2,
   "text": ["🏔 ", {"type": "bold", "text": "Doi"}, " see ", {"type": "text_link", "text": "map", "href": "https://example.com/"}],
   "text_entities": [{"type": "plain", "text": "🏔 "}, {"type": "bold", "text": "Doi"}, {"type": "plain", "text": " see "}, {"type": "text_link", "text": "map", "href": "https://example.com/"}]},
  {"id": 4, "type": "message", "date": "2020-01-01T10:03:00", "date_unixtime": "1577836980", "from": null, "from_id": "user9", "forwarded_from": "News", "forwarded_from_id": "channel8", "reply_to_message_id": 3,
   "photo": "photos/photo_1.jpg", "photo_file_size": 9, "width": 40, "height": 30, "text": "the top", "text_entities": [{"type": "plain", "text": "the top"}]},
  {"id": 5, "type": "message", "date": "2020-01-01T10:04:00", "date_unixtime": "1577837040", "from": "Bo", "from_id": "user6", "file": "(File exceeds maximum size. Change data exporting settings to download.)", "file_name": "big.mp4", "media_type": "video_file", "mime_type": "video/mp4", "text": "", "text_entities": []},
  {"id": 6, "type": "message", "date": "2020-01-01T10:05:00", "date_unixtime": "1577837100", "from": "Bo", "from_id": "user6", "file": "stickers/sticker.webp", "file_name": "sticker.webp", "media_type": "sticker", "mime_type": "image/webp", "text": "", "text_entities": []},
  {"id": 7, "type": "message", "date": "2020-01-01T10:06:00", "date_unixtime": "1577837160", "from": "Bo", "from_id": "user6", "file": "stickers/sticker.webp", "file_name": "sticker.webp", "media_type": "sticker", "mime_type": "image/webp", "text": "", "text_entities": []},
  {"id": 8, "type": "message", "date": "2020-01-01T10:07:00", "date_unixtime": "1577837220", "from": "Bo", "from_id": "user6", "file": "../outside.txt", "file_name": "outside.txt", "text": "", "text_entities": []},
  {"id": 9, "type": "message", "date": "2020-01-01T10:08:00", "date_unixtime": "1577837280", "from": "Bo", "from_id": "user6", "duration_seconds": "odd", "poll": {"question": [{"type": "plain", "text": "When?"}], "closed": false, "total_voters": 1, "answers": [{"text": "Sunday", "voters": 1, "chosen": true}]}, "text": "", "text_entities": []},
  {"id": 10, "type": "unsupported"}
 ]
}`

func TestTelegramExportOneChat(t *testing.T) {
	x := newExportTest(t)
	const chat = "-1000000000077"
	dir := x.write(map[string]string{"result.json": exportOneChat, "photos/photo_1.jpg": "the photo", "stickers/sticker.webp": "sticker"})
	if err := os.WriteFile(filepath.Join(filepath.Dir(dir), "outside.txt"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	trashExec(t, x.a, `INSERT INTO tgdl_update_state(account_id,user_id,pts,qts,date,seq) VALUES('main',6,1,1,1,1)`)
	trashExec(t, x.a, `INSERT INTO tgdl_automations(id,name,enabled,spec,since,created_at) VALUES(1,'all',1,'{}',0,1)`)
	// Known already: it stays as it is.
	trashExec(t, x.a, `INSERT INTO tgdl_chat_messages(group_id,message_id,date,text,archived_at) VALUES(?,4,1577836980,'edited since',1)`, chat)

	x.call(202, "POST", "/api/telegram-export/scan", map[string]any{"folder": dir})
	job := x.wait("ready")
	if len(job.Chats) != 1 {
		t.Fatalf("chats: %+v", job)
	}
	c := *job.Chats[0]
	if want := (exportChat{Key: chat, GroupID: chat, Name: "Hikers", Type: "group", Messages: 11, NewMessages: 10, Files: 3, NewFiles: 3, NewBytes: 23, Left: 2, First: 1546300800, Last: 1577837280}); c != want {
		t.Fatalf("found  %+v\nwanted %+v", c, want)
	}
	x.call(202, "POST", "/api/telegram-export/import", map[string]any{"chats": []string{chat}, "files": "move"})
	job = x.wait("done")
	if job.Messages != 10 || job.Files != 3 || job.Failed != 0 || !job.Chats[0].Done {
		t.Fatalf("brought in: %+v", job)
	}
	for name, want := range map[string]bool{"photos/photo_1.jpg": false, "stickers/sticker.webp": false, "result.json": true} {
		if regularFile(filepath.Join(dir, name)) != want {
			t.Errorf("%s in the export afterwards: %v", name, !want)
		}
	}

	page := x.call(200, "GET", "/api/chats/"+chat+"/messages", nil)
	list := page["messages"].([]any)
	if len(list) != 11 || page["enabled"] != true || list[0].(map[string]any)["text"] != "from the old group" {
		t.Fatalf("conversation: %v", page)
	}
	if reply := list[1].(map[string]any); reply["senderId"] != "self" || reply["reply"].(map[string]any)["text"] != "from the old group" || reply["telegramLink"] != nil {
		t.Errorf("a reply from the old group: %v", reply)
	}
	if topics := page["topics"].([]any); len(topics) != 1 || topics[0].(map[string]any)["name"] != "Routes" {
		t.Errorf("topics: %v", topics)
	}
	for query, want := range map[string]string{
		`SELECT text||'|'||topic_id||'|'||COALESCE(reply_to,'-')||'|'||edit_date FROM tgdl_chat_messages WHERE message_id=3`:                 "🏔 Doi see map|2|-|1577836999",
		`SELECT entities FROM tgdl_chat_messages WHERE message_id=3`:                                                                         `[{"t":"bold","o":3,"l":3},{"t":"text_url","o":11,"l":3,"u":"https://example.com/"}]`,
		`SELECT text FROM tgdl_chat_messages WHERE message_id=4`:                                                                             "edited since",
		`SELECT text||'|'||media_kind FROM tgdl_chat_messages WHERE message_id=9`:                                                            "When?\n• Sunday|poll",
		`SELECT media_kind||'|'||media_name FROM tgdl_chat_messages WHERE message_id=5`:                                                      "video|big.mp4",
		`SELECT file_type||'|'||group_name||'|'||posted_at||'|'||caption||'|'||media_width||'|'||topic_id FROM downloads WHERE message_id=4`: "photo|Hikers|1577836980|the top|40|2",
		`SELECT COUNT(*) FROM downloads WHERE telegram_media_id IS NULL AND telegram_media_size IS NULL`:                                     "3",
		`SELECT COUNT(*) FROM tgdl_automation_files`:                                                                                         "3",
		`SELECT COUNT(*) FROM tgdl_message_edits`:                                                                                            "0",
		`SELECT COUNT(*) FROM downloads WHERE id IN (SELECT rowid FROM tgdl_captions_fts WHERE tgdl_captions_fts MATCH 'top')`:               "1",
	} {
		if got := x.one(query); got != want {
			t.Errorf("%s\n got %q\nwant %q", query, got, want)
		}
	}
	if unseen := x.call(200, "GET", "/api/chats/unseen", nil); strings.Contains(fmt.Sprint(unseen), chat) {
		t.Errorf("old messages count as new: %v", unseen)
	}

	// Once more changes nothing.
	x.call(202, "POST", "/api/telegram-export/scan", map[string]any{"folder": filepath.Join(dir, "result.json")})
	if c := x.wait("ready").Chats[0]; !c.Here || c.NewMessages != 0 || c.NewFiles != 0 {
		t.Fatalf("again: %+v", c)
	}
	x.call(200, "DELETE", "/api/telegram-export", nil)
	if !regularFile(filepath.Join(dir, "result.json")) {
		t.Error("a folder of the server was emptied")
	}
}

func TestTelegramExportUpload(t *testing.T) {
	x := newExportTest(t)
	all := `{"about": "x", "personal_information": {"user_id": 5, "first_name": "Ann"}, "contacts": {"list": [{"a": [1, {"b": 2}]}]},
	 "chats": {"about": "y", "list": [
	  {"type": "saved_messages", "id": 5, "messages": [{"id": 11, "type": "message", "date": "2020-01-01T10:02:00", "from": "Ann", "from_id": "user5", "file": "files/note.txt", "text": "note"}]},
	  {"name": "Bo", "type": "personal_chat", "id": 6, "messages": [{"id": 12, "type": "message", "date_unixtime": "1577836920", "from": "Bo", "from_id": 6, "text": "hi"}, {"id": 13, "type": "message", "date_unixtime": "1577836921", "from": "Ann", "from_id": 5, "text": "hello"}]}]},
	 "left_chats": {"about": "z", "list": [{"name": "Old news", "type": "public_channel", "id": 9, "messages": [{"id": 1, "type": "message", "date_unixtime": "1577836920", "from": "Old news", "from_id": "channel9", "text": "first"}]}]}}`
	id := x.call(200, "POST", "/api/telegram-export/uploads", map[string]any{"bytes": 100})["id"].(string)
	put := func(want int, id, path, content string) {
		t.Helper()
		r := httptest.NewRequest("PUT", "/api/telegram-export/uploads/"+id+"?path="+url.QueryEscape(path), strings.NewReader(content))
		r.AddCookie(&http.Cookie{Name: "tg_dl_session", Value: x.token})
		w := httptest.NewRecorder()
		x.a.Handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	put(200, id, "result.json", all)
	put(200, id, "chats/chat_1/x.txt", "x")
	put(200, id, "files/note.txt", "a note")
	put(400, id, "../evil", "x")
	put(400, id, "/evil", "x")
	put(404, "other", "a", "x")
	x.call(202, "POST", "/api/telegram-export/scan", map[string]any{"upload": id})
	job := x.wait("ready")
	if len(job.Chats) != 3 || job.Folder != "" || !job.Uploaded || job.Chats[2].GroupID != "-1000000000009" || job.Chats[0].Name != "Saved Messages" {
		t.Fatalf("found: %+v", job)
	}
	x.call(202, "POST", "/api/telegram-export/import", map[string]any{"chats": []string{"5", "6"}, "files": "copy"})
	if job = x.wait("done"); job.Messages != 3 || job.Files != 1 || job.Chats[2].Done {
		t.Fatalf("brought in: %+v", job)
	}
	if got := x.one(`SELECT group_concat(sender_id) FROM (SELECT sender_id FROM tgdl_chat_messages ORDER BY message_id)`); got != "self,6,self" {
		t.Errorf("senders: %s", got)
	}
	// The channel left out is still there to take.
	x.call(202, "POST", "/api/telegram-export/import", map[string]any{"chats": []string{"-1000000000009"}, "files": "none"})
	x.wait("done")
	x.call(200, "DELETE", "/api/telegram-export", nil)
	if _, err := os.Stat(x.a.exportUploadDir()); !os.IsNotExist(err) {
		t.Errorf("the upload stayed: %v", err)
	}
	put(404, id, "late", "x")
}

// Two accounts number their messages with Bo each for themselves.
func TestTelegramExportOfAnotherAccount(t *testing.T) {
	x := newExportTest(t)
	bo := func(at int, text, file string) string {
		return fmt.Sprintf(`{"name":"Bo","type":"personal_chat","id":6,"messages":[{"id":5,"type":"message","date_unixtime":"%d","from":"Bo","from_id":"user6","text":%q,"file":%q}]}`, at, text, file)
	}
	bring := func(content string, files map[string]string) *exportChat {
		t.Helper()
		files["result.json"] = content
		x.call(202, "POST", "/api/telegram-export/scan", map[string]any{"folder": x.write(files)})
		found := x.wait("ready")
		x.call(202, "POST", "/api/telegram-export/import", map[string]any{"chats": []string{found.Chats[0].Key}, "files": "move"})
		x.wait("done")
		return found.Chats[0]
	}
	if c := bring(bo(1577836920, "from the first", ""), map[string]string{}); c.GroupID != "6" || c.Ask {
		t.Fatalf("%+v", c)
	}
	other := bring(bo(1577999999, "from the second", "files/r (File 2).pdf"), map[string]string{"files/r (File 2).pdf": "pdf"})
	if other.GroupID == "6" || !other.Ask || !other.Own || other.NewFiles != 1 {
		t.Fatalf("%+v", other)
	}
	if got := x.one(`SELECT group_concat(group_id||' '||text) FROM (SELECT * FROM tgdl_chat_messages ORDER BY date)`); got != "6 from the first,"+other.GroupID+" from the second" {
		t.Fatal(got)
	}
	if got := x.one(`SELECT group_id FROM downloads`); got != other.GroupID {
		t.Fatal(got)
	}
	// Once more it is found again.
	if again := bring(bo(1577999999, "from the second", ""), map[string]string{}); again.GroupID != other.GroupID || again.NewMessages != 0 {
		t.Fatalf("%+v", again)
	}
}

// A file that could not be brought in can be tried again, uploaded ones too.
func TestTelegramExportTriesAgain(t *testing.T) {
	x := newExportTest(t)
	if err := os.MkdirAll(filepath.Join(x.a.exportUploadDir(), "u", "files"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"files/a.txt": "a", "result.json": `{"name":"Bo","type":"personal_chat","id":6,"messages":[{"id":5,"type":"message","date_unixtime":"1577836920","from":"Bo","from_id":"user6","text":"hi","file":"files/a.txt"}]}`} {
		if err := os.WriteFile(filepath.Join(x.a.exportUploadDir(), "u", name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	x.a.exports.upload = "u"
	x.call(202, "POST", "/api/telegram-export/scan", map[string]any{"upload": "u"})
	x.wait("ready")
	trashExec(t, x.a, `CREATE TRIGGER refuse BEFORE INSERT ON downloads BEGIN SELECT RAISE(ABORT,'no'); END`)
	ask := map[string]any{"chats": []string{"6"}, "files": "copy"}
	x.call(202, "POST", "/api/telegram-export/import", ask)
	if job := x.wait("done"); job.Failed != 1 || job.Messages != 1 || job.Chats[0].Done || job.Chats[0].NewFiles != 1 || job.Chats[0].NewMessages != 0 {
		t.Fatalf("%+v %+v", job, job.Chats[0])
	}
	trashExec(t, x.a, `DROP TRIGGER refuse`)
	x.call(202, "POST", "/api/telegram-export/import", ask)
	if job := x.wait("done"); job.Failed != 0 || job.Files != 1 || !job.Chats[0].Done {
		t.Fatalf("%+v", job)
	}
	if _, err := os.Stat(x.a.exportUploadDir()); !os.IsNotExist(err) {
		t.Error("the upload stayed", err)
	}
}

// One page has messages of summer and winter.
func TestTelegramExportSummerTime(t *testing.T) {
	x := newExportTest(t)
	page := exportPageOf("Ann", exportSaid("1", "28.03.2026 12:00:00 UTC+01:00", "Ann", exportWord("winter"))+exportSaid("2", "30.03.2026 12:00:00 UTC+02:00", "Ann", exportWord("summer")))
	x.call(202, "POST", "/api/telegram-export/scan", map[string]any{"folder": x.write(map[string]string{"messages.html": page})})
	job := x.wait("ready")
	x.call(202, "POST", "/api/telegram-export/import", map[string]any{"chats": []string{job.Chats[0].Key}, "files": "none"})
	x.wait("done")
	if got := x.one(`SELECT group_concat(strftime('%d %H',date,'unixepoch')) FROM (SELECT date FROM tgdl_chat_messages ORDER BY date)`); got != "28 11,30 10" {
		t.Error(got)
	}
}

func TestTelegramExportProblems(t *testing.T) {
	x := newExportTest(t)
	for code, dir := range map[string]string{
		"path": "relative", "no_folder": filepath.Join(t.TempDir(), "none"), "no_export": t.TempDir(),
	} {
		if got := x.call(400, "POST", "/api/telegram-export/scan", map[string]any{"folder": dir})["code"]; got != code {
			t.Errorf("%s: %v", code, got)
		}
	}
	for content, code := range map[string]string{
		`{"messages": 5}`: "not_export", `[]`: "not_export", `{"a": 1}`: "not_export", ``: "broken",
		exportOneChat[:len(exportOneChat)/2]: "broken",
	} {
		x.call(202, "POST", "/api/telegram-export/scan", map[string]any{"folder": x.write(map[string]string{"result.json": content})})
		if job := x.wait("error"); job.Code != code {
			t.Errorf("%.20q: %+v", content, job)
		}
		x.call(409, "POST", "/api/telegram-export/import", map[string]any{"chats": []string{"1"}, "files": "copy"})
	}
	for content, code := range map[string]string{"<html>": "broken", "<html><body><div class=\"message\">x</div></body></html>": "not_export"} {
		x.call(202, "POST", "/api/telegram-export/scan", map[string]any{"folder": x.write(map[string]string{"messages.html": content})})
		if job := x.wait("error"); job.Code != code {
			t.Errorf("%s: %+v", content, job)
		}
	}
	guest, err := x.a.sessions.Create(context.Background(), "guest")
	if err != nil {
		t.Fatal(err)
	}
	if w := requestPurge(x.a, guest, "GET", "/api/telegram-export", ""); w.Code != 403 {
		t.Errorf("a guest: %d", w.Code)
	}
}

// A page as export_output_html.cpp writes it: every block on lines of its own.
func exportPageOf(title, messages string) string {
	return `<!DOCTYPE html>
<html>

 <head>

  <meta charset="utf-8"/>
<title>Exported Data</title>

 </head>

 <body onload="CheckLocation();">

  <div class="page_wrap">

   <div class="page_header">

    <div class="content">

     <div class="text bold">
` + title + `
     </div>

    </div>

   </div>

   <div class="page_body chat_page">

    <div class="history">
` + messages + `
    </div>

   </div>

  </div>

 </body>

</html>
`
}

func exportSaid(id, date, from, inner string) string {
	class := "message default clearfix"
	if from != "" {
		from = "\n       <div class=\"from_name\">\n" + from + "\n       </div>\n"
	} else {
		class += " joined"
	}
	return `
     <div class="` + class + `" id="message` + id + `">

      <div class="body">

       <div class="pull_right date details" title="` + date + `">
10:02
       </div>
` + from + inner + `
      </div>

     </div>
`
}

func exportEvent(id, words string) string {
	return "\n     <div class=\"message service\" id=\"message" + id + "\">\n\n      <div class=\"body details\">\n" + words + "\n      </div>\n\n     </div>\n"
}

func exportWord(text string) string {
	return "\n       <div class=\"text\">\n" + text + "\n       </div>\n"
}

func TestTelegramExportWebPages(t *testing.T) {
	x := newExportTest(t)
	const chat = "-1000000000077"
	media := func(class, title, link, status string) string {
		tag, href := "div", ""
		if link != "" {
			tag, class, href = "a", "block_link "+class, ` href="`+link+`"`
		}
		return "\n<div class=\"media_wrap clearfix\">\n\n<" + tag + " class=\"media clearfix pull_left " + class + "\"" + href + ">\n\n<div class=\"fill pull_left\">\n\n</div>\n\n<div class=\"body\">\n\n<div class=\"title bold\">\n" +
			title + "\n</div>\n\n<div class=\"status details\">\n" + status + "\n</div>\n\n</div>\n\n</" + tag + ">\n\n</div>\n"
	}
	one := exportEvent("-1", "1 January 2019") +
		exportSaid("-999999995", "01.01.2019 07:00:00 UTC+07:00", "Ann", exportWord("from the old group")) +
		exportEvent("-2", "1 January 2020") +
		exportEvent("1", "Ann converted a basic group to this supergroup &laquo;Hikers&raquo;") +
		exportEvent("2", "Ann created topic &laquo;Routes &amp; maps&raquo;") +
		exportSaid("3", "01.01.2020 07:02:00 UTC+07:00", "Ann", `
       <div class="reply_to details">
In reply to <a href="#go_to_message2" onclick="return GoToMessage(2)">this message</a>
       </div>
`+exportWord(`🏔 <strong>Doi</strong> see <a href="https://example.com/">map</a><br><a href="https://t.me/annhikes">@annhikes</a> &lt;3 <a href="" onclick="return ShowHashtag(&quot;up&quot;)">#up</a><br>  <a href="https://a.bc/">a.bc</a>`)) +
		exportSaid("4", "01.01.2020 07:03:00 UTC+07:00", "", `
       <div class="media_wrap clearfix">

        <a class="photo_wrap clearfix pull_left" href="photos/photo_1.jpg">

         <img class="photo" src="photos/photo_1_thumb.jpg" style="width: 40px; height: 30px"/>

        </a>

       </div>
`+exportWord("the top"))
	two := exportSaid("5", "01.01.2020 07:04:00 UTC+07:00", "Bo via @gif", `
       <div class="pull_left forwarded userpic_wrap">

       </div>

       <div class="forwarded body">

        <div class="from_name">
News <span class="date details" title="01.01.2020 06:00:00 UTC+07:00"> 01.01.2020 06:00:00</span>
        </div>

        <div class="reply_to details">
In reply to <a href="messages.html#go_to_message3">this message</a>
        </div>
`+media("media_video", "Video file", "", "01:05, 3.1 MB")+exportWord("a <span class=\"spoiler hidden\" onclick=\"ShowSpoiler(this)\"><span aria-hidden=\"true\">secret</span></span>")+`
       </div>
`) +
		exportSaid("6", "01.01.2020 07:05:00 UTC+07:00", "Cy", media("media_file", "plan.pdf", "files/plan.pdf", "4 B")) +
		exportSaid("7", "01.01.2020 07:06:00 UTC+07:00", "", media("media_file", "outside.txt", "../outside.txt", "4 B")) +
		exportSaid("8", "01.01.2020 07:07:00 UTC+07:00", "", `
<div class="media_wrap clearfix">

<div class="media_poll">

<div class="question bold">
When?
</div>

<div class="details">
Anonymous poll
</div>

<div class="answer">
- Sunday <span class="details">1 vote, chosen vote</span>
</div>

</div>

</div>
`) +
		exportEvent("9", "Cy invited Di and Ed") + exportEvent("10", "Cy was invited by Bo") +
		exportEvent("11", `Ann pinned <a href="messages.html#go_to_message3">this message</a>`)
	files := map[string]string{"messages.html": exportPageOf("Hikers", one), "messages2.html": exportPageOf("Hikers", two),
		"photos/photo_1.jpg": "the photo", "photos/photo_1_thumb.jpg": "small", "files/plan.pdf": "plan"}
	dir := x.write(files)
	if err := os.WriteFile(filepath.Join(filepath.Dir(dir), "outside.txt"), []byte("none"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := x.a.config.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	cfg["groups"] = []any{map[string]any{"id": chat, "name": "Mountains", "type": "group"}, map[string]any{"id": "-1000000000078", "name": "Hikers", "type": "group"}}
	if err := x.a.config.Save(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}

	// The only chat of that name is taken for it, unless its messages differ.
	x.call(202, "POST", "/api/telegram-export/scan", map[string]any{"folder": dir})
	c := *x.wait("ready").Chats[0]
	if want := (exportChat{Key: "page:.", GroupID: "-1000000000078", Name: "Hikers", Into: "Hikers", Type: "group", Ask: true, Here: true, Messages: 12, NewMessages: 12, Files: 2, NewFiles: 2, NewBytes: 13, Left: 2, First: 1546300800, Last: 1577837220}); c != want {
		t.Fatalf("found  %+v\nwanted %+v", c, want)
	}
	trashExec(t, x.a, `INSERT INTO tgdl_chat_messages(group_id,message_id,date,sender_id,sender_name,text,archived_at) VALUES('-1000000000078',3,1500000000,'1','X','other',1)`)
	x.call(202, "POST", "/api/telegram-export/scan", map[string]any{"folder": filepath.Join(dir, "messages.html")})
	if c = *x.wait("ready").Chats[0]; !c.Own || c.Into != "" || c.Here || !strings.HasPrefix(c.GroupID, "-8") {
		t.Fatalf("a chat with other messages: %+v", c)
	}
	aim := func(want int, group string) map[string]any {
		t.Helper()
		return x.call(want, "PUT", "/api/telegram-export/chat", map[string]any{"key": "page:.", "groupId": group, "name": "Someone", "type": "user"})
	}
	if code := aim(409, "-1000000000078")["code"]; code != "other_chat" {
		t.Errorf("aimed at a chat with other messages: %v", code)
	}
	aim(400, "x")
	aim(200, "123")
	aim(200, "")
	// The same message at the same time tells the chat, whatever its name.
	trashExec(t, x.a, `INSERT INTO tgdl_chat_messages(group_id,message_id,date,sender_id,sender_name,text,archived_at) VALUES(?,3,1577836920,'5','Ann','kept',1),(?,1000,1600000000,'self','Cy','newer',1)`, chat, chat)
	x.call(202, "POST", "/api/telegram-export/scan", map[string]any{"folder": dir})
	if c = *x.wait("ready").Chats[0]; c.GroupID != chat || c.Into != "Mountains" || c.NewMessages != 11 {
		t.Fatalf("a chat with the same messages: %+v", c)
	}
	aim(200, "")
	x.call(202, "POST", "/api/telegram-export/import", map[string]any{"chats": []string{"page:."}, "files": "copy"})
	job := x.wait("done")
	own := job.Chats[0].GroupID
	if job.Messages != 12 || job.Files != 2 || job.Failed != 0 {
		t.Fatalf("brought in: %+v", job)
	}
	for query, want := range map[string]string{
		`SELECT text||'|'||topic_id||'|'||COALESCE(reply_to,'-')||'|'||date||'|'||channel_id FROM tgdl_chat_messages WHERE group_id=?1 AND message_id=3`: "🏔 Doi see map\n@annhikes <3 #up\n  a.bc|2|-|1577836920|0",
		`SELECT entities FROM tgdl_chat_messages WHERE group_id=?1 AND message_id=3`:                                                                     `[{"t":"bold","o":3,"l":3},{"t":"text_url","o":11,"l":3,"u":"https://example.com/"},{"t":"mention","o":15,"l":9},{"t":"hashtag","o":28,"l":3},{"t":"url","o":34,"l":4}]`,
		`SELECT sender_name||'|'||media_kind||'|'||text FROM tgdl_chat_messages WHERE group_id=?1 AND message_id=4`:                                      "Ann|photo|the top",
		`SELECT sender_name||'|'||forward||'|'||reply_to||'|'||media_kind||'|'||text FROM tgdl_chat_messages WHERE group_id=?1 AND message_id=5`:         `Bo|{"name":"News"}|3|video|a secret`,
		`SELECT sender_name||'|'||media_name FROM tgdl_chat_messages WHERE group_id=?1 AND message_id=6`:                                                 "Cy|plan.pdf",
		`SELECT text FROM tgdl_chat_messages WHERE group_id=?1 AND message_id=8`:                                                                         "When?\n• Sunday",
		`SELECT service||'|'||sender_name||'|'||date FROM tgdl_chat_messages WHERE group_id=?1 AND message_id=2`:                                         `{"a":"topic_create","title":"Routes \u0026 maps"}|Ann|1577811600`,
		`SELECT service||'|'||sender_name FROM tgdl_chat_messages WHERE group_id=?1 AND message_id=9`:                                                    `{"a":"join","users":["Di and Ed"]}|Cy`,
		`SELECT service FROM tgdl_chat_messages WHERE group_id=?1 AND message_id=10`:                                                                     `{"a":"other","raw":"","text":"Cy was invited by Bo"}`,
		`SELECT service||'|'||reply_to FROM tgdl_chat_messages WHERE group_id=?1 AND message_id=11`:                                                      `{"a":"pin"}|3`,
		`SELECT text FROM tgdl_chat_messages WHERE group_id=?1 AND message_id=2000000005`:                                                                "from the old group",
		`SELECT file_type||'|'||group_name||'|'||posted_at FROM downloads WHERE group_id=?1 AND message_id=4`:                                            "photo|Hikers|1577836980",
	} {
		if got := x.one(query, own); got != want {
			t.Errorf("%s\n got %q\nwant %q", query, got, want)
		}
	}
	x.call(200, "GET", "/api/chats/"+own+"/messages", nil)
	aim(409, chat)

	// The same export again finds the chat it became. Into a chat with
	// messages, names get the IDs they have there.
	x.call(202, "POST", "/api/telegram-export/scan", map[string]any{"folder": dir})
	if c = *x.wait("ready").Chats[0]; c.GroupID != own || c.NewMessages != 0 || c.NewFiles != 0 {
		t.Fatalf("again: %+v", c)
	}
	aim(200, chat)
	x.call(202, "POST", "/api/telegram-export/import", map[string]any{"chats": []string{"page:."}, "files": "none"})
	x.wait("done")
	if got := x.one(`SELECT group_concat(sender_id||'/'||channel_id) FROM (SELECT * FROM tgdl_chat_messages WHERE group_id=? AND message_id IN (4,6) ORDER BY message_id)`, chat); got != "5/77,self/77" {
		t.Errorf("senders: %s", got)
	}
}

func TestTelegramExportWebPagesOfAccount(t *testing.T) {
	x := newExportTest(t)
	entry := func(dir, name, kind string) string {
		return "<a class=\"entry block_link clearfix\" href=\"../chats/" + dir + "/messages.html#allow_back\">\n<div class=\"body\">\n<div class=\"pull_right info details\">\n" + kind + "\n</div>\n<div class=\"name bold\">\n" + name + "\n</div>\n</div>\n</a>\n"
	}
	dir := x.write(map[string]string{
		"export_results.html":             exportPageOf("Exported Data", `<div class="rows names"><div class="row"><div class="label details">First name</div><div class="value bold">Ann</div></div></div>`),
		"lists/chats.html":                exportPageOf("Chats", entry("chat_2", "Bo", "private")+entry("chat_10", "Old news", "channel")),
		"chats/chat_2/messages.html":      exportPageOf("Bo ", exportSaid("12", "01.01.2020 10:02:00", "Bo", exportWord("hi"))+exportSaid("13", "01.01.2020 10:03:00", "Ann", exportWord("hello"))),
		"chats/chat_10/messages.html":     exportPageOf("Old news", exportSaid("1", "01.01.2020 10:02:00", "Old news", `<div class="media_wrap clearfix"><a class="video_file_wrap clearfix pull_left" href="../../chats/chat_10/video_files/a.mp4"><div class="video_duration">0:07</div></a></div>`)),
		"chats/chat_10/video_files/a.mp4": "film",
	})
	x.call(202, "POST", "/api/telegram-export/scan", map[string]any{"folder": dir})
	job := x.wait("ready")
	if len(job.Chats) != 2 || job.Chats[0].Name != "Bo" || job.Chats[0].Type != "user" || job.Chats[1].Type != "channel" || job.Chats[1].Files != 1 || job.Chats[0].GroupID == job.Chats[1].GroupID {
		t.Fatalf("found: %+v %+v", job.Chats[0], job.Chats[1])
	}
	x.call(200, "PUT", "/api/telegram-export/chat", map[string]any{"key": "page:chats/chat_2", "groupId": "6", "name": "Bo B"})
	if code := x.call(409, "PUT", "/api/telegram-export/chat", map[string]any{"key": "page:chats/chat_10", "groupId": "6"})["code"]; code != "taken" {
		t.Errorf("two chats into one: %v", code)
	}
	x.call(202, "POST", "/api/telegram-export/import", map[string]any{"chats": []string{"page:chats/chat_2", "page:chats/chat_10"}, "files": "copy"})
	if job = x.wait("done"); job.Messages != 3 || job.Files != 1 || job.Failed != 0 {
		t.Fatalf("brought in: %+v", job)
	}
	if got := x.one(`SELECT group_concat(sender_id) FROM (SELECT sender_id FROM tgdl_chat_messages WHERE group_id='6' ORDER BY message_id)`); got != "6,self" {
		t.Errorf("senders: %s", got)
	}
	if got := x.one(`SELECT file_type||'|'||media_duration_ms FROM downloads WHERE group_name='Old news'`); got != "video|7000" {
		t.Errorf("the film: %s", got)
	}
}
