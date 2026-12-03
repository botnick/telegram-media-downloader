package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

type connectingAccount struct{ entered chan struct{} }

type messageDownloadAccount struct {
	connectingAccount
	refreshed  *telegram.RefreshedMessage
	attachment telegram.Attachment
}

func (a *messageDownloadAccount) RefreshMessage(context.Context, *tg.Message) (*telegram.RefreshedMessage, error) {
	return a.refreshed, nil
}
func (a *messageDownloadAccount) DownloadMedia(_ context.Context, attachment telegram.Attachment, w io.Writer) error {
	a.attachment = attachment
	_, err := w.Write([]byte("media"))
	return err
}

func TestDownloadMessageRefreshesAndChecksMediaIdentity(t *testing.T) {
	ctx := context.Background()
	message := &tg.Message{ID: 1, PeerID: &tg.PeerChannel{ChannelID: 42}, Media: &tg.MessageMediaDocument{Document: &tg.Document{ID: 10, Size: 5, DCID: 2, Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: "a.bin"}}}}}
	attachment, err := telegram.MessageAttachment(message)
	if err != nil {
		t.Fatal(err)
	}
	account := &messageDownloadAccount{refreshed: &telegram.RefreshedMessage{Message: message}}
	run := &running{ctx: ctx, accounts: map[string]Account{"one": account}, ids: []string{"one"}}
	controller := &Controller{state: "running", run: run}
	var output bytes.Buffer
	if err := controller.DownloadMessage(ctx, "one", message, attachment.Identity, &output); err != nil {
		t.Fatal(err)
	}
	if output.String() != "media" || account.attachment.Identity.Key() != attachment.Identity.Key() {
		t.Fatalf("download output=%q attachment=%#v", output.String(), account.attachment)
	}
	attachment.Identity.ID = "11"
	if err := controller.DownloadMessage(ctx, "one", message, attachment.Identity, &output); err == nil {
		t.Fatal("changed source identity was accepted")
	}
}

func TestLiveRouteRunsBeforeDownloadQueueAndCanSkipIt(t *testing.T) {
	work := testStore(t)
	target := Target{ID: "-10042", Name: "Source"}
	run := &running{wake: make(chan struct{}, 1), active: map[int64]context.CancelFunc{}}
	run.observing.Store(true)
	c := &Controller{
		work: work,
		filter: func(context.Context, string, *tg.Message, tg.UpdatesClass) (Target, bool, error) {
			return target, true, nil
		},
	}
	routed := false
	c.SetLiveRoute(func(_ context.Context, accountID string, got Target, message *tg.Message) (bool, error) {
		routed = accountID == "acct1" && got == target && message.ID == 715
		return true, nil
	})
	update := &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewChannelMessage{Message: testMessage(715, 0, 993), Pts: 2}}}
	if err := c.accept(context.Background(), run, "acct1", update); err != nil {
		t.Fatal(err)
	}
	var queued int
	if err := work.writer.QueryRow(`SELECT COUNT(*) FROM tgdl_work`).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if !routed || queued != 0 {
		t.Fatalf("route called=%v download work=%d", routed, queued)
	}
}

func TestLiveRouteFailurePreventsDownloadEnqueue(t *testing.T) {
	work := testStore(t)
	run := &running{wake: make(chan struct{}, 1), active: map[int64]context.CancelFunc{}}
	run.observing.Store(true)
	c := &Controller{
		work: work,
		filter: func(context.Context, string, *tg.Message, tg.UpdatesClass) (Target, bool, error) {
			return Target{ID: "-10042", Name: "Source"}, true, nil
		},
	}
	c.SetLiveRoute(func(context.Context, string, Target, *tg.Message) (bool, error) {
		return false, errors.New("route persistence failed")
	})
	update := &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewChannelMessage{Message: testMessage(716, 0, 994), Pts: 3}}}
	if err := c.accept(context.Background(), run, "acct1", update); err == nil {
		t.Fatal("expected route failure")
	}
	var queued int
	if err := work.writer.QueryRow(`SELECT COUNT(*) FROM tgdl_work`).Scan(&queued); err != nil {
		t.Fatal(err)
	}
	if queued != 0 {
		t.Fatalf("download work queued after route failure: %d", queued)
	}
}

