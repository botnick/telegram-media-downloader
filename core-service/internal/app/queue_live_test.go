package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
	"github.com/gotd/td/tg"
)

// waitEvent reads dashboard frames until one of the wanted type arrives.
func waitQueueEvent(t *testing.T, c *ws.Client, want string, seen map[string]int) ws.Event {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case e := <-c.Events():
			for _, f := range e.Frames() {
				seen[f.Type]++
				if f.Type == want {
					return f
				}
			}
		case <-deadline:
			t.Fatalf("no %s event; saw %v", want, seen)
		}
	}
}

func payloadOf(t *testing.T, e ws.Event) map[string]any {
	t.Helper()
	p, ok := e.Payload.(map[string]any)
	if !ok {
		t.Fatalf("%s payload %T", e.Type, e.Payload)
	}
	return p
}

// Issue #137: the queue page only moves when the server reports each job's
// start, progress and end over the WebSocket.
func TestQueueLiveEventsReportStartProgressAndFinish(t *testing.T) {
	release := make(chan struct{})
	made := make(chan *fixtureAccount, 1)
	factory := func(_ engine.AccountConfig, _ *telegram.UpdateState, handler func(context.Context, tg.UpdatesClass) error, _ func(int64)) (engine.Account, error) {
		account := &fixtureAccount{handle: handler, download: func(ctx context.Context, _ telegram.Attachment, w io.Writer) error {
			if _, err := w.Write([]byte("li")); err != nil {
				return err
			}
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
			_, err := w.Write([]byte("ve"))
			return err
		}}
		made <- account
		return account, nil
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: factory})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	configureMonitor(t, a)
	client := a.hub.Add("admin")
	defer a.hub.Remove(client)
	if rec := monitorRequest(t, a, "/api/monitor/start"); rec.Code != 200 {
		t.Fatalf("start=%d %s", rec.Code, rec.Body.String())
	}
	account := <-made
	if err = account.handle(context.Background(), updateFixture()); err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	start := payloadOf(t, waitQueueEvent(t, client, "download_start", seen))
	key, _ := start["key"].(string)
	if key == "" || start["fileName"] != "live.bin" || start["fileSize"] != int64(4) || start["groupName"] == nil {
		t.Fatalf("start payload %v", start)
	}
	// The once-a-second pulse reports bytes received so far.
	progress := payloadOf(t, waitQueueEvent(t, client, "download_progress", seen))
	if progress["key"] != key || progress["received"] != int64(2) || progress["total"] != int64(4) || progress["progress"] != float64(50) {
		t.Fatalf("progress payload %v", progress)
	}
	close(release)
	waitQueueEvent(t, client, "download_complete", seen)
	if finished := payloadOf(t, waitQueueEvent(t, client, "download_finished", seen)); finished["key"] != key {
		t.Fatalf("finished payload %v", finished)
	}
	if got := a.monitor.ActiveProgress(); len(got) != 0 {
		t.Fatalf("finished job still reported active: %v", got)
	}
}

func TestQueueLiveEventsReportRetryThenFinalError(t *testing.T) {
	made := make(chan *fixtureAccount, 1)
	factory := func(_ engine.AccountConfig, _ *telegram.UpdateState, handler func(context.Context, tg.UpdatesClass) error, _ func(int64)) (engine.Account, error) {
		account := &fixtureAccount{handle: handler, download: func(context.Context, telegram.Attachment, io.Writer) error {
			return errors.New("fixture transfer failed")
		}}
		made <- account
		return account, nil
	}
	a, err := newConfiguredTestApp(context.Background(), Config{DataDir: t.TempDir(), AccountFactory: factory})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	configureMonitor(t, a) // retries: 2
	client := a.hub.Add("admin")
	defer a.hub.Remove(client)
	if rec := monitorRequest(t, a, "/api/monitor/start"); rec.Code != 200 {
		t.Fatalf("start=%d %s", rec.Code, rec.Body.String())
	}
	account := <-made
	if err = account.handle(context.Background(), updateFixture()); err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	requeued := payloadOf(t, waitQueueEvent(t, client, "download_requeued", seen))
	failed := payloadOf(t, waitQueueEvent(t, client, "download_error", seen))
	job, _ := failed["job"].(map[string]any)
	if job == nil || job["key"] != requeued["key"] || job["fileName"] != "live.bin" || !strings.HasSuffix(fmt.Sprint(failed["error"]), "fixture transfer failed") {
		t.Fatalf("error payload %v (requeued %v)", failed, requeued)
	}
	if seen["download_start"] != 2 || seen["download_finished"] != 0 {
		t.Fatalf("events %v", seen)
	}
}
