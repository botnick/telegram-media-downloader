package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/botnick/telegram-media-downloader/core-service/internal/download"
)

func TestFileNames(t *testing.T) {
	a, token := archiveTestApp(t, false)
	put := func(message int, name, kind, path, caption string) {
		t.Helper()
		full := filepath.Join(a.downloadsDir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(path), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := a.db.Writer.Exec(`INSERT INTO downloads(group_id,group_name,message_id,file_name,file_type,file_path,caption,topic_name,posted_at,created_at) VALUES('-100','Trips',?,?,?,?,?,'Cats',1773040000,'2026-01-01 00:00:00')`, message, name, kind, path, caption); err != nil {
			t.Fatal(err)
		}
	}
	put(1, "photo_1.jpg", "photo", "Old name/images/photo_1_1_ffff.jpg", "Beach")
	put(2, "photo_2.jpg", "photo", "Old name/images/photo_2_2_ffff.jpg", "Beach")
	put(3, "clip.mp4", "video", "Trips/Cats (5)/videos/clip_3_ffff.mp4", "")
	put(4, "clip.mp4", "video", "Trips/videos/Cats (5)/clip_4_ffff.mp4", "Cat")
	put(5, "own.pdf", "document", "somewhere/own.pdf", "Mine")
	// Another message with the same file keeps pointing at it.
	if _, err := a.db.Writer.Exec(`INSERT INTO downloads(group_id,group_name,message_id,file_name,file_type,file_path) VALUES('-200','Else',9,'x.jpg','photo','Old name/images/photo_1_1_ffff.jpg')`); err != nil {
		t.Fatal(err)
	}

	if code, out := speechCall(t, a, token, "POST", "/api/maintenance/file-names/preview", `{"template":"{nope}"}`); code != 400 || out["code"] != "BAD_TEMPLATE" {
		t.Fatalf("a wrong template: %d %v", code, out)
	}
	if code, _ := speechCall(t, a, token, "POST", "/api/config", `{"download":{"nameTemplate":"a:b"}}`); code != 400 {
		t.Fatalf("saved a wrong template: %d", code)
	}
	if code, out := speechCall(t, a, token, "POST", "/api/maintenance/file-names", `{"confirm":true}`); code != 409 || out["code"] != "NO_TEMPLATE" {
		t.Fatalf("renamed without a template: %d %v", code, out)
	}
	code, out := speechCall(t, a, token, "POST", "/api/maintenance/file-names/preview", `{"template":"{caption}"}`)
	if examples, _ := out["examples"].([]any); code != 200 || len(examples) != 2 || examples[0].(map[string]any)["to"] != "Old name/images/Beach.jpg" {
		t.Fatalf("preview: %d %v", code, out)
	}

	want := map[int]string{1: "Old name/images/2026/Beach.jpg", 2: "Old name/images/2026/Beach (2).jpg", 3: "Trips/Cats (5)/videos/2026/clip.mp4", 4: "Trips/videos/Cats (5)/2026/Cat.mp4", 5: "somewhere/own.pdf", 9: "Old name/images/2026/Beach.jpg"}
	for round := range 2 {
		result, err := a.renameFiles(t.Context(), "{year}/{caption}", func(map[string]any) {})
		if err != nil {
			t.Fatal(err)
		}
		if moved := []int{4, 0}[round]; result["moved"] != moved || result["skipped"].(map[string]int)["elsewhere"] != 1 {
			t.Fatalf("round %d: %v", round, result)
		}
		rows, err := a.db.Reader.Query(`SELECT message_id,file_path FROM downloads`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var message int
			var path string
			if err := rows.Scan(&message, &path); err != nil {
				t.Fatal(err)
			}
			if path != want[message] {
				t.Errorf("message %d is at %s, want %s", message, path, want[message])
			}
			raw, err := os.ReadFile(filepath.Join(a.downloadsDir, filepath.FromSlash(path)))
			if err != nil || !strings.Contains(string(raw), "/") {
				t.Errorf("%s: %q %v", path, raw, err)
			}
		}
		rows.Close()
	}

	if got := nameTemplate(map[string]any{"download": map[string]any{"nameTemplate": "{bad"}}); got != "" {
		t.Errorf("a template damaged by hand is used: %s", got)
	}
	if download.CheckTemplate("{date} {caption}") != nil {
		t.Error("the ready-made template is wrong")
	}
}