func (a *connectingAccount) Run(ctx context.Context, ready func()) error {
	close(a.entered)
	<-ctx.Done()
	return ctx.Err()
}

type dialogCallbackAccount struct {
	connectingAccount
	list func(context.Context, int, bool) ([]telegram.Dialog, error)
}

func (a *dialogCallbackAccount) Dialogs(ctx context.Context, limit int, archived bool) ([]telegram.Dialog, error) {
	return a.list(ctx, limit, archived)
}

func TestDialogsRejectsStoppedAccountsAndIncompleteFolder(t *testing.T) {
	calls := 0
	unreachable := errors.New("archive RPC failed")
	account := &dialogCallbackAccount{list: func(_ context.Context, _ int, archived bool) ([]telegram.Dialog, error) {
		calls++
		if archived {
			return nil, unreachable
		}
		return []telegram.Dialog{{ID: "42", Name: "Visible"}}, nil
	}}
	c := &Controller{run: &running{ctx: context.Background(), accounts: map[string]Account{"one": account}, ids: []string{"one"}}}
	for _, state := range []string{"stopped", "starting", "stopping", "error"} {
		c.state = state
		if _, err := c.Dialogs(context.Background(), 500); !errors.Is(err, ErrEngineNotRunning) {
			t.Fatalf("state=%s err=%v", state, err)
		}
	}
	if calls != 0 {
		t.Fatalf("called a disconnected account %d times", calls)
	}
	c.state = "running"
	// An unreadable archive folder keeps the main list (#125) but is
	// reported, so the caller does not treat the result as complete.
	session, err := c.OpenDialogs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	items, err := session.List(500)
	if err != nil || len(items) != 1 || calls != 2 || len(session.Warnings()) != 1 || !strings.Contains(session.Warnings()[0], unreachable.Error()) {
		t.Fatalf("partial archive not reported: %+v %v calls=%d warnings=%q", items, err, calls, session.Warnings())
	}
}

func TestDialogsCancelsWithAccountRun(t *testing.T) {
	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered := make(chan struct{})
	account := &dialogCallbackAccount{list: func(ctx context.Context, _ int, _ bool) ([]telegram.Dialog, error) {
		close(entered)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	c := &Controller{state: "running", run: &running{ctx: runCtx, accounts: map[string]Account{"one": account}, ids: []string{"one"}}}
	done := make(chan error, 1)
	go func() {
		_, err := c.Dialogs(context.Background(), 500)
		done <- err
	}()
	<-entered
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("account stopped: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("dialog RPC outlived its account")
	}
}

func TestDialogsLeasePreventsIdleStopButAllowsHardStop(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	c := New(s.writer, s.reader, t.TempDir(), func(AccountConfig, *telegram.UpdateState, func(context.Context, tg.UpdatesClass) error, func(int64)) (Account, error) {
		return &readyAccount{}, nil
	}, func(context.Context, string, *tg.Message, tg.UpdatesClass) (Target, bool, error) {
		return Target{}, false, nil
	}, Sink(func(context.Context, *Work, *tg.Message, telegram.MediaDownloader) error { return nil }), nil)
	if err := c.StartJobs(ctx, ctx, []AccountConfig{{ID: "one"}}, 1, 1); err != nil {
		t.Fatal(err)
	}
	defer c.Stop(ctx)
	lease, err := c.OpenDialogs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if err := c.StopIdleJobs(ctx); err != nil {
		t.Fatal(err)
	}
	if err := lease.ctx.Err(); err != nil {
		t.Fatalf("idle drain interrupted browsing: %v", err)
	}
	if err := c.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-lease.ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("hard stop did not cancel browsing")
	}
	if _, err := lease.List(500); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped lease=%v", err)
	}
	lease.Close()
	lease.Close()
	if lease.run.jobUsers.Load() != 0 {
		t.Fatal("lease did not release exactly once")
	}
}
func (a *connectingAccount) Fingerprint() string { return "test-key" }
func (a *connectingAccount) RefreshMessage(_ context.Context, m *tg.Message) (*telegram.RefreshedMessage, error) {
	return &telegram.RefreshedMessage{Message: m, Entities: &tg.Updates{}}, nil
}
func (a *connectingAccount) DownloadMedia(context.Context, telegram.Attachment, io.Writer) error {
	return nil
}

