package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func writeMedia(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readMedia(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
	return string(data)
}

// #136: a chat's files move from the folder named after its ID (or an old
// name) into the folder new downloads use; topic folders below stay, nothing
// is overwritten, folders other chats use stay, and the catalog follows.
func TestFolderNamesFollowChatNames(t *testing.T) {
	ctx := context.Background()
	a, err := newConfiguredTestApp(ctx, Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	cfg, _ := a.config.Load(ctx)
	cfg["groups"] = []any{
		map[string]any{"id": "-1001", "name": "Real: Name", "enabled": false},
		map[string]any{"id": "-1002", "name": "Unknown", "enabled": false},
		map[string]any{"id": "-1003", "name": "New C", "enabled": false},
	}
	if err = a.config.Save(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	archiveDir := t.TempDir()
	loc, err := a.addArchiveLocation(ctx, "Drive", archiveDir)
	if err != nil {
		t.Fatal(err)
	}
	d := a.downloadsDir
	for rel, body := range map[string]string{
		"-1001/images/a.jpg":             "a",
		"-1001/Topic (5)/videos/b.mp4":   "b",
		"-1001/images/c.jpg":             "old c",
		"Real_ Name/images/c.jpg":        "new c",
		"-1002/images/u.jpg":             "u",
		"Shared/images/x.jpg":            "x",
		"Shared/images/y.jpg":            "y",
		"Old name of 1001/audio/s.mp3":   "s",
		"-1001/images/missing-later.jpg": "m",
	} {
		writeMedia(t, d, rel, body)
	}
	writeMedia(t, archiveDir, "-1001/documents/old.pdf", "pdf")
	if _, err = a.db.Writer.Exec(`INSERT INTO downloads(group_id,message_id,group_name,file_path,status) VALUES
		('-1001',1,'','-1001/images/a.jpg','completed'),
		('-1001',2,'','-1001/Topic (5)/videos/b.mp4','completed'),
		('-1001',3,'','-1001/images/c.jpg','completed'),
		('-1001',4,'Real: Name','Real_ Name/images/c.jpg','completed'),
		('-1001',5,'Old name of 1001','Old name of 1001/audio/s.mp3','completed'),
		('-1001',6,'','-1001/images/missing-later.jpg','completed'),
		('-1002',1,'','-1002/images/u.jpg','completed'),
		('-1003',1,'Shared','Shared/images/x.jpg','completed'),
		('-1004',1,'Shared','Shared/images/y.jpg','completed'),
		('-1004',2,'Shared','-1001/images/a.jpg','completed')`); err != nil {
		t.Fatal(err)
	}
	if _, err = a.db.Writer.Exec(`INSERT INTO downloads(group_id,message_id,group_name,archive_location,archive_path,status) VALUES('-1001',7,'',?,'-1001/documents/old.pdf','completed')`, loc.ID); err != nil {
		t.Fatal(err)
	}
	plan := historyHTTP(t, a, "GET", "/api/maintenance/folder-names", "")
	chats := map[string]map[string]any{}
	for _, raw := range plan["chats"].([]any) {
		c := raw.(map[string]any)
		chats[c["id"].(string)] = c
	}
	if c := chats["-1001"]; c == nil || c["status"] != "move" || c["to"] != "Real_ Name" || jobCount(c["files"]) != 6 || jobCount(c["archived"]) != 1 {
		t.Fatalf("plan -1001: %v", plan)
	}
	if chats["-1002"]["status"] != "name_unknown" || chats["-1003"]["status"] != "shared" {
		t.Fatalf("plan: %v", plan)
	}
	if err = os.Remove(filepath.Join(d, "-1001", "images", "missing-later.jpg")); err != nil {
		t.Fatal(err)
	}
	historyHTTP(t, a, "POST", "/api/maintenance/folder-names", `{"ids":["-1001","-1002","-1003"],"confirm":true}`)
	s := maintenanceDone(t, a, "folderNames")
	result, _ := s["result"].(map[string]any)
	if s["stage"] != "done" || jobCount(result["moved"]) != 4 || jobCount(result["skipped"]) != 2 {
		t.Fatal(s)
	}
	if readMedia(t, d, "Real_ Name/images/a.jpg") != "a" || readMedia(t, d, "Real_ Name/Topic (5)/videos/b.mp4") != "b" ||
		readMedia(t, d, "Real_ Name/audio/s.mp3") != "s" || readMedia(t, d, "Real_ Name/images/c.jpg") != "new c" ||
		readMedia(t, d, "-1001/images/c.jpg") != "old c" || readMedia(t, archiveDir, "Real_ Name/documents/old.pdf") != "pdf" ||
		readMedia(t, d, "-1002/images/u.jpg") != "u" || readMedia(t, d, "Shared/images/x.jpg") != "x" {
		t.Fatal("files not where expected")
	}
	for _, gone := range []string{"Old name of 1001", "-1001/Topic (5)"} {
		if _, err := os.Stat(filepath.Join(d, gone)); !os.IsNotExist(err) {
			t.Fatalf("%s left behind: %v", gone, err)
		}
	}
	paths := map[string]string{}
	rows, err := a.db.Reader.Query(`SELECT group_id||':'||message_id,COALESCE(file_path,archive_path) FROM downloads`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			t.Fatal(err)
		}
		paths[k] = v
	}
	rows.Close()
	for k, want := range map[string]string{
		"-1001:1": "Real_ Name/images/a.jpg", "-1001:2": "Real_ Name/Topic (5)/videos/b.mp4", "-1001:3": "-1001/images/c.jpg",
		"-1001:5": "Real_ Name/audio/s.mp3", "-1001:6": "-1001/images/missing-later.jpg", "-1001:7": "Real_ Name/documents/old.pdf",
		"-1004:2": "Real_ Name/images/a.jpg", "-1003:1": "Shared/images/x.jpg", "-1002:1": "-1002/images/u.jpg",
	} {
		if paths[k] != want {
			t.Fatalf("%s=%q want %q (%v)", k, paths[k], want, paths)
		}
	}
	// Moving again finds nothing new to do and moves nothing.
	historyHTTP(t, a, "POST", "/api/maintenance/folder-names", `{"ids":["-1001"],"confirm":true}`)
	s = maintenanceDone(t, a, "folderNames")
	if result, _ := s["result"].(map[string]any); s["stage"] != "done" || jobCount(result["moved"]) != 0 {
		t.Fatal(s)
	}
}

func TestFolderNamesNeedsConfirmAndChats(t *testing.T) {
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	token, err := a.sessions.Create(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{"ids":["-1001"]}`, `{"confirm":true}`, `nope`} {
		if rec := requestPurge(a, token, "POST", "/api/maintenance/folder-names", body); rec.Code != 400 {
			t.Fatalf("%s: %d", body, rec.Code)
		}
	}
}
