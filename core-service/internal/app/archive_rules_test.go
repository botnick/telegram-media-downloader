package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestArchiveRules(t *testing.T) {
	a, token := archiveTestApp(t, true)
	ctx := context.Background()
	drive := t.TempDir()
	l, err := a.addArchiveLocation(ctx, "Drive", drive)
	if err != nil {
		t.Fatal(err)
	}
	k := a.archiveRules
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := a.db.Writer.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	file := func(id int, chat, kind string, days int) {
		t.Helper()
		rel := fmt.Sprintf("%s/%d.bin", chat, id)
		writeDownload(t, a, id, rel, strings.Repeat("x", id))
		exec(`UPDATE downloads SET group_id=?,group_name=?,file_type=?,created_at=datetime('now',?) WHERE id=?`, chat, "Chat "+chat, kind, fmt.Sprintf("-%d days", days), id)
	}
	put := func(want int, body string) map[string]any {
		t.Helper()
		code, out := speechCall(t, a, token, "PUT", "/api/archive-rules", body)
		if code != want {
			t.Fatalf("%s: %d %v", body, code, out)
		}
		return out
	}
	pass := func() {
		t.Helper()
		rules, err := k.load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		locations, _ := a.archiveLocations(ctx)
		for k.pass(ctx, rules, locations) {
		}
	}
	archived := func() string {
		t.Helper()
		var ids string
		if err := a.db.Reader.QueryRow(`SELECT COALESCE(group_concat(id,' '),'') FROM (SELECT id FROM downloads WHERE archive_location IS NOT NULL ORDER BY id)`).Scan(&ids); err != nil {
			t.Fatal(err)
		}
		return ids
	}
	check := func(what, want string) {
		t.Helper()
		// The keeper of the app looks after the rules, too.
		got := archived()
		for end := time.Now().Add(10 * time.Second); got != want && time.Now().Before(end); got = archived() {
			a.archiveJobs.wait()
			pass()
		}
		a.archiveJobs.wait()
		if got != want {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}
	file(1, "-1", "photo", 40)
	file(2, "-1", "video", 40)
	file(3, "-1", "video", 2)
	file(4, "-2", "video", 2)
	file(5, "-3", "document", 400)
	pass()
	check("no rule", "")

	for _, bad := range []string{`{"default":{"location":"nowhere"}}`, `{"default":{"location":"","days":-1}}`, `{"default":{"kinds":["songs"]}}`, `{"chats":["-1"]}`, `{"hours":"1-2"}`, `{"hours":"01:00-01:00"}`} {
		put(400, bad)
	}
	// The drive is away: everything waits.
	marker := filepath.Join(drive, archiveMarkerName)
	if err := os.Rename(marker, marker+".away"); err != nil {
		t.Fatal(err)
	}
	// A file that cannot be moved does not hold up the others, and is left
	// alone until somebody asks.
	if err := os.MkdirAll(filepath.Join(drive, "-1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(drive, "-1", "2.bin"), []byte("another"), 0o600); err != nil {
		t.Fatal(err)
	}
	loc := `"location":"` + l.ID + `"`
	put(200, `{"default":{`+loc+`,"days":30,"kinds":["videos","files"]},"chats":["-3"],"rule":{"location":""}}`)
	out := put(200, `{"chats":["-2"],"rule":{`+loc+`,"days":0}}`)
	if raw, _ := json.Marshal(out["waiting"]); string(raw) != `{"`+l.ID+`":{"bytes":6,"files":2}}` {
		t.Errorf("waiting: %s", raw)
	}
	if err := a.removeArchiveLocation(ctx, l.ID); err == nil {
		t.Error("removed a location that is in use")
	}

	pass()
	check("drive away", "")
	if err := os.Rename(marker+".away", marker); err != nil {
		t.Fatal(err)
	}
	pass()
	check("the drive is back", "4")
	_, out = speechCall(t, a, token, "GET", "/api/archive-rules", "")
	if out["problemCount"] != 1.0 || out["problems"].([]any)[0].(map[string]any)["id"] != 2.0 {
		t.Errorf("problems: %v", out["problems"])
	}
	runs := out["runs"].([]any)
	if r := runs[0].(map[string]any); len(runs) != 1 || r["kind"] != "auto" || r["files"] != 1.0 || r["bytes"] != 4.0 || r["failed"] != 1.0 || r["error"] != errArchiveDestinationTaken.Error() {
		t.Errorf("runs: %v", runs)
	}
	if err := os.Remove(filepath.Join(drive, "-1", "2.bin")); err != nil {
		t.Fatal(err)
	}
	pass()
	check("not yet", "4")
	if code, _ := speechCall(t, a, token, "POST", "/api/archive-rules/retry", `{}`); code != 200 {
		t.Fatal(code)
	}
	pass()
	check("tried again", "2 4")
	if _, err := os.Stat(filepath.Join(a.downloadsDir, "-1", "2.bin")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the original stayed: %v", err)
	}
	if raw, err := os.ReadFile(filepath.Join(drive, "-1", "2.bin")); err != nil || string(raw) != "xx" {
		t.Errorf("the copy: %q %v", raw, err)
	}

	// What somebody brought back stays.
	if code, _ := speechCall(t, a, token, "POST", "/api/archived/restore", `{"ids":[2]}`); code != 202 {
		t.Fatal(code)
	}
	a.archiveJobs.wait()
	pass()
	check("brought back", "4")

	// A mirror that has not copied a file yet needs it here.
	exec(`INSERT INTO backup_destinations(id,name,provider,config_blob,enabled,mode,created_at) VALUES(1,'B','local',x'00',1,'mirror',1)`)
	put(200, `{"chats":["-3"],"rule":{`+loc+`,"days":365}}`)
	pass()
	check("not in the backup yet", "4")
	exec(`UPDATE backup_destinations SET enabled=0`)
	pass()
	check("backed up", "4 5")

	code, view := speechCall(t, a, token, "GET", "/api/archive-rules?chat=-1", "")
	if raw, _ := json.Marshal(view); code != 200 || view["rule"] != nil || view["here"].(map[string]any)["files"] != 3.0 || view["waiting"].(map[string]any)["files"] != 0.0 || view["default"].(map[string]any)["days"] != 30.0 {
		t.Errorf("one chat: %s", raw)
	}
	if out := put(200, `{"chats":["-2","-3"],"rule":null}`); len(out["chats"].([]any)) != 3 {
		t.Errorf("chats: %v", out["chats"])
	}
	if rules, _ := k.load(ctx); len(rules.Chats) != 0 {
		t.Errorf("rules left: %v", rules.Chats)
	}
	if err := func() error { _, err := a.db.Writer.Exec(`DELETE FROM downloads WHERE id=2`); return err }(); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveHours(t *testing.T) {
	for _, c := range []struct {
		hours, at string
		want      bool
	}{{"", "12:00", true}, {"01:00-06:00", "01:00", true}, {"01:00-06:00", "06:00", false}, {"22:30-06:00", "23:00", true}, {"22:30-06:00", "05:59", true}, {"22:30-06:00", "12:00", false}} {
		at, _ := time.Parse("15:04", c.at)
		if got := (archiveRules{Hours: c.hours}).open(at); got != c.want {
			t.Errorf("%s at %s: %v", c.hours, c.at, got)
		}
	}
}

// A job somebody starts does not wait for the one that runs by itself.
func TestArchiveMakesWay(t *testing.T) {
	a, l := archiveFixture(t)
	started := make(chan struct{})
	if !a.startArchiveJob("auto", l.ID, 1, func(ctx context.Context, _ func(error)) { close(started); <-ctx.Done() }) {
		t.Fatal("not started")
	}
	<-started
	if a.startArchiveJob("auto", l.ID, 1, nil) {
		t.Fatal("two at a time")
	}
	if !a.startArchiveJob("move", l.ID, 1, func(ctx context.Context, step func(error)) { step(ctx.Err()) }) {
		t.Fatal("refused")
	}
	a.archiveJobs.wait()
	if s := a.archiveJobs.snapshot(); s.Kind != "move" || s.Done != 1 || s.Running {
		t.Errorf("%+v", s)
	}
}