type dialogTestAccount struct {
	connectingAccount
	active, archived       []telegram.Dialog
	activeErr, archivedErr error
}

func (a *dialogTestAccount) Dialogs(_ context.Context, _ int, archived bool) ([]telegram.Dialog, error) {
	if archived {
		return a.archived, a.archivedErr
	}
	return a.active, a.activeErr
}

// One unreadable or unfollowable folder must not empty the chat list (#125).
func TestDialogsKeepWhatWasReadWhenAFolderFails(t *testing.T) {
	one := &dialogTestAccount{
		active:      []telegram.Dialog{{ID: "-1", Name: "Main"}},
		archived:    []telegram.Dialog{{ID: "-2", Name: "Read before the gap", Archived: true}},
		archivedErr: &telegram.IncompleteDialogsError{Reason: "Telegram dialogs page is missing its last message"},
	}
	two := &dialogTestAccount{active: []telegram.Dialog{{ID: "-3", Name: "Other"}}, archivedErr: errors.New("rpc error code 400: CHANNEL_PRIVATE")}
	c := &Controller{state: "running", run: &running{accounts: map[string]Account{"one": one, "two": two}, ids: []string{"one", "two"}}}
	session, err := c.OpenDialogs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	items, err := session.List(-1)
	if err != nil || len(items) != 3 {
		t.Fatalf("items=%+v err=%v", items, err)
	}
	if warnings := session.Warnings(); len(warnings) != 2 {
		t.Fatalf("warnings=%q", warnings)
	}
	// A failure of the main folder still fails: showing only archived
	// chats would look like every other chat had gone.
	two.activeErr = errors.New("rpc error code 500: INTERNAL")
	if _, err := session.List(-1); err == nil {
		t.Fatal("main folder failure ignored")
	}
}

func TestDialogsMergeAccountsAndPreferActiveEntries(t *testing.T) {
	accountOne := &dialogTestAccount{active: []telegram.Dialog{{ID: "-1000000000042", Name: "Fresh", Type: "channel"}}, archived: []telegram.Dialog{{ID: "-1000000000042", Name: "Old", Type: "channel", Archived: true}}}
	accountTwo := &dialogTestAccount{active: []telegram.Dialog{{ID: "-1000000000042", Name: "Fresh", Type: "channel"}, {ID: "-9", Name: "Group", Type: "group"}}}
	c := &Controller{state: "running", run: &running{accounts: map[string]Account{"one": accountOne, "two": accountTwo}, ids: []string{"one", "two"}}}
	items, err := c.Dialogs(context.Background(), 500)
	if err != nil || len(items) != 2 {
		t.Fatalf("dialogs=%+v err=%v", items, err)
	}
	if items[0].ID != "-1000000000042" || items[0].Name != "Fresh" || items[0].Archived || len(items[0].AccountIDs) != 2 || items[0].AccountIDs[0] != "one" || items[0].AccountIDs[1] != "two" {
		t.Fatalf("merged channel=%+v", items[0])
	}
	if items[1].ID != "-9" || items[1].AccountIDs[0] != "two" {
		t.Fatalf("second dialog=%+v", items[1])
	}
}

