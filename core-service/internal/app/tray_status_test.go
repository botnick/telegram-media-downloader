package app

import (
	"context"
	"errors"
	"testing"

	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
)

func TestTrayStatusReadsTheServerInProcess(t *testing.T) {
	ctx := context.Background()
	a, err := newConfiguredTestApp(ctx, Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	s, err := a.TrayStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.Engine != "stopped" || s.Queued != 0 || s.Active != 0 || s.Paused {
		t.Fatalf("idle status %+v", s)
	}
	if _, err := a.db.Writer.Exec(`INSERT INTO tgdl_work(account_id,group_id,group_name,message_id,version,identity,media_type,file_name,file_size,body,created_at,updated_at)
 VALUES('one','-100','Chat',1,1,'doc:1','document','a.bin',4,X'01',1,1),('one','-100','Chat',2,1,'doc:2','document','b.bin',4,X'01',1,1);
 UPDATE tgdl_queue_state SET paused=1 WHERE id=1;`); err != nil {
		t.Fatal(err)
	}
	if s, err = a.TrayStatus(ctx); err != nil || s.Queued != 2 || !s.Paused {
		t.Fatalf("queued status %+v %v", s, err)
	}
	// Pausing needs the engine, as the dashboard button does.
	if err := a.SetDownloadsPaused(ctx, false); !errors.Is(err, engine.ErrEngineNotRunning) {
		t.Fatalf("resume with a stopped engine: %v", err)
	}
}
