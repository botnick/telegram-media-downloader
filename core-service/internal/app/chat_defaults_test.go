package app

import (
	"context"
	"testing"
)

func TestNewChatDefaultsApplyOnlyToNewChats(t *testing.T) {
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	historyHTTP(t, a, "PUT", "/api/groups/-1000000000001", `{"name":"Old","enabled":true}`)
	historyHTTP(t, a, "POST", "/api/config", `{"newChatDefaults":{"filters":{"photos":false,"voice":true,"bogus":true,"videos":"yes"},"archiveMessages":true}}`)

	g := historyHTTP(t, a, "PUT", "/api/groups/-1000000000002", `{"name":"New","enabled":true}`)["group"].(map[string]any)
	f := g["filters"].(map[string]any)
	if f["photos"] != false || f["voice"] != true || f["videos"] != true || f["bogus"] != nil || g["archiveMessages"] != true {
		t.Fatalf("new chat=%v", g)
	}
	// An explicit choice in the request still wins over the defaults.
	g = historyHTTP(t, a, "PUT", "/api/groups/-1000000000003", `{"name":"Picked","filters":{"photos":true},"archiveMessages":false}`)["group"].(map[string]any)
	f = g["filters"].(map[string]any)
	if f["photos"] != true || f["voice"] != true || g["archiveMessages"] != nil {
		t.Fatalf("explicit chat=%v", g)
	}
	cfg, _ := a.config.Load(context.Background())
	for _, old := range configuredGroupList(cfg) {
		if toString(old["id"]) == "-1000000000001" {
			if old["filters"].(map[string]any)["photos"] != true || old["archiveMessages"] != nil {
				t.Fatalf("existing chat rewritten: %v", old)
			}
			return
		}
	}
	t.Fatal("existing chat missing")
}
