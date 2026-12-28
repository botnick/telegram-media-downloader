package app

import (
	"context"
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInfoFiles(t *testing.T) {
	ctx := context.Background()
	a, _ := archiveTestApp(t, false)
	write := func(name, content string) {
		t.Helper()
		file := filepath.Join(a.downloadsDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		raw, _ := os.ReadFile(filepath.Join(a.downloadsDir, filepath.FromSlash(name)))
		return string(raw)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := a.db.Writer.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	sync := func(on bool) {
		t.Helper()
		if err := a.syncInfoFiles(ctx, on); err != nil {
			t.Fatal(err)
		}
	}
	add := func(id int, kind, file, caption string) {
		exec(`INSERT INTO downloads(id,group_id,group_name,message_id,file_name,file_type,file_path,caption,posted_at) VALUES(?,?,?,?,?,?,?,?,?)`,
			id, "-1001", "Boats & <Bays>", id, filepath.Base(file), kind, file, caption, 1767225600+43200)
	}
	write("Boats/videos/one.mp4", "1")
	write("Boats/videos/two.mp4", "2")
	write("Boats/videos/two.nfo", "somebody else's")
	write("Boats/images/three.jpg", "3")
	add(1, "video", "Boats/videos/one.mp4", "#sea\nThe <old> harbour & its boats\nat dawn #Sea #ทะเล")
	add(2, "video", `Boats\videos\two.mp4`, "")
	add(3, "photo", "Boats/images/three.jpg", "a photo")
	add(4, "video", "Boats/videos/away.mp4", "not on the disk")
	exec(`INSERT INTO tgdl_transcripts(download_id,status,text,segments,language,updated_at) VALUES(1,?,'hello you',?,'en',5)`, speechDone,
		`[{"s":0,"e":1500,"t":" hello "},{"s":3661001,"e":3662000,"t":"you"},{"s":5,"e":5,"t":"no time"}]`)

	sync(true)
	var movie struct {
		Title, Plot, Premiered, Studio string
		Tag                            []string `xml:"tag"`
	}
	raw := read("Boats/videos/one.nfo")
	raw = strings.NewReplacer("<title>", "<Title>", "</title>", "</Title>", "<plot>", "<Plot>", "</plot>", "</Plot>", "premiered>", "Premiered>", "studio>", "Studio>").Replace(raw)
	if err := xml.Unmarshal([]byte(raw), &movie); err != nil {
		t.Fatal(err, raw)
	}
	if movie.Title != "The <old> harbour & its boats" || !strings.HasSuffix(movie.Plot, "#ทะเล") || !strings.HasPrefix(movie.Premiered, "2026-01-0") || movie.Studio != "Boats & <Bays>" || strings.Join(movie.Tag, ",") != "sea,ทะเล" {
		t.Fatalf("%+v", movie)
	}
	if got := read("Boats/videos/one.en.srt"); got != "1\n00:00:00,000 --> 00:00:01,500\nhello\n\n2\n01:01:01,001 --> 01:01:02,000\nyou\n\n" {
		t.Fatalf("%q", got)
	}
	if read("Boats/videos/two.nfo") != "somebody else's" || read("Boats/images/three.nfo") != "" || read("Boats/videos/away.nfo") != "" {
		t.Fatal("wrote where it should not")
	}

	files, err := a.importWalk(ctx, a.downloadsDir)
	if err == nil {
		files, err = a.withoutInfoFiles(ctx, a.downloadsDir, files)
	}
	if err != nil || len(files) != 4 {
		t.Fatal(files, err)
	}

	// An edited caption, a renamed file, and one that came back.
	exec(`UPDATE downloads SET caption='New words' WHERE id=1`)
	write("Boats/videos/away.mp4", "4")
	sync(true)
	if !strings.Contains(read("Boats/videos/one.nfo"), "<title>New words</title>") || read("Boats/videos/away.nfo") == "" {
		t.Fatal("not brought up to date")
	}
	if err := os.MkdirAll(filepath.Join(a.downloadsDir, "Ships"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(a.downloadsDir, "Boats/videos/one.mp4"), filepath.Join(a.downloadsDir, "Ships/1.mp4")); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE downloads SET file_path='Ships/1.mp4' WHERE id=1`)
	exec(`DELETE FROM downloads WHERE id=4`)
	sync(true)
	if read("Ships/1.nfo") == "" || read("Ships/1.en.srt") == "" || read("Boats/videos/one.nfo")+read("Boats/videos/one.en.srt")+read("Boats/videos/away.nfo") != "" {
		t.Fatal("did not follow the video")
	}

	// They are not files of the chat, whoever looks through the disk.
	var scanned, added, skipped, failed int
	a.ingestReindexFile(ctx, filepath.Join(a.downloadsDir, "Ships/1.nfo"), "Ships/1.nfo", "", "-1", "Ships", &scanned, &added, &skipped, &failed)
	if added != 0 || skipped != 1 {
		t.Fatal("taken for a video")
	}

	// What somebody corrected is theirs from then on.
	write("Ships/1.en.srt", "corrected")
	exec(`UPDATE tgdl_transcripts SET updated_at=6 WHERE download_id=1`)
	for range 2 {
		if sync(true); read("Ships/1.en.srt") != "corrected" {
			t.Fatal("overwrote a corrected file")
		}
	}
	sync(false)
	if read("Ships/1.en.srt") != "corrected" || read("Ships/1.nfo") != "" {
		t.Fatal("removed a corrected file, or kept ours")
	}
	if err := os.Remove(filepath.Join(a.downloadsDir, "Ships/1.en.srt")); err != nil {
		t.Fatal(err)
	}
	sync(true)

	// Off: ours go, with a folder nothing else is in.
	if err := os.Remove(filepath.Join(a.downloadsDir, "Ships/1.mp4")); err != nil {
		t.Fatal(err)
	}
	sync(false)
	if _, err := os.Stat(filepath.Join(a.downloadsDir, "Ships")); !os.IsNotExist(err) {
		t.Fatal("left behind", err)
	}
	if read("Boats/videos/two.nfo") != "somebody else's" {
		t.Fatal("removed a file that is not ours")
	}
	var left int
	if err := a.db.Reader.QueryRowContext(ctx, `SELECT COUNT(*) FROM tgdl_info_files`).Scan(&left); err != nil || left != 0 {
		t.Fatal(left, err)
	}
}
