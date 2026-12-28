package app

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gotd/td/tg"
)

// Two servers with one chat: the one that comes back does not download what
// the other has, also when that went to its archive drive, and stands in
// for it when it stays away.
func TestClusterShare(t *testing.T) {
	a, as := socketTestApp(t)
	b, bs := socketTestApp(t)
	ctx := context.Background()
	aid, bid := pairClusterApps(t, a, as, b, bs)
	token := socketToken(t, a, "admin", time.Hour)

	update := updateFixture()
	message := update.Updates[0].(*tg.UpdateNewChannelMessage).Message.(*tg.Message)
	group := "-1000000000042"
	rel := "Chat/a.bin"
	rescueFile(t, b, rel)
	want, err := os.ReadFile(filepath.Join(b.downloadsDir, rel))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.Writer.Exec(`INSERT INTO downloads(id,group_id,message_id,file_name,file_path,file_size,file_type,status) VALUES(5,?,?,'a.bin',?,?,'document','completed')`, group, message.ID, rel, len(want)); err != nil {
		t.Fatal(err)
	}
	waitClusterRow(t, a, bid.PeerID, "a.bin", 1)

	set := func(owner string, cluster map[string]any) {
		t.Helper()
		cfg, err := a.config.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		g := map[string]any{"id": group, "name": "Chat", "enabled": true}
		if owner != "" {
			g["ownerPeerId"] = owner
		}
		cfg["groups"], cfg["cluster"] = []any{g}, cluster
		if err := a.config.Save(ctx, cfg); err != nil {
			t.Fatal(err)
		}
	}
	verdict := func(what, want string) {
		t.Helper()
		cfg, err := a.config.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, got, err := a.monitorVerdict(ctx, cfg, "one", message, update); err != nil || got != want {
			t.Errorf("%s: %q %v, want %q", what, got, err, want)
		}
	}
	set("", nil)
	verdict("not switched on", "")
	set("", map[string]any{"skipOwned": true})
	verdict("the other has it", rejectPeer)

	// It goes to the archive drive there, and stays in the list here.
	l, err := b.addArchiveLocation(ctx, "Drive", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(l.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := b.archiveOne(ctx, l, root, 5); err != nil {
		t.Fatal(err)
	}
	if err := b.drainFileCleanup(ctx); err != nil {
		t.Fatal(err)
	}
	waitSpeech(t, "the archived file in the list", func() bool {
		a.wakeClusterSync()
		var n int
		_ = a.db.Reader.QueryRow(`SELECT COUNT(*) FROM peer_downloads WHERE remote_id=5 AND archived=1 AND file_path=?`, rel).Scan(&n)
		return n == 1
	})
	verdict("archived there", rejectPeer)
	open := func() (int, string) {
		req, _ := http.NewRequest("GET", as.URL+"/files/_clusterref/"+bid.PeerID+"/5", nil)
		req.AddCookie(&http.Cookie{Name: "tg_dl_session", Value: token})
		res, err := as.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}
	if code, body := open(); code != 200 || body != string(want) {
		t.Errorf("opened from the archive there: %d %q", code, body)
	}
	if err := os.Remove(filepath.Join(l.Path, archiveMarkerName)); err != nil {
		t.Fatal(err)
	}
	if code, body := open(); code != 502 {
		t.Errorf("with the drive away: %d %q", code, body)
	}

	// Deleted there: it can be downloaded here again.
	if _, err := b.db.Writer.Exec(`DELETE FROM downloads WHERE id=5`); err != nil {
		t.Fatal(err)
	}
	waitSpeech(t, "the deletion", func() bool {
		a.wakeClusterSync()
		var n int
		return a.db.Reader.QueryRow(`SELECT COUNT(*) FROM peer_downloads`).Scan(&n) == nil && n == 0
	})
	verdict("deleted there", "")

	// The other one downloads this chat; this one stands in after two hours.
	set(bid.PeerID, nil)
	verdict("the other's chat", rejectOff)
	set(bid.PeerID, map[string]any{"standInHours": 2})
	verdict("it is there", rejectOff)
	if _, err := b.cluster.Revoke(ctx, aid.PeerID); err != nil { // no calls from there, either
		t.Fatal(err)
	}
	bs.Close()
	old := time.Now().Add(-3 * time.Hour)
	if _, err := a.db.Writer.Exec(`UPDATE peers SET last_seen_at=?,ws_last_seen=?,paired_at=?`, old.UnixMilli(), old.UnixMilli(), old.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	cfg, _ := a.config.Load(ctx)
	if away, err := a.peerAway(ctx, cfg, bid.PeerID); err != nil || away {
		t.Errorf("this server only just started: %v %v", away, err)
	}
	real := a.clusterSince
	a.clusterSince = old
	verdict("away for three hours", "")
	a.clusterSince = real
	if away, err := a.peerAway(ctx, cfg, "somebody"); err != nil || away {
		t.Errorf("not paired: %v %v", away, err)
	}
}