func TestDialogsMergeAccessWithoutHidingReadableAccounts(t *testing.T) {
	one := &dialogTestAccount{active: []telegram.Dialog{{ID: "42", Name: "Old", Access: telegram.DialogAccess{State: "inaccessible", Code: "CHANNEL_FORBIDDEN"}}, {ID: "43", Name: "Deleted", Access: telegram.DialogAccess{State: "deleted", Code: "USER_DELETED"}}}}
	two := &dialogTestAccount{active: []telegram.Dialog{{ID: "42", Name: "Readable", Access: telegram.DialogAccess{State: "ok"}}, {ID: "43", Name: "Partial", Access: telegram.DialogAccess{State: "unknown"}}}}
	c := &Controller{state: "running", run: &running{accounts: map[string]Account{"one": one, "two": two}, ids: []string{"one", "two"}}}
	items, err := c.Dialogs(context.Background(), 500)
	if err != nil || len(items) != 2 {
		t.Fatalf("items=%+v err=%v", items, err)
	}
	if items[0].Access.State != "ok" || items[0].AccountAccess["one"].State != "inaccessible" || items[0].AccountAccess["two"].State != "ok" {
		t.Fatalf("merged=%+v", items[0])
	}
	if items[1].Access.State != "unknown" {
		t.Fatalf("partial account evidence marked every account deleted: %+v", items[1])
	}
}
func TestStopCancelsAccountStartupPromptly(t *testing.T) {
	s := testStore(t)
	entered := make(chan struct{})
	factory := func(AccountConfig, *telegram.UpdateState, func(context.Context, tg.UpdatesClass) error, func(int64)) (Account, error) {
		return &connectingAccount{entered: entered}, nil
	}
	filter := func(context.Context, string, *tg.Message, tg.UpdatesClass) (Target, bool, error) {
		return Target{}, true, nil
	}
	sink := func(context.Context, *Work, *tg.Message, telegram.MediaDownloader) error { return nil }
	c := New(s.writer, s.reader, t.TempDir(), factory, filter, Sink(sink), nil)
	request, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan error, 1)
	go func() { started <- c.Start(request, context.Background(), []AccountConfig{{ID: "one"}}, 1, 2) }()
	<-entered
	stopped := make(chan error, 1)
	go func() { stopped <- c.Stop(context.Background()) }()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(250 * time.Millisecond):
		cancel()
		<-started
		<-stopped
		t.Fatal("Stop could not cancel account startup")
	}
	if err := <-started; err == nil {
		t.Fatal("cancelled startup reported success")
	}
}

type readyAccount struct {
	connectingAccount
	refreshed *telegram.RefreshedMessage
}

func (a *readyAccount) Run(ctx context.Context, ready func()) error {
	ready()
	<-ctx.Done()
	return ctx.Err()
}
func (a *readyAccount) RefreshMessage(_ context.Context, _ *tg.Message) (*telegram.RefreshedMessage, error) {
	return a.refreshed, nil
}

