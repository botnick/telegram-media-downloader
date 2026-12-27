package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func trashExec(t *testing.T, a *App, query string, args ...any) {
	t.Helper()
	if _, err := a.db.Writer.Exec(query, args...); err != nil {
		t.Fatal(query, err)
	}
}

func trashText(t *testing.T, a *App, query string) string {
	t.Helper()
	list, err := a.db.Reader.Query(query)
	if err != nil {
		t.Fatal(query, err)
	}
	defer list.Close()
	var out []string
	for list.Next() {
		var s string
		if err := list.Scan(&s); err != nil {
			t.Fatal(query, err)
		}
		out = append(out, s)
	}
	return strings.Join(out, "\n")
}

func trashFile(a *App, rel string) string {
	b, err := os.ReadFile(filepath.Join(a.downloadsDir, filepath.FromSlash(rel)))
	if err != nil {
		return "-"
	}
	return string(b)
}

func trashOff(t *testing.T, a *App) {
	t.Helper()
	cfg, err := a.config.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	cfg["trash"] = map[string]any{"days": 0.0}
	if err := a.config.Save(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
}

// Everything that belongs to a file comes back with it.
func TestTrashBringsEverythingBack(t *testing.T) {
	a, token := archiveTestApp(t, false)
	call := func(method, path, body string, want int) map[string]any {
		t.Helper()
		return watchCall(t, a, token, method, path, body, want)
	}
	writeDownload(t, a, 1, "Chat/images/it's ภาพ.jpg", "one")
	writeDownload(t, a, 2, "Chat/images/two.jpg", "two")
	trashExec(t, a, `UPDATE downloads SET pinned=1,caption='it''s #fuji',nsfw_score=0.123456789012345678,file_hash='abc',telegram_thumb=x'00ff27' WHERE id=1`)
	trashExec(t, a, `INSERT INTO tgdl_albums(id,name,created_at) VALUES(5,'Best',1)`)
	trashExec(t, a, `INSERT INTO tgdl_album_files VALUES(5,1,77)`)
	trashExec(t, a, `INSERT INTO people(id,label,embedding_centroid,face_count,created_at,updated_at) VALUES(9,'Somchai',x'0102',1,1,1)`)
	trashExec(t, a, `INSERT INTO faces(id,download_id,x,y,w,h,embedding,person_id) VALUES(3,1,0.1,0.2,0.3,0.4,x'00ff',9)`)
	trashExec(t, a, `INSERT INTO tgdl_transcripts(download_id,status,text,updated_at) VALUES(1,'done','สวัสดีตอนเช้า',1)`)
	trashExec(t, a, `INSERT INTO tgdl_picture_texts(download_id,status,text,folded,updated_at) VALUES(1,'done','รหัสจอง','รหัสจอง',1)`)
	trashExec(t, a, `INSERT INTO tgdl_looks_apart VALUES(1,2)`)
	links := trashText(t, a, `SELECT m.name||'.'||f."from" FROM sqlite_master m JOIN pragma_foreign_key_list(m.name) f WHERE m.type='table' AND f."table"='downloads' AND f.on_delete='CASCADE' ORDER BY 1`)
	dump := func() string {
		var b strings.Builder
		for _, table := range []string{"downloads", "people", "faces", "tgdl_album_files", "tgdl_transcripts", "tgdl_picture_texts", "tgdl_looks_apart"} {
			var columns []string
			for _, c := range strings.Split(trashText(t, a, `SELECT name FROM pragma_table_info('`+table+`')`), "\n") {
				columns = append(columns, `quote("`+c+`")`)
			}
			fmt.Fprintln(&b, table, trashText(t, a, `SELECT `+strings.Join(columns, "||','||")+` FROM `+table+` ORDER BY 1`))
		}
		return b.String()
	}
	before := dump()
	out := call("DELETE", "/api/file?path=Chat/images/it%27s%20%E0%B8%A0%E0%B8%B2%E0%B8%9E.jpg&id=1", "", 200)
	batch, _ := out["trash"].(string)
	if batch == "" || trashFile(a, "Chat/images/it's ภาพ.jpg") != "-" || trashFile(a, ".trash/1/it's ภาพ.jpg") != "one" {
		t.Fatal(out)
	}
	if got := trashText(t, a, `SELECT count(*) FROM people`); got != "0" {
		t.Fatal("people", got)
	}
	list := call("GET", "/api/trash", "", 200)
	if list["count"] != 1.0 || list["bytes"] != 3.0 || list["days"] != 30.0 {
		t.Fatal(list)
	}
	// Neither a cleanup nor a scan of the folder touches what is in there.
	trashExec(t, a, `INSERT INTO tgdl_file_cleanup(path) VALUES('.trash/1/it''s ภาพ.jpg')`)
	if err := a.drainFileCleanup(context.Background()); err != nil || trashFile(a, ".trash/1/it's ภาพ.jpg") != "one" {
		t.Fatal("cleanup took a file of the trash", err)
	}
	a.runReindex(context.Background(), map[string]any{}, time.Now(), 0)
	if got := trashText(t, a, `SELECT count(*) FROM downloads WHERE file_path LIKE '%trash%' OR file_path LIKE '%ภาพ%'`); got != "0" {
		t.Fatal("reindex:", got)
	}
	trashExec(t, a, `DELETE FROM downloads WHERE id>2`)
	back := call("POST", "/api/trash/restore", `{"batch":"`+batch+`"}`, 200)
	if back["restored"] != 1.0 || back["next"] != 0.0 || trashFile(a, "Chat/images/it's ภาพ.jpg") != "one" {
		t.Fatal(back)
	}
	if after := dump(); after != before {
		t.Fatalf("changed\n%s\n---\n%s\nlinks %s", before, after, links)
	}
	if got := trashText(t, a, `SELECT count(*) FROM tgdl_transcripts_fts WHERE tgdl_transcripts_fts MATCH '"ตอนเช้า"'`); got != "1" {
		t.Fatal("search", got)
	}
	if got := trashText(t, a, `SELECT count(*) FROM tgdl_trash`); got != "0" {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(a.downloadsDir, ".trash", "1")); err != nil {
		t.Log("folder already gone")
	}
	if _, err := a.sweepTrash(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(a.downloadsDir, ".trash", "1")); !os.IsNotExist(err) {
		t.Fatal("empty folder stays")
	}
}

func TestTrashSharedFilesNamesAndConflicts(t *testing.T) {
	a, _ := archiveTestApp(t, false)
	ctx := context.Background()
	remove := func(ids ...int64) {
		t.Helper()
		if _, err := a.deleteRows(contextRequest(ctx), "b", ids, nil); err != nil {
			t.Fatal(err)
		}
	}
	restore := func(ids ...int64) trashRestored {
		t.Helper()
		got, err := a.restoreTrash(ctx, ids)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	// Two posts use one file: it stays until the second goes too, also when it
	// is renamed in between.
	writeDownload(t, a, 1, "Chat/images/a.jpg", "same")
	trashExec(t, a, `INSERT INTO downloads(id,group_id,message_id,file_name,file_path,file_size,file_type) VALUES(2,'-100',2,'a.jpg','Chat/images/a.jpg',4,'images')`)
	remove(1)
	if trashFile(a, "Chat/images/a.jpg") != "same" || trashText(t, a, trashBytesQuery) != "0" {
		t.Fatal("a file in use moved or counted")
	}
	if err := os.Rename(filepath.Join(a.downloadsDir, "Chat/images/a.jpg"), filepath.Join(a.downloadsDir, "Chat/images/b.jpg")); err != nil {
		t.Fatal(err)
	}
	trashExec(t, a, `UPDATE downloads SET file_path='Chat/images/b.jpg' WHERE file_path='Chat/images/a.jpg'`)
	trashExec(t, a, `UPDATE downloads SET file_path='Chat\images\b.jpg' WHERE id=2`)
	if err := a.moveToTrash(ctx); err != nil || trashFile(a, "Chat/images/b.jpg") != "same" {
		t.Fatal("a file in use under another spelling moved", err)
	}
	remove(2)
	if got := trashText(t, a, `SELECT DISTINCT stored FROM tgdl_trash`); !strings.HasPrefix(got, ".trash/") || strings.Contains(got, "\n") {
		t.Fatal(got)
	}
	// The first name is taken by now, so the file gets a number.
	writeDownload(t, a, 3, "Chat/images/a.jpg", "new")
	if got := restore(1); got.Restored != 1 || trashFile(a, "Chat/images/a (2).jpg") != "same" || trashFile(a, "Chat/images/a.jpg") != "new" {
		t.Fatal(got, trashText(t, a, `SELECT file_path FROM downloads`))
	}
	if got := restore(2); got.Restored != 1 || trashText(t, a, `SELECT file_path FROM downloads WHERE id=2`) != "Chat/images/a (2).jpg" {
		t.Fatal(got)
	}

	// The post came back by itself: the same file is not kept twice, another
	// one is never overwritten.
	trashExec(t, a, `INSERT INTO tgdl_albums(id,name,created_at) VALUES(5,'Best',1)`)
	writeDownload(t, a, 4, "Chat/images/d.jpg", "dddd")
	writeDownload(t, a, 5, "Chat/images/e.jpg", "eeee")
	trashExec(t, a, `INSERT INTO tgdl_album_files VALUES(5,4,77)`)
	trashExec(t, a, `UPDATE downloads SET file_hash='h'||id WHERE id IN (4,5)`)
	remove(4, 5)
	for id, hash := range map[int]string{4: "H4", 5: "other"} {
		writeDownload(t, a, id+10, fmt.Sprintf("Chat/images/x%d.jpg", id), "dddd")
		trashExec(t, a, `UPDATE downloads SET message_id=?,file_hash=? WHERE id=?`, id, hash, id+10)
	}
	if got := restore(4, 5); got.Restored != 1 || got.Blocked != 1 {
		t.Fatal(got)
	}
	if trashText(t, a, `SELECT download_id FROM tgdl_album_files`) != "14" || trashText(t, a, `SELECT id FROM tgdl_trash`) != "5" || trashFile(a, ".trash/5/e.jpg") != "eeee" || trashFile(a, ".trash/4/d.jpg") != "-" {
		t.Fatal("conflict")
	}

	// A chat folder that has another name now is followed.
	writeDownload(t, a, 6, "Old/images/f.jpg", "f")
	writeDownload(t, a, 7, "Old/images/g.jpg", "g")
	trashExec(t, a, `UPDATE downloads SET group_id='-7' WHERE id IN (6,7)`)
	remove(6)
	if err := os.Rename(filepath.Join(a.downloadsDir, "Old"), filepath.Join(a.downloadsDir, "New")); err != nil {
		t.Fatal(err)
	}
	trashExec(t, a, `UPDATE downloads SET file_path='New/images/g.jpg' WHERE id=7`)
	if got := restore(6); got.Restored != 1 || trashFile(a, "New/images/f.jpg") != "f" {
		t.Fatal(got)
	}

	// Stopped between moving a file and saving that, in both directions.
	remove(7)
	if err := os.Rename(filepath.Join(a.downloadsDir, ".trash/7/g.jpg"), filepath.Join(a.downloadsDir, "New/images/g.jpg")); err != nil {
		t.Fatal(err)
	}
	if got := restore(7); got.Restored != 1 || trashFile(a, "New/images/g.jpg") != "g" {
		t.Fatal(got)
	}
	remove(7)
	trashExec(t, a, `UPDATE tgdl_trash SET stored=path WHERE id=7`)
	if err := a.moveToTrash(ctx); err != nil || trashText(t, a, `SELECT stored FROM tgdl_trash WHERE id=7`) != ".trash/7/g.jpg" {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(a.downloadsDir, ".trash/7/g.jpg")); err != nil {
		t.Fatal(err)
	}
	if got := restore(7); got.Missing != 1 {
		t.Fatal(got)
	}
}

func TestTrashEndsAndMakesRoom(t *testing.T) {
	a, token := archiveTestApp(t, false)
	ctx := context.Background()
	call := func(method, path, body string, want int) map[string]any {
		t.Helper()
		return watchCall(t, a, token, method, path, body, want)
	}
	for id := 1; id <= 8; id++ {
		writeDownload(t, a, id, fmt.Sprintf("Chat/images/%d.jpg", id), "0123456789")
	}
	if _, err := a.deleteRows(contextRequest(ctx), "b", []int64{1, 2, 3, 4, 5, 6}, nil); err != nil {
		t.Fatal(err)
	}
	trashExec(t, a, `UPDATE tgdl_trash SET deleted_at=deleted_at-id`)
	left := func() string {
		return strings.ReplaceAll(trashText(t, a, `SELECT id FROM tgdl_trash ORDER BY id`), "\n", " ")
	}
	trashExec(t, a, `UPDATE tgdl_trash SET deleted_at=? WHERE id=6`, time.Now().AddDate(0, 0, -31).UnixMilli())
	if n, err := a.sweepTrash(ctx, time.Now()); err != nil || n != 1 || left() != "1 2 3 4 5" || trashFile(a, ".trash/6/6.jpg") != "-" {
		t.Fatal(n, err, left())
	}
	call("POST", "/api/trash/delete", `{"ids":[1]}`, 200)
	if left() != "2 3 4 5" || trashFile(a, ".trash/1/1.jpg") != "-" {
		t.Fatal(left())
	}
	// Over the size limit the trash goes before any file of the library.
	cfg, _ := a.config.Load(ctx)
	cfg["diskManagement"] = map[string]any{"enabled": true, "maxTotalSize": 40.0}
	if err := a.config.Save(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if result, _, err := a.sweepDiskRotator(ctx); err != nil || result.Deleted != 0 || left() != "" {
		// 20 in the library and 40 in the trash; entries go 20 at a time.
		t.Fatal(result, err, left())
	}
	if trashText(t, a, `SELECT count(*) FROM downloads`) != "2" {
		t.Fatal("the library lost files")
	}
	for _, bad := range []string{`{"trash":{"days":-1}}`, `{"trash":{"days":1.5}}`, `{"trash":5}`} {
		call("POST", "/api/config", bad, 400)
	}
	call("POST", "/api/config", `{"trash":{"days":0}}`, 200)
	out := call("DELETE", "/api/file?path=Chat/images/7.jpg&id=7", "", 200)
	if out["trash"] != "" || left() != "" || trashFile(a, "Chat/images/7.jpg") != "-" {
		t.Fatal("deleting with the trash off", out, left())
	}
	call("POST", "/api/config", `{"trash":{"days":7}}`, 200)
	if got := call("GET", "/api/trash", "", 200); got["days"] != 7.0 {
		t.Fatal(got)
	}
	// Downloads wait for disk space: the trash is emptied for them.
	if _, err := a.deleteRows(contextRequest(ctx), "b", []int64{8}, nil); err != nil {
		t.Fatal(err)
	}
	old := diskFreeBytes
	defer func() { diskFreeBytes = old }()
	free := func(string) (uint64, error) {
		if left() == "" {
			return 1 << 40, nil
		}
		return 5, nil
	}
	diskFreeBytes = free
	a.monitor.SetDiskGuard(a.downloadsDir, 1<<20, free)
	a.monitor.RecheckDisk(false)
	if _, err := a.sweepTrash(ctx, time.Now()); err != nil || left() != "" || a.monitor.DiskStatus().Paused {
		t.Fatal(err, left(), a.monitor.DiskStatus())
	}
}

func TestTrashManyAndPurge(t *testing.T) {
	a, token := archiveTestApp(t, false)
	var ids []int64
	for id := 1; id <= 450; id++ {
		writeDownload(t, a, id, fmt.Sprintf("Chat/images/%d.jpg", id), "x")
		ids = append(ids, int64(id))
	}
	if n, err := a.deleteRows(contextRequest(context.Background()), "b", ids, nil); err != nil || n != 450 {
		t.Fatal(n, err)
	}
	if got := trashText(t, a, `SELECT count(*) FROM tgdl_trash WHERE stored LIKE '.trash/%'`); got != "450" {
		t.Fatal(got)
	}
	total, after := 0.0, 0.0
	for {
		out := watchCall(t, a, token, "POST", fmt.Sprintf("/api/trash/restore?after=%.0f", after), `{"all":true}`, 200)
		total += out["restored"].(float64)
		if after = out["next"].(float64); after == 0 {
			break
		}
	}
	if total != 450 || trashFile(a, "Chat/images/450.jpg") != "x" {
		t.Fatal(total)
	}
	if _, err := a.deleteRows(contextRequest(context.Background()), "b", ids[:3], nil); err != nil {
		t.Fatal(err)
	}
	watchCall(t, a, token, "POST", "/api/groups/-100/delete-files", ``, 200)
	for i := 0; i < 3000 && trashText(t, a, `SELECT count(*) FROM tgdl_file_cleanup`)+trashText(t, a, `SELECT count(*) FROM tgdl_trash`)+trashFile(a, ".trash/1/1.jpg") != "00-"; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if trashText(t, a, `SELECT count(*) FROM tgdl_trash`) != "0" || trashFile(a, ".trash/1/1.jpg") != "-" {
		t.Fatal("the chat's trash outlived the chat's files")
	}
}
