package app

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServerLogPage(t *testing.T) {
	var console bytes.Buffer
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), manualForwards: true, Output: &console})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	token, err := a.sessions.Create(context.Background(), "admin")
	if err != nil {
		t.Fatal(err)
	}
	for range serverLogLines {
		a.logf("one of many")
	}
	a.logf("Alerts: message failed")
	fmt.Fprint(a.output, "[ai-faces] faces scan: ")
	fmt.Fprint(a.output, "12 photos\nhttp://a: b\n")
	seen := func(query string) []any {
		t.Helper()
		out := watchCall(t, a, token, "GET", "/api/maintenance/logs/recent"+query, "", 200)
		if out["total"] != float64(serverLogLines) {
			t.Fatal(out["total"])
		}
		return out["logs"].([]any)
	}
	last := seen("?limit=3")
	for i, want := range []string{"alerts error message failed", "ai-faces info faces scan: 12 photos", "server info http://a: b"} {
		line := last[i].(map[string]any)
		if got := fmt.Sprint(line["source"], " ", line["level"], " ", line["msg"]); got != want {
			t.Errorf("%q, not %q", got, want)
		}
	}
	if errors := seen("?level=error"); len(errors) != 1 {
		t.Error(errors)
	}
	// Who can read this page must not learn how to take over the account.
	r := httptest.NewRequest("POST", "http://localhost/api/auth/reset/request", strings.NewReader("{}"))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "http://localhost")
	rr := httptest.NewRecorder()
	a.Handler().ServeHTTP(rr, r)
	if rr.Code != http.StatusOK || !strings.Contains(console.String(), "Token: ") {
		t.Fatal(rr.Code, rr.Body.String())
	}
	if lines, _ := a.log.last("", serverLogLines); strings.Contains(fmt.Sprint(lines), "Token") {
		t.Error("the token is on the page")
	}
}

// Files that wait for a backup are deleted when it is done.
func TestForwardedFilesGoAfterTheBackup(t *testing.T) {
	a, token := hookTestApp(t)
	ctx := context.Background()
	watchCall(t, a, token, "PUT", "/api/groups/-100", `{"enabled":true,"name":"Trip","autoForward":{"enabled":true,"destination":"me","deleteAfterForward":true}}`, 200)
	add := func(message int) string {
		t.Helper()
		name := fmt.Sprintf("Trip/%d.jpg", message)
		path := filepath.Join(a.downloadsDir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		trashExec(t, a, fmt.Sprintf(`INSERT INTO downloads(id,group_id,message_id,file_name,file_type,file_path,file_size,status) VALUES(%d,'-100',%d,'x','photo','%s',5,'completed')`, message, message, name))
		trashExec(t, a, fmt.Sprintf(`INSERT INTO tgdl_processing_attempts(id,group_id,message_id,created_at,local_delete_status) VALUES(%d,'-100',%d,1,'deferred_backup_pending')`, message, message))
		return path
	}
	one, two := add(1), add(2)
	trashExec(t, a, `INSERT INTO backup_destinations(id,name,provider,config_blob,enabled,mode,created_at) VALUES(1,'NAS','local',x'00',1,'mirror',1)`)
	trashExec(t, a, `INSERT INTO backup_jobs(destination_id,download_id,status) VALUES(1,1,'done'),(1,2,'pending')`)
	if err := a.deleteForwardedLater(ctx); err != nil {
		t.Fatal(err)
	}
	if regularFile(one) || !regularFile(two) {
		t.Fatal("only the first is backed up", regularFile(one), regularFile(two))
	}
	if got := trashText(t, a, `SELECT local_delete_status FROM tgdl_processing_attempts ORDER BY id`); got != "deleted\ndeferred_backup_pending" {
		t.Fatal(got)
	}
	// Not any more, once the chat is to keep them.
	trashExec(t, a, `UPDATE backup_jobs SET status='done'`)
	watchCall(t, a, token, "PUT", "/api/groups/-100", `{"autoForward":{"enabled":true,"destination":"me","deleteAfterForward":false}}`, 200)
	if err := a.deleteForwardedLater(ctx); err != nil {
		t.Fatal(err)
	}
	if !regularFile(two) {
		t.Fatal("deleted against the settings")
	}
}
