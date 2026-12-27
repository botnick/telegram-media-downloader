package download

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
)

func named(name, caption string) Item {
	at := time.Date(2026, 3, 9, 14, 5, 6, 0, time.Local)
	return Item{GroupID: "-1", GroupName: "Food / Trips", MessageID: 77, Name: name, Type: "photo", Post: Post{Date: int(at.Unix()), Caption: caption}}
}

func TestRenderName(t *testing.T) {
	long := strings.Repeat("น้ำตกที่สวยที่สุด ", 20)
	for _, c := range []struct {
		template string
		item     Item
		want     string
	}{
		{"{date} {name}", named("beach.jpg", ""), "2026-03-09 beach.jpg"},
		{"{date} {caption}", named("photo_9.jpg", "\n🎉🎉\nhttps://x.y วันเกิดแม่ ที่บ้าน\nmore"), "2026-03-09 วันเกิดแม่ ที่บ้าน.jpg"},
		{"{date} - {caption}", named("photo_9.jpg", ""), "2026-03-09.jpg"},
		{"{caption} - {date}", named("photo_9.jpg", ""), "2026-03-09.jpg"},
		{"{caption}", named("photo_9.jpg", "🎉"), "photo_9.jpg"},
		{"{year}/{month}/{day}_{time}_{id}", named("a.b.mp4", ""), "2026/03/09_14-05-06_77.mp4"},
		{"{topic}/{name}", named("a.mp4", ""), "a.mp4"},
		{"{name} ({topic})", named("a.mp4", ""), "a.mp4"},
		{"{name} [{id}]", named("a.mp4", ""), "a [77].mp4"},
		{"{chat} {type}", named("a", ""), "Food _ Trips photo"},
		{"trip {caption}", named("a.jpg", "a:b/c?"), "trip a_b_c_.jpg"},
		{"{name}", named("CON.txt", ""), "_CON.txt"},
		{"{name}", named("../../etc/passwd", ""), "_.._etc_passwd"},
		{"{caption}/{name}", named("a.jpg", ".."), "a.jpg"},
		{"{caption}/{name}", named("a.jpg", "..x.."), "x/a.jpg"},
	} {
		if err := CheckTemplate(c.template); err != nil {
			t.Errorf("%s: %v", c.template, err)
		}
		folders, file := RenderName(c.template, c.item)
		if got := strings.Join(append(folders, file), "/"); got != c.want {
			t.Errorf("%s: %q, want %q", c.template, got, c.want)
		}
	}
	_, file := RenderName("{date} {caption} {id}", named("a.jpg", long))
	if len(file) > mostName+4 || !strings.HasSuffix(file, " 77.jpg") || !utf8.ValidString(file) {
		t.Errorf("%d bytes: %q", len(file), file)
	}
	if got := Numbered("a b.tar.gz", 3); got != "a b.tar (3).gz" {
		t.Error(got)
	}
	for _, template := range []string{"{nam}", "{name", "a}", "/{name}", "{name}/", "a//b", "../{name}", `a\b`, "a:b", "a/b/c/d/e/f", "{name}\n", strings.Repeat("x", 201)} {
		if CheckTemplate(template) == nil {
			t.Errorf("%q was taken", template)
		}
	}
}

func write(text string) Client {
	return clientFunc(func(_ context.Context, _ telegram.MediaIdentity, w io.Writer) error {
		_, err := w.Write([]byte(text))
		return err
	})
}

func TestReadableNamesAreNeverTakenTwice(t *testing.T) {
	library, db := openTestLibrary(t, t.TempDir())
	item := func(id int) Item {
		i := named(fmt.Sprintf("photo_%d.jpg", id), "Sunset")
		i.MessageID, i.GroupName, i.Template = int64(id), "Trips", "{year}/{caption}"
		i.Identity = telegram.MediaIdentity{Kind: "photo", ID: strconv.Itoa(id), Size: 3}
		return i
	}
	get := func(id int) string {
		t.Helper()
		record, err := library.Ingest(t.Context(), item(id), write(fmt.Sprintf("%03d", id)))
		if err != nil {
			t.Fatal(err)
		}
		return filepath.ToSlash(record.Path)
	}
	const dir = "Trips/images/2026/"
	if got := get(1); got != dir+"Sunset.jpg" {
		t.Fatal(got)
	}
	if got := get(2); got != dir+"Sunset (2).jpg" {
		t.Fatal(got)
	}
	// A file of somebody else, one the library lists but nobody finds any
	// more, and one about to be deleted.
	if err := os.WriteFile(filepath.Join(library.root, filepath.FromSlash(dir+"Sunset (3).jpg")), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Writer.Exec(`INSERT INTO downloads(group_id,message_id,file_name,file_type,file_path) VALUES('9',9,'x','photo',?)`, dir+"Sunset (4).jpg"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Writer.Exec(`INSERT INTO tgdl_file_cleanup(path) VALUES(?)`, dir+"SUNSET (5).jpg"); err != nil {
		t.Fatal(err)
	}
	if got := get(3); got != dir+"Sunset (6).jpg" {
		t.Fatal(got)
	}
	var wait sync.WaitGroup
	for id := 10; id < 22; id++ {
		wait.Go(func() {
			if _, err := library.Ingest(t.Context(), item(id), write(fmt.Sprintf("%03d", id))); err != nil {
				t.Error(err)
			}
		})
	}
	wait.Wait()
	files, err := os.ReadDir(filepath.Join(library.root, filepath.FromSlash(dir)))
	if err != nil || len(files) != 16 {
		t.Errorf("%d files, %v", len(files), err)
	}
	var journal int
	if err := db.Reader.QueryRow(`SELECT COUNT(*) FROM tgdl_ingest_files`).Scan(&journal); err != nil || journal != 0 {
		t.Errorf("%d in the journal, %v", journal, err)
	}
}

// The server stopped before a file had its name, and somebody else's file is
// there now: it stays, and the start goes on.
func TestRecoveryLeavesForeignFilesAlone(t *testing.T) {
	for _, sum := range []string{"", strings.Repeat("0", 64)} {
		library, db := openTestLibrary(t, t.TempDir())
		item := named("a.jpg", "")
		item.GroupName, item.Template, item.Identity = "Trips", "{name}", telegram.MediaIdentity{Kind: "photo", ID: "1", Size: 3}
		if _, err := db.Writer.Exec(`INSERT INTO tgdl_message_generations(group_id,message_id,generation) VALUES('-1',77,1)`); err != nil {
			t.Fatal(err)
		}
		item.generation = 1
		path, err := library.reserve(t.Context(), item)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Writer.Exec(`UPDATE tgdl_ingest_files SET sha256=?`, sum); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(library.root, path), []byte("own"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := library.Recover(t.Context()); err != nil {
			t.Fatal(err)
		}
		if raw, err := os.ReadFile(filepath.Join(library.root, path)); err != nil || string(raw) != "own" {
			t.Errorf("the file is %q, %v", raw, err)
		}
		var left int
		if err := db.Reader.QueryRow(`SELECT (SELECT COUNT(*) FROM tgdl_ingest_files)+(SELECT COUNT(*) FROM downloads)`).Scan(&left); err != nil || left != 0 {
			t.Errorf("%d rows, %v", left, err)
		}
	}
}