func TestAttemptDeadlineFailsButRefreshedFilterSkips(t *testing.T) {
	for _, refresh := range []bool{false, true} {
		t.Run(map[bool]string{false: "bounded-timeout", true: "refreshed-filter"}[refresh], func(t *testing.T) {
			ctx := context.Background()
			s := testStore(t)
			if _, _, err := s.Enqueue(ctx, "one", Target{}, testMessage(1, 1, 1)); err != nil {
				t.Fatal(err)
			}
			if refresh {
				if _, err := s.writer.Exec(`UPDATE tgdl_work SET created_at=0`); err != nil {
					t.Fatal(err)
				}
			}
			fresh := &telegram.RefreshedMessage{Message: testMessage(1, 2, 2), Entities: &tg.Updates{Users: []tg.UserClass{&tg.User{ID: 42, Username: "allowed"}}}}
			factory := func(AccountConfig, *telegram.UpdateState, func(context.Context, tg.UpdatesClass) error, func(int64)) (Account, error) {
				return &readyAccount{refreshed: fresh}, nil
			}
			calls := 0
			filter := func(_ context.Context, _ string, _ *tg.Message, u tg.UpdatesClass) (Target, bool, error) {
				if len(u.(*tg.Updates).Users) != 1 {
					t.Error("refresh discarded user entities")
				}
				return Target{}, false, nil
			}
			sink := func(ctx context.Context, _ *Work, _ *tg.Message, _ telegram.MediaDownloader) error {
				calls++
				<-ctx.Done()
				return ctx.Err()
			}
			c := New(s.writer, s.reader, t.TempDir(), factory, filter, Sink(sink), nil)
			c.attemptLimit = func(int64) time.Duration { return 10 * time.Millisecond }
			if err := c.Start(ctx, ctx, []AccountConfig{{ID: "one"}}, 1, 1); err != nil {
				t.Fatal(err)
			}
			defer c.Stop(ctx)
			expected := "failed"
			if refresh {
				expected = "skipped"
			}
			deadline := time.Now().Add(3 * time.Second)
			var state string
			for time.Now().Before(deadline) {
				if err := s.reader.QueryRow(`SELECT status FROM tgdl_work`).Scan(&state); err != nil {
					t.Fatal(err)
				}
				if state == expected {
					break
				}
				time.Sleep(time.Millisecond)
			}
			if err := c.Stop(ctx); err != nil {
				t.Fatal(err)
			}
			if state != expected {
				t.Fatalf("status %s, want %s", state, expected)
			}
			if refresh && calls != 0 {
				t.Fatal("disallowed replacement downloaded")
			}
			if !refresh && calls != 1 {
				var storedError string
				_ = s.reader.QueryRow(`SELECT error FROM tgdl_work`).Scan(&storedError)
				t.Fatalf("deadline attempts=%d error=%s", calls, storedError)
			}
		})
	}
}

func TestPendingHistoryRecoveryPreventsStartup(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	if _, err := s.writer.Exec(`INSERT INTO tgdl_update_recovery VALUES('one',42,'gap',0)`); err != nil {
		t.Fatal(err)
	}
	factory := func(AccountConfig, *telegram.UpdateState, func(context.Context, tg.UpdatesClass) error, func(int64)) (Account, error) {
		return &readyAccount{}, nil
	}
	filter := func(context.Context, string, *tg.Message, tg.UpdatesClass) (Target, bool, error) {
		return Target{}, true, nil
	}
	c := New(s.writer, s.reader, t.TempDir(), factory, filter, Sink(func(context.Context, *Work, *tg.Message, telegram.MediaDownloader) error { return nil }), nil)
	if err := c.Start(ctx, ctx, []AccountConfig{{ID: "one"}}, 1, 1); err == nil {
		t.Fatal("lost history recovery marker")
	}
}

func TestFloodWaitReschedulesWithoutSpendingAttempts(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	if _, _, err := s.Enqueue(ctx, "one", Target{}, testMessage(1, 1, 1)); err != nil {
		t.Fatal(err)
	}
	factory := func(AccountConfig, *telegram.UpdateState, func(context.Context, tg.UpdatesClass) error, func(int64)) (Account, error) {
		return &readyAccount{}, nil
	}
	filter := func(context.Context, string, *tg.Message, tg.UpdatesClass) (Target, bool, error) {
		return Target{}, true, nil
	}
	var calls atomic.Int64
	sink := func(context.Context, *Work, *tg.Message, telegram.MediaDownloader) error {
		calls.Add(1)
		return fmt.Errorf("download: %w", &tgerr.Error{Code: 420, Type: "FLOOD_WAIT", Argument: 120})
	}
	c := New(s.writer, s.reader, t.TempDir(), factory, filter, Sink(sink), nil)
	started := time.Now()
	if err := c.Start(ctx, ctx, []AccountConfig{{ID: "one"}}, 1, 1); err != nil {
		t.Fatal(err)
	}
	defer c.Stop(ctx)
	var status string
	var attempts, retryAt int64
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if err := s.reader.QueryRow(`SELECT status,attempts,retry_at FROM tgdl_work`).Scan(&status, &attempts, &retryAt); err != nil {
			t.Fatal(err)
		}
		if calls.Load() == 1 && status == "pending" && retryAt != 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if err := c.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	// One allowed attempt, yet the item is still pending, its attempt refunded,
	// and not retried before Telegram's 120 s wait.
	wait := time.UnixMilli(retryAt).Sub(started)
	if status != "pending" || attempts != 0 || wait < 120*time.Second || wait > 125*time.Second || calls.Load() != 1 {
		t.Fatalf("status=%s attempts=%d wait=%s calls=%d", status, attempts, wait, calls.Load())
	}
}

type floodGatedAccount struct {
	readyAccount
	gated atomic.Bool
}

func (a *floodGatedAccount) FloodWaitUntil() time.Time {
	if a.gated.Load() {
		return time.Now().Add(time.Minute)
	}
	return time.Time{}
}

func TestScalerGrowsWorkersForALongQueueAndDropsOnFloodWait(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	for i := 1; i <= 30; i++ {
		if _, _, err := s.Enqueue(ctx, "one", Target{}, testMessage(i, 1, int64(i))); err != nil {
			t.Fatal(err)
		}
	}
	account := &floodGatedAccount{}
	factory := func(AccountConfig, *telegram.UpdateState, func(context.Context, tg.UpdatesClass) error, func(int64)) (Account, error) {
		return account, nil
	}
	filter := func(context.Context, string, *tg.Message, tg.UpdatesClass) (Target, bool, error) {
		return Target{}, true, nil
	}
	var inFlight, peak atomic.Int64
	release := make(chan struct{})
	sink := func(ctx context.Context, _ *Work, _ *tg.Message, _ telegram.MediaDownloader) error {
		n := inFlight.Add(1)
		defer inFlight.Add(-1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return ctx.Err()
	}
	c := New(s.writer, s.reader, t.TempDir(), factory, filter, Sink(sink), nil)
	c.SetScaling(Scaling{Min: 1, Max: 8, Interval: 20 * time.Millisecond})
	if err := c.Start(ctx, ctx, []AccountConfig{{ID: "one"}}, 2, 1); err != nil {
		t.Fatal(err)
	}
	defer c.Stop(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && peak.Load() < 8 {
		time.Sleep(10 * time.Millisecond)
	}
	if peak.Load() != 8 {
		t.Fatalf("scaler peak=%d, want 8", peak.Load())
	}
	account.gated.Store(true)
	for time.Now().Before(deadline) {
		if status, _ := c.Status(ctx); status["workers"] == 1 {
			close(release)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(release)
	status, _ := c.Status(ctx)
	t.Fatalf("flood did not drop workers: %v", status)
}

type repairingAccount struct {
	readyAccount
	repairs atomic.Int64
}

func (a *repairingAccount) RepairHistoryUntilDone(context.Context) { a.repairs.Add(1) }

func TestChannelGapIsRepairedWithoutStoppingTheMonitor(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	account := &repairingAccount{}
	var gap func(int64)
	factory := func(_ AccountConfig, _ *telegram.UpdateState, _ func(context.Context, tg.UpdatesClass) error, onGap func(int64)) (Account, error) {
		gap = onGap
		return account, nil
	}
	filter := func(context.Context, string, *tg.Message, tg.UpdatesClass) (Target, bool, error) {
		return Target{}, true, nil
	}
	sink := func(context.Context, *Work, *tg.Message, telegram.MediaDownloader) error { return nil }
	c := New(s.writer, s.reader, t.TempDir(), factory, filter, Sink(sink), nil)
	if err := c.Start(ctx, ctx, []AccountConfig{{ID: "one"}}, 1, 1); err != nil {
		t.Fatal(err)
	}
	defer c.Stop(ctx)
	gap(42)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && account.repairs.Load() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	status, _ := c.Status(ctx)
	if account.repairs.Load() == 0 || status["state"] != "running" {
		t.Fatalf("repairs=%d status=%v", account.repairs.Load(), status)
	}
	var markers int
	if err := s.reader.QueryRow(`SELECT count(*) FROM tgdl_update_recovery WHERE channel_id=42`).Scan(&markers); err != nil || markers != 1 {
		t.Fatalf("durable marker=%d err=%v", markers, err)
	}
}
