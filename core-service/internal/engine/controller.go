package engine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

type Account interface {
	telegram.MediaDownloader
	Run(context.Context, func()) error
	Fingerprint() string
	RefreshMessage(context.Context, *tg.Message) (*telegram.RefreshedMessage, error)
}
type NativeForwardAccount interface {
	ForwardMessage(context.Context, telegram.ForwardMessageRequest) (int, error)
}
type historyRecoverable interface{ SupportsHistoryRecovery() bool }

// historyRepairer repairs recovery markers while the account keeps running.
type historyRepairer interface {
	RepairHistoryUntilDone(context.Context)
}

type jobsAccount interface {
	RunJobs(context.Context, func()) error
	StartObserving(context.Context) error
}

type Dialog struct {
	ID, Name, Username, Type string
	Archived                 bool
	Members                  *int
	AccountIDs               []string
	Access                   telegram.DialogAccess
	AccountAccess            map[string]telegram.DialogAccess
}

type dialogSource interface {
	Dialogs(context.Context, int, bool) ([]telegram.Dialog, error)
}
type AccountConfig struct {
	ID, Name string
	Telegram telegram.GotdConfig
}
type Factory func(AccountConfig, *telegram.UpdateState, func(context.Context, tg.UpdatesClass) error, func(int64)) (Account, error)
type Target struct{ ID, Name string }
type Filter func(context.Context, string, *tg.Message, tg.UpdatesClass) (Target, bool, error)
type Sink func(context.Context, *Work, *tg.Message, telegram.MediaDownloader) error
type ForwardSink func(context.Context, *Work, *tg.Message, telegram.MediaDownloader, func(context.Context, telegram.ForwardMessageRequest) error) error
type ForwardSinkAdapter struct{ ForwardSink }

// WorkSink ingests one claimed message. Sink and ForwardSinkAdapter both
// implement it, so a mistyped sink fails to compile instead of failing every
// download at runtime.
type WorkSink interface {
	Invoke(context.Context, *Work, *tg.Message, telegram.MediaDownloader, func(context.Context, telegram.ForwardMessageRequest) error) error
}

func (s Sink) Invoke(ctx context.Context, work *Work, message *tg.Message, transport telegram.MediaDownloader, _ func(context.Context, telegram.ForwardMessageRequest) error) error {
	return s(ctx, work, message, transport)
}

func (s ForwardSinkAdapter) Invoke(ctx context.Context, work *Work, message *tg.Message, transport telegram.MediaDownloader, forward func(context.Context, telegram.ForwardMessageRequest) error) error {
	return s.ForwardSink(ctx, work, message, transport, forward)
}

// UpdateObserver must persist its effects before returning. Any error prevents
// acknowledgement of the Telegram update, just like durable queue ingestion.
type UpdateObserver func(context.Context, string, tg.UpdateClass) error

var ErrEngineNotRunning = errors.New("Engine is not running. Start the monitor first.")

type Controller struct {
	writer, reader *sql.DB
	work           *WorkStore
	dataDir        string
	factory        Factory
	filter         Filter
	route          LiveRoute
	sink           WorkSink
	observer       UpdateObserver
	notify         func(string, error)
	opMu           sync.Mutex
	mu             sync.Mutex
	state          string
	lastError      error
	started        time.Time
	run            *running
	attemptLimit   func(int64) time.Duration
	bandwidth      bandwidthLimiter
	received       atomic.Int64 // media bytes received by all workers
	scaling        Scaling
	archiver       MessageArchiver
	jobObserver    JobObserver
	disk           diskGuard // free-space pause of new claims (#147)
}

// LiveRoute runs after filtering and before download enqueue. It must persist
// idempotently before returning; an error prevents Telegram update ack.
// Return skipDownload for forward-only routes.
type LiveRoute func(context.Context, string, Target, *tg.Message) (skipDownload bool, err error)

func (c *Controller) SetLiveRoute(route LiveRoute) {
	c.mu.Lock()
	c.route = route
	c.mu.Unlock()
}

// Scaling adapts how many workers download at once, as 2.x did: a long
// queue adds up to 3 workers per tick until Max, an idle queue shrinks back
// toward Min, and a Telegram FloodWait drops straight to Min. Max <= the
// configured worker count disables scaling.
type Scaling struct {
	Min, Max int
	Interval time.Duration
}

// SetScaling applies to the next Start.
func (c *Controller) SetScaling(s Scaling) {
	c.mu.Lock()
	c.scaling = s
	c.mu.Unlock()
}

// BytesReceived grows while any download is transferring; history
// backpressure uses it to tell slow large files from a stuck queue.
func (c *Controller) BytesReceived() int64 { return c.received.Load() }

func (c *Controller) DefaultAccountID() string {
	c.mu.Lock()
	run := c.run
	c.mu.Unlock()
	if run == nil || len(run.ids) == 0 {
		return ""
	}
	return run.ids[0]
}

type albumSource interface {
	AlbumMessages(context.Context, *tg.Message) ([]*tg.Message, error)
}

// AlbumMessages reads the whole album of a message through one account.
func (c *Controller) AlbumMessages(ctx context.Context, accountID string, message *tg.Message) ([]*tg.Message, error) {
	c.mu.Lock()
	run := c.run
	c.mu.Unlock()
	if run == nil {
		return nil, ErrEngineNotRunning
	}
	source, ok := run.accounts[accountID].(albumSource)
	if !ok {
		return nil, fmt.Errorf("account %s cannot read albums", accountID)
	}
	return source.AlbumMessages(ctx, message)
}

// AccountFloodWaitUntil reports the FloodWait gate for one account, if open
// runtime work is currently waiting for Telegram to reopen that account.
func (c *Controller) AccountFloodWaitUntil(accountID string) time.Time {
	c.mu.Lock()
	run := c.run
	c.mu.Unlock()
	if run == nil {
		return time.Time{}
	}
	if accountID == "" && len(run.ids) > 0 {
		accountID = run.ids[0]
	}
	gated, ok := run.accounts[accountID].(interface{ FloodWaitUntil() time.Time })
	if !ok {
		return time.Time{}
	}
	return gated.FloodWaitUntil()
}

// MessageArchiver sees every new or edited message (with or without media,
// service messages included) while the engine observes updates, before any
// media filter. It must be quick and must not fail the update: the message
// archive (#126) logs its own errors.
type MessageArchiver func(ctx context.Context, accountID string, message tg.MessageClass, updates tg.UpdatesClass)

func (c *Controller) SetMessageArchiver(archiver MessageArchiver) {
	c.mu.Lock()
	c.archiver = archiver
	c.mu.Unlock()
}

func (c *Controller) SetUpdateObserver(observer UpdateObserver) {
	c.mu.Lock()
	c.observer = observer
	c.mu.Unlock()
}

type running struct {
	promotionCancel context.CancelFunc // guarded by controller.opMu
	observing       atomic.Bool
	jobUsers        atomic.Int64
	dialogPhotos    map[string][]RecoveryDialog // guarded by mu
	ctx             context.Context
	cancel          context.CancelCauseFunc
	done            chan struct{}
	wake            chan struct{}
	accounts        map[string]Account
	ids             []string
	workers         int
	target          atomic.Int32 // workers allowed to claim work; <= workers
	maxAttempts     int
	mu              sync.Mutex
	active          map[int64]context.CancelFunc
	activeOrigin    map[int64]string
	progress        map[int64]*transferStats
}

func New(writer, reader *sql.DB, dataDir string, factory Factory, filter Filter, sink WorkSink, notify func(string, error)) *Controller {
	if factory == nil {
		factory = func(cfg AccountConfig, state *telegram.UpdateState, handler func(context.Context, tg.UpdatesClass) error, gap func(int64)) (Account, error) {
			return telegram.NewAccount(cfg.Telegram, state, handler, gap)
		}
	}
	return &Controller{writer: writer, reader: reader, work: NewWorkStore(writer, reader), dataDir: dataDir, factory: factory, filter: filter, sink: sink, notify: notify, state: "stopped", attemptLimit: attemptTimeout}
}
func (c *Controller) setState(state string, cause error) {
	c.mu.Lock()
	c.state = state
	c.lastError = cause
	manual := c.run != nil && !c.run.observing.Load()
	c.mu.Unlock()
	if c.notify != nil && !manual {
		c.notify(state, cause)
	}
}

func (c *Controller) Dialogs(ctx context.Context, limit int) ([]Dialog, error) {
	session, err := c.OpenDialogs(ctx)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	return session.List(limit)
}

// DialogSession keeps an account run alive while browsing, without enabling
// live downloads. Hard stops still cancel its RPCs, as for manual downloads.
type DialogSession struct {
	run    *running
	ctx    context.Context
	cancel context.CancelFunc
	stop   func() bool
	once   sync.Once
	// warnings lists the folders whose listing was cut short; the rest of
	// the result is still usable.
	warnings []string
}

// Warnings describes the parts of the last List call that are incomplete.
func (s *DialogSession) Warnings() []string { return s.warnings }

func (c *Controller) OpenDialogs(ctx context.Context) (*DialogSession, error) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	run := c.run
	if run == nil || c.state != "running" {
		return nil, ErrEngineNotRunning
	}
	if run.ctx != nil {
		if err := run.ctx.Err(); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	s := &DialogSession{run: run, ctx: ctx, cancel: cancel}
	if run.ctx != nil {
		s.stop = context.AfterFunc(run.ctx, cancel)
	}
	run.jobUsers.Add(1)
	return s, nil
}

func (s *DialogSession) Close() {
	s.once.Do(func() {
		if s.stop != nil {
			s.stop()
		}
		s.cancel()
		s.run.jobUsers.Add(-1)
	})
}

func (s *DialogSession) Err() error {
	if s.run.ctx != nil && s.run.ctx.Err() != nil {
		return s.run.ctx.Err()
	}
	return s.ctx.Err()
}

func (s *DialogSession) List(limit int) ([]Dialog, error) {
	ctx := s.ctx
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit != -1 && (limit <= 0 || limit > 1000) {
		limit = 500
	}
	s.warnings = nil
	accounts, accountIDs := s.run.accounts, s.run.ids
	if len(accounts) == 0 {
		return nil, errors.New("Telegram monitor is not running")
	}
	merged := map[string]Dialog{}
	order := make([]string, 0)
	accountSets := map[string]map[string]bool{}
	accessSets := map[string]map[string]telegram.DialogAccess{}
	var photoCandidates []RecoveryDialog
	for _, id := range accountIDs {
		account := accounts[id]
		source, ok := account.(dialogSource)
		if !ok {
			return nil, fmt.Errorf("account %s cannot list Telegram dialogs", id)
		}
		for _, archived := range []bool{false, true} {
			items, err := source.Dialogs(ctx, limit, archived)
			var incomplete *telegram.IncompleteDialogsError
			switch {
			case err == nil:
			case errors.As(err, &incomplete):
				// Telegram's pages could not be followed to the end; keep
				// the chats read so far instead of showing none.
				s.warnings = append(s.warnings, fmt.Sprintf("account %s dialogs (archived=%t) are incomplete after %d chats: %v", id, archived, len(items), err))
			case archived && ctx.Err() == nil:
				// The archive folder must not hide the main chat list.
				s.warnings = append(s.warnings, fmt.Sprintf("account %s archived dialogs skipped: %v", id, err))
				continue
			default:
				return nil, fmt.Errorf("list account %s dialogs (archived=%t): %w", id, archived, err)
			}
			for _, item := range items {
				photoCandidates = append(photoCandidates, RecoveryDialog{Dialog: item, AccountID: id})
				if accessSets[item.ID] == nil {
					accessSets[item.ID] = map[string]telegram.DialogAccess{}
				}
				if previous, exists := accessSets[item.ID][id]; !exists || (previous.State == "" || previous.State == "unknown") && item.Access.State != "" {
					accessSets[item.ID][id] = item.Access
				}
				current, found := merged[item.ID]
				if !found {
					merged[item.ID] = Dialog{ID: item.ID, Name: item.Name, Username: item.Username, Type: item.Type, Archived: item.Archived, Members: item.Members}
					order = append(order, item.ID)
				} else if current.Archived && !item.Archived {
					merged[item.ID] = Dialog{ID: item.ID, Name: item.Name, Username: item.Username, Type: item.Type, Archived: item.Archived, Members: item.Members}
				}
				if accountSets[item.ID] == nil {
					accountSets[item.ID] = map[string]bool{}
				}
				accountSets[item.ID][id] = true
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make([]Dialog, 0, len(order))
	for _, id := range order {
		item := merged[id]
		for accountID := range accountSets[id] {
			item.AccountIDs = append(item.AccountIDs, accountID)
		}
		sort.Strings(item.AccountIDs)
		item.AccountAccess = accessSets[id]
		for _, accountID := range item.AccountIDs {
			access := item.AccountAccess[accountID]
			if item.Access.State == "" || dialogAccessPriority(access.State) > dialogAccessPriority(item.Access.State) {
				item.Access = access
			}
		}
		out = append(out, item)
	}
	s.rememberDialogPhotos(photoCandidates)
	return out, nil
}

func (s *DialogSession) ForumTopics(ctx context.Context, groupID string) ([]telegram.ForumTopic, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var failures []error
	for index, id := range s.run.ids {
		account, ok := s.run.accounts[id].(interface {
			ForumTopics(context.Context, string) ([]telegram.ForumTopic, error)
		})
		if !ok {
			continue
		}
		topics, err := account.ForumTopics(ctx, groupID)
		if err == nil {
			return topics, nil
		}
		// Preserve each underlying cause for server diagnostics without
		// including account identifiers or the requested chat ID.
		failures = append(failures, fmt.Errorf("account position %d: %w", index+1, err))
	}
	if len(failures) == 0 {
		return nil, errors.New("no connected account supports forum topics")
	}
	return nil, fmt.Errorf("no connected account can read topics for this group: %w", errors.Join(failures...))
}

// CommentsChat finds, and with join also joins, the discussion group
// holding a channel's comments, using the first account that can read the
// channel.
func (s *DialogSession) CommentsChat(ctx context.Context, channelID string, join bool) (telegram.CommentsChat, error) {
	if err := ctx.Err(); err != nil {
		return telegram.CommentsChat{}, err
	}
	var failures []error
	for index, id := range s.run.ids {
		account, ok := s.run.accounts[id].(interface {
			CommentsChat(context.Context, string) (telegram.CommentsChat, error)
			JoinComments(context.Context, string) (telegram.CommentsChat, error)
		})
		if !ok {
			continue
		}
		var chat telegram.CommentsChat
		var err error
		if join {
			chat, err = account.JoinComments(ctx, channelID)
		} else {
			chat, err = account.CommentsChat(ctx, channelID)
		}
		if err == nil || errors.Is(err, telegram.ErrNoComments) {
			return chat, err
		}
		failures = append(failures, fmt.Errorf("account position %d: %w", index+1, err))
	}
	if len(failures) == 0 {
		return telegram.CommentsChat{}, errors.New("no connected account can read comments")
	}
	return telegram.CommentsChat{}, errors.Join(failures...)
}

func (s *DialogSession) ChatAccount(ctx context.Context, accountID string) (telegram.ChatOperator, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	account, ok := s.run.accounts[accountID].(telegram.ChatOperator)
	if !ok {
		return nil, errors.New("selected connected account does not support chat operations")
	}
	return account, nil
}

func dialogAccessPriority(state string) int {
	switch state {
	case "ok":
		return 3
	case "", "unknown":
		return 2
	default:
		return 1
	}
}

func (c *Controller) queueRun() (*running, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.run == nil || c.state != "running" {
		return nil, ErrEngineNotRunning
	}
	return c.run, nil
}

func (c *Controller) RequireRunning() error {
	_, err := c.queueRun()
	return err
}

func (c *Controller) wake(run *running) {
	select {
	case run.wake <- struct{}{}:
	default:
	}
}

func (c *Controller) PauseAll(ctx context.Context) error {
	run, err := c.queueRun()
	if err != nil {
		return err
	}
	if err = c.work.SetQueuePaused(ctx, true); err == nil {
		c.wake(run)
	}
	return err
}

func (c *Controller) ResumeAll(ctx context.Context) error {
	run, err := c.queueRun()
	if err != nil {
		return err
	}
	if err = c.work.SetQueuePaused(ctx, false); err == nil {
		c.wake(run)
	}
	return err
}

func (c *Controller) CancelAllQueued(ctx context.Context) (int, error) {
	run, err := c.queueRun()
	if err != nil {
		return 0, err
	}
	removed, err := c.work.CancelAllQueued(ctx)
	if err == nil {
		c.wake(run)
	}
	return removed, err
}

func (c *Controller) PauseJob(ctx context.Context, key string) (bool, error) {
	run, err := c.queueRun()
	if err != nil {
		return false, err
	}
	ok, err := c.work.PauseJob(ctx, key)
	if err == nil {
		c.wake(run)
	}
	return ok, err
}

func (c *Controller) ResumeJob(ctx context.Context, key string) (bool, error) {
	run, err := c.queueRun()
	if err != nil {
		return false, err
	}
	ok, err := c.work.ResumeJob(ctx, key)
	if err == nil {
		c.wake(run)
	}
	return ok, err
}

// CancelGroup cancels one chat's waiting and running downloads. It works
// while the engine is stopped too, since the queue is stored.
func (c *Controller) CancelGroup(ctx context.Context, groupID, reason string) (int, error) {
	removed, running, err := c.work.CancelGroup(ctx, groupID, reason)
	if err != nil {
		return removed, err
	}
	// A run that is starting or runs jobs only still has transfers going:
	// stop them whatever the engine state says.
	c.mu.Lock()
	run := c.run
	c.mu.Unlock()
	if run != nil {
		run.mu.Lock()
		for _, id := range running {
			if cancel := run.active[id]; cancel != nil {
				cancel()
			}
		}
		run.mu.Unlock()
		c.wake(run)
	}
	return removed, nil
}

func (c *Controller) CancelJob(ctx context.Context, key string) (bool, error) {
	run, err := c.queueRun()
	if err != nil {
		return false, err
	}
	ok, err := c.work.CancelJob(ctx, key)
	if err == nil {
		if ok {
			// Cancelling a processing row must stop the in-flight media
			// transport as well as marking the durable row skipped. The worker
			// will observe the cancelled context and leave no partial claim.
			var id int64
			if queryErr := c.reader.QueryRowContext(ctx, `SELECT id FROM tgdl_work WHERE group_id||'_'||message_id=? LIMIT 1`, key).Scan(&id); queryErr == nil {
				run.mu.Lock()
				cancel := run.active[id]
				run.mu.Unlock()
				if cancel != nil {
					cancel()
				}
			}
		}
		c.wake(run)
	}
	return ok, err
}

func (c *Controller) RetryJob(ctx context.Context, key string) (bool, error) {
	run, err := c.queueRun()
	if err != nil {
		return false, err
	}
	ok, err := c.work.RetryJob(ctx, key)
	if err == nil {
		c.wake(run)
	}
	return ok, err
}

func (c *Controller) RetryAll(ctx context.Context, skipGroups ...string) (int, error) {
	run, err := c.queueRun()
	if err != nil {
		return 0, err
	}
	count, err := c.work.RetryAll(ctx, skipGroups...)
	if err == nil {
		c.wake(run)
	}
	return count, err
}

func (c *Controller) DismissJob(ctx context.Context, key string) (bool, error) {
	run, err := c.queueRun()
	if err != nil {
		return false, err
	}
	ok, err := c.work.DismissJob(ctx, key)
	if err == nil {
		c.wake(run)
	}
	return ok, err
}

func (c *Controller) ClearFinished(ctx context.Context) error {
	return c.work.ClearFinished(ctx)
}
func (c *Controller) Start(request, parent context.Context, accounts []AccountConfig, workers, maxAttempts int) error {
	return c.start(request, parent, accounts, workers, maxAttempts, true)
}

func (c *Controller) StartJobs(request, parent context.Context, accounts []AccountConfig, workers, maxAttempts int) error {
	return c.start(request, parent, accounts, workers, maxAttempts, false)
}

func (c *Controller) start(request, parent context.Context, accounts []AccountConfig, workers, maxAttempts int, observing bool) error {
	c.opMu.Lock()
	locked := true
	defer func() {
		if locked {
			c.opMu.Unlock()
		}
	}()
	c.mu.Lock()
	old := c.run
	state := c.state
	c.mu.Unlock()
	if old != nil {
		select {
		case <-old.done:
		default:
			if state == "running" && old.ctx.Err() == nil {
				if !observing {
					return nil
				}
				if !old.observing.Swap(true) {
					c.setState("starting", nil)
					promotion, stop := context.WithTimeout(request, 30*time.Minute)
					old.promotionCancel = stop
					// Recovery may take time. Allow Stop to cancel it and keep the
					// existing connection alive for in-flight manual transfers.
					c.opMu.Unlock()
					locked = false
					stopRun := context.AfterFunc(old.ctx, stop)
					var promoteErr error
					for _, id := range old.ids {
						if account, ok := old.accounts[id].(jobsAccount); ok {
							if promoteErr = account.StartObserving(promotion); promoteErr != nil {
								promoteErr = fmt.Errorf("account %s observation: %w", id, promoteErr)
								break
							}
						}
					}
					stopRun()
					stop()
					c.opMu.Lock()
					locked = true
					old.promotionCancel = nil
					if promoteErr != nil {
						// StopObserving can cancel the promotion wait while keeping
						// explicit manual transfers on this authenticated connection.
						if old.ctx.Err() == nil && !old.observing.Load() && errors.Is(promoteErr, context.Canceled) {
							c.setState("running", nil)
							return promoteErr
						}
						old.cancel(promoteErr)
						c.opMu.Unlock()
						locked = false
						<-old.done
						return promoteErr
					}
					if old.ctx.Err() != nil {
						return context.Cause(old.ctx)
					}
					if !old.observing.Load() {
						c.setState("running", nil)
						return context.Canceled
					}
					c.mu.Lock()
					c.started = time.Now()
					c.mu.Unlock()
					c.setState("running", nil)
					c.wake(old)
					return nil
				}
			}
			return errors.New("Runtime already running")
		}
	}
	if len(accounts) == 0 {
		return errors.New("No Telegram accounts loaded. Add one in Settings → Accounts first.")
	}
	if workers < 1 || workers > 64 || maxAttempts < 1 || maxAttempts > 20 {
		return errors.New("invalid worker or retry count")
	}
	if c.filter == nil || c.sink == nil {
		return errors.New("engine ingestion is not configured")
	}
	release, err := acquireLock(filepath.Join(c.dataDir, ".tgdl-engine.lock"))
	if err != nil {
		return fmt.Errorf("another engine owns this data directory: %w", err)
	}
	ctx, cancel := context.WithCancelCause(parent)
	run := &running{ctx: ctx, cancel: cancel, done: make(chan struct{}), wake: make(chan struct{}, 1), accounts: make(map[string]Account), workers: workers, maxAttempts: maxAttempts, active: make(map[int64]context.CancelFunc), progress: make(map[int64]*transferStats)}
	run.observing.Store(observing)
	run.activeOrigin = map[int64]string{}
	failed := true
	defer func() {
		if failed {
			cancel(context.Canceled)
			release()
		}
	}()
	seen := map[string]bool{}
	recoveryPending := false
	for _, config := range accounts {
		if config.ID == "" || run.accounts[config.ID] != nil {
			return errors.New("duplicate or empty account ID")
		}
		config := config
		var gaps int
		if err := c.reader.QueryRowContext(request, `SELECT count(*) FROM tgdl_update_recovery WHERE account_id=?`, config.ID).Scan(&gaps); err != nil {
			return err
		}
		pendingRecovery := gaps > 0
		recoveryPending = recoveryPending || pendingRecovery
		state := &telegram.UpdateState{Writer: c.writer, Reader: c.reader, AccountID: config.ID, OnFailure: func(err error) { cancel(fmt.Errorf("account %s update persistence: %w", config.ID, err)) }}
		handler := func(ctx context.Context, u tg.UpdatesClass) error { return c.accept(ctx, run, config.ID, u) }
		var gapAccount atomic.Value // Account, set once the factory returns
		var repairing, again atomic.Bool
		gap := func(channelID int64) {
			gapCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			err := state.RecordRecovery(gapCtx, 0, channelID, 0)
			if err != nil {
				cancel(fmt.Errorf("account %s recovery marker: %w", config.ID, err))
				return
			}
			// The durable marker is written: repair this channel's missed
			// history in the background while every other chat keeps
			// downloading. Without that ability, stop and repair on restart.
			if repairer, ok := gapAccount.Load().(historyRepairer); ok {
				again.Store(true)
				if repairing.CompareAndSwap(false, true) {
					go func() {
						for again.Swap(false) && ctx.Err() == nil {
							repairer.RepairHistoryUntilDone(ctx)
						}
						repairing.Store(false)
						// A gap reported while finishing must not be stranded.
						if again.Load() && ctx.Err() == nil && repairing.CompareAndSwap(false, true) {
							go func() { defer repairing.Store(false); repairer.RepairHistoryUntilDone(ctx) }()
						}
					}()
				}
				return
			}
			recoveryErr := fmt.Errorf("account %s channel %d requires history recovery", config.ID, channelID)
			_ = state.Latch(gapCtx, recoveryErr)
			cancel(recoveryErr)
		}
		account, err := c.factory(config, state, handler, gap)
		if err != nil {
			return fmt.Errorf("account %s: %w", config.ID, err)
		}
		gapAccount.Store(account)
		if enabler, ok := account.(interface{ EnableBackgroundRepair() }); ok {
			if _, repairs := account.(historyRepairer); repairs {
				enabler.EnableBackgroundRepair()
			}
		}
		if pendingRecovery {
			recoverable, ok := account.(historyRecoverable)
			if !ok || !recoverable.SupportsHistoryRecovery() {
				return fmt.Errorf("account %s has pending Telegram history recovery", config.ID)
			}
		}
		fingerprint := account.Fingerprint()
		if fingerprint == "" || seen[fingerprint] {
			return errors.New("saved accounts contain a missing or duplicated authentication key")
		}
		seen[fingerprint] = true
		run.accounts[config.ID] = account
		run.ids = append(run.ids, config.ID)
	}
	if err = c.work.Recover(request); err != nil {
		return err
	}
	c.mu.Lock()
	c.run = run
	c.started = time.Time{}
	c.mu.Unlock()
	c.setState("starting", nil)
	ready := make(chan struct{}, len(accounts))
	var wg sync.WaitGroup
	wg.Add(len(accounts))
	for _, id := range run.ids {
		id := id
		go func() {
			defer wg.Done()
			var once sync.Once
			startAccount := run.accounts[id].Run
			if !observing {
				if account, ok := run.accounts[id].(jobsAccount); ok {
					startAccount = account.RunJobs
				}
			}
			err := startAccount(ctx, func() { once.Do(func() { ready <- struct{}{} }) })
			if ctx.Err() == nil {
				if err == nil {
					err = errors.New("Telegram connection ended")
				}
				cancel(fmt.Errorf("account %s: %w", id, err))
			}
		}()
	}
	// One coordinator owns the worker WaitGroup additions and lifetime. Start
	// never races Wait against Add, and the lock remains held until every user
	// of the account/database has left.
	startWorkers := make(chan bool, 1)
	c.mu.Lock()
	scaling := c.scaling
	c.mu.Unlock()
	run.target.Store(int32(workers))
	if scaling.Max > workers {
		scaling.Min = max(1, min(scaling.Min, workers))
		scaling.Max = min(scaling.Max, 64)
		run.workers = scaling.Max
	}
	go func() {
		if <-startWorkers {
			wg.Add(run.workers)
			for i := 0; i < run.workers; i++ {
				go func() { defer wg.Done(); c.worker(run, i) }()
			}
			if run.workers > workers {
				wg.Add(1)
				go func() { defer wg.Done(); c.scale(run, scaling) }()
			}
		}
		wg.Wait()
		release()
		cause := context.Cause(ctx)
		if cause != nil && !errors.Is(cause, context.Canceled) {
			c.setState("error", cause)
		} else {
			c.setState("stopped", nil)
		}
		c.mu.Lock()
		c.started = time.Time{}
		c.mu.Unlock()
		close(run.done)
	}()
	failed = false
	// Publish the run before waiting on the network so Stop can cancel startup.
	c.opMu.Unlock()
	locked = false
	startupBudget := 30 * time.Second
	if recoveryPending && observing {
		// History repair can legitimately fetch many bounded pages. A normal
		// login startup deadline would cancel it repeatedly before it can
		// advance the durable cursor.
		startupBudget = 30 * time.Minute
	}
	startup := time.NewTimer(startupBudget)
	defer startup.Stop()
	for range accounts {
		select {
		case <-ready:
		case <-ctx.Done():
			startWorkers <- false
			<-run.done
			return context.Cause(ctx)
		case <-request.Done():
			cancel(request.Err())
			startWorkers <- false
			<-run.done
			return request.Err()
		case <-startup.C:
			err = errors.New("Telegram startup timed out")
			cancel(err)
			startWorkers <- false
			<-run.done
			return err
		}
	}
	c.opMu.Lock()
	locked = true
	if ctx.Err() != nil {
		startWorkers <- false
		<-run.done
		return context.Cause(ctx)
	}
	c.mu.Lock()
	c.started = time.Now()
	c.mu.Unlock()
	c.setState("running", nil)
	startWorkers <- true
	return nil
}
func (c *Controller) Stop(ctx context.Context) error {
	c.opMu.Lock()
	c.mu.Lock()
	run := c.run
	c.mu.Unlock()
	if run == nil {
		c.opMu.Unlock()
		return nil
	}
	select {
	case <-run.done:
		c.opMu.Unlock()
		return nil
	default:
	}
	c.setState("stopping", nil)
	run.cancel(context.Canceled)
	c.opMu.Unlock()
	select {
	case <-run.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (c *Controller) Status(ctx context.Context) (map[string]any, error) {
	c.mu.Lock()
	state, cause, started, run := c.state, c.lastError, c.started, c.run
	c.mu.Unlock()
	if run != nil && !run.observing.Load() {
		state, cause, started = "stopped", nil, time.Time{}
	}
	var errorValue any
	if cause != nil {
		errorValue = cause.Error()
	}
	var startedAt any
	var uptime int64
	if !started.IsZero() {
		startedAt = started.UnixMilli()
		uptime = time.Since(started).Milliseconds()
	}
	workers, accounts := 0, 0
	if run != nil && (state == "running" || state == "starting" || state == "stopping") {
		workers = int(run.target.Load())
		accounts = len(run.accounts)
	}
	counts, err := c.work.Counts(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{"state": state, "error": errorValue, "startedAt": startedAt, "uptimeMs": uptime, "workers": workers, "accounts": accounts, "queue": counts["pending"], "active": counts["processing"], "stats": nil}, nil
}

// Gauges are the downloader figures /metrics exports, as 2.x reported
// them: accounts and workers of the engine run in progress (monitoring or a
// backfill-only run), transfers in flight right now, and queued work.
type Gauges struct {
	Accounts, Workers, Active, Queue int
}

func (c *Controller) Gauges(ctx context.Context) (Gauges, error) {
	c.mu.Lock()
	run := c.run
	c.mu.Unlock()
	var g Gauges
	if run != nil {
		select {
		case <-run.done:
		default:
			g.Accounts = len(run.accounts)
			g.Workers = int(run.target.Load())
			run.mu.Lock()
			g.Active = len(run.active)
			run.mu.Unlock()
		}
	}
	counts, err := c.work.Counts(ctx)
	if err != nil {
		return Gauges{}, err
	}
	g.Queue = counts["pending"]
	return g, nil
}

func (c *Controller) accept(ctx context.Context, run *running, accountID string, u tg.UpdatesClass) error {
	observe := run.observing.Load() || telegram.IsHistoryRecovery(ctx)
	c.mu.Lock()
	observer := c.observer
	archiver := c.archiver
	c.mu.Unlock()
	var list []tg.UpdateClass
	switch update := u.(type) {
	case *tg.Updates:
		list = update.Updates
	case *tg.UpdatesCombined:
		list = update.Updates
	case *tg.UpdateShort:
		list = []tg.UpdateClass{update.Update}
	default:
		return nil
	}
	for _, update := range list {
		switch update.(type) {
		case *tg.UpdateDeleteMessages, *tg.UpdateDeleteChannelMessages:
			// Source deletes still protect retained rescue files while an
			// account is connected only for manual/history jobs.
			if observer != nil {
				if err := observer(ctx, accountID, update); err != nil {
					return err
				}
			}
			continue
		}
		if !observe {
			continue
		}
		var raw tg.MessageClass
		var pts int
		switch update := update.(type) {
		case *tg.UpdateNewMessage:
			raw = update.Message
			pts = update.Pts
		case *tg.UpdateNewChannelMessage:
			raw = update.Message
			pts = update.Pts
		case *tg.UpdateEditMessage:
			raw = update.Message
			pts = update.Pts
		case *tg.UpdateEditChannelMessage:
			raw = update.Message
			pts = update.Pts
		default:
			continue
		}
		if archiver != nil {
			archiver(ctx, accountID, raw, u)
		}
		message, ok := raw.(*tg.Message)
		if !ok {
			continue
		}
		if _, err := telegram.MessageAttachment(message); errors.Is(err, telegram.ErrNoMedia) {
			continue
		} else if err != nil {
			return err
		}
		target, allowed, err := c.filter(ctx, accountID, message, u)
		if err != nil {
			return err
		}
		if !allowed {
			continue
		}
		if !telegram.IsHistoryRecovery(ctx) {
			c.mu.Lock()
			route := c.route
			c.mu.Unlock()
			if route != nil {
				skipDownload, err := route(ctx, accountID, target, message)
				if err != nil {
					return err
				}
				if skipDownload {
					continue
				}
			}
		}
		id, changed, err := c.work.Enqueue(ctx, accountID, target, message, pts)
		if err != nil {
			return err
		}
		if changed {
			run.mu.Lock()
			if cancel := run.active[id]; cancel != nil {
				cancel()
			}
			run.mu.Unlock()
			select {
			case run.wake <- struct{}{}:
			default:
			}
		}
	}
	return nil
}
func (c *Controller) worker(run *running, index int) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for run.ctx.Err() == nil {
		if index >= int(run.target.Load()) {
			// Parked by the scaler: claim nothing until the target grows.
			select {
			case <-run.ctx.Done():
				return
			case <-tick.C:
			}
			continue
		}
		if !c.disk.allow() {
			// Low disk space: leave the jobs pending; the guard re-measures
			// and resumes on its own (#147).
			select {
			case <-run.ctx.Done():
				return
			case <-run.wake:
			case <-tick.C:
			}
			continue
		}
		work, err := c.work.Claim(run.ctx, run.unthrottled(), time.Now(), !run.observing.Load())
		if err != nil {
			if run.ctx.Err() == nil {
				run.cancel(fmt.Errorf("claim work: %w", err))
			}
			return
		}
		if work == nil {
			select {
			case <-run.ctx.Done():
				return
			case <-run.wake:
			case <-tick.C:
			}
			continue
		}
		ctx, cancel := context.WithCancel(run.ctx)
		ctx = WithOrigin(ctx, work.Origin)
		progress := &transferStats{started: time.Now(), key: queueKey(work.GroupID, work.MessageID), size: work.FileSize}
		run.mu.Lock()
		run.active[work.ID] = cancel
		run.activeOrigin[work.ID] = work.Origin
		if work.Origin == "live" && !run.observing.Load() {
			cancel()
		}
		run.progress[work.ID] = progress
		run.mu.Unlock()
		c.emitJob("download_start", workPayload(work))
		current, err := c.work.IsCurrent(ctx, work)
		if err == nil && !current {
			cancel()
			err = context.Canceled
		}
		var message *tg.Message
		if err == nil {
			message, err = work.Message()
		}
		budget := newAttemptBudget(ctx, c.attemptLimit(work.FileSize))
		attemptCtx := budget.ctx
		if err == nil && (work.ForceRefresh || work.Attempts > 1 || time.Since(time.UnixMilli(work.CreatedAt)) > time.Minute) {
			var fresh *telegram.RefreshedMessage
			if work.Origin == "stories" {
				if source, ok := run.accounts[work.AccountID].(storySource); ok {
					fresh, err = source.RefreshStory(attemptCtx, message)
				} else {
					err = errors.New("account cannot refresh stories")
				}
			} else {
				fresh, err = run.accounts[work.AccountID].RefreshMessage(attemptCtx, message)
			}
			if err == nil && (fresh == nil || fresh.Message == nil) {
				err = errors.New("Telegram refresh returned no message")
			}
			if err == nil && work.Origin == "stories" {
				oldMedia, e := telegram.MessageAttachment(message)
				newMedia, ne := telegram.MessageAttachment(fresh.Message)
				if e != nil || ne != nil || newMedia.GroupID != oldMedia.GroupID || newMedia.MessageID != oldMedia.MessageID {
					err = errors.New("Telegram refresh returned another story")
				}
			}
			if err == nil {
				message = fresh.Message
				_, allowed, filterErr := c.filter(attemptCtx, work.AccountID, message, fresh.Entities)
				if filterErr != nil {
					err = filterErr
				} else if !allowed {
					err = errFiltered
				}
			}
			if err == nil {
				current, err = c.work.Refresh(attemptCtx, work, message)
				if err == nil && !current {
					cancel()
					err = context.Canceled
				}
			}
		}
		if err == nil {
			transport := trackedTransport{MediaDownloader: run.accounts[work.AccountID], stats: progress, total: &c.received, bandwidth: &c.bandwidth, budget: budget}
			account := run.accounts[work.AccountID]
			forward := func(ctx context.Context, req telegram.ForwardMessageRequest) error {
				sender, ok := account.(NativeForwardAccount)
				if !ok {
					return errors.New("account cannot forward messages")
				}
				_, err := sender.ForwardMessage(ctx, req)
				return err
			}
			err = c.sink.Invoke(attemptCtx, work, message, transport, forward)
		}
		if err != nil && attemptCtx.Err() != nil {
			err = context.Cause(attemptCtx)
		}
		budget.stop()
		wasCancelled := ctx.Err() != nil
		cancel()
		run.mu.Lock()
		delete(run.active, work.ID)
		delete(run.activeOrigin, work.ID)
		delete(run.progress, work.ID)
		run.mu.Unlock()
		retry := time.Time{}
		refunded := false
		if d, ok := tgerr.AsFloodWait(err); ok && !wasCancelled {
			// Telegram asked this account to wait: reschedule after the wait
			// without spending one of the item's retry attempts.
			retry, refunded = time.Now().Add(d+time.Second), true
		} else if err != nil && !wasCancelled && IsDiskFull(err) {
			// The disk is full, not the job broken: put it back in the
			// queue with its attempt refunded and pause new claims until
			// there is room again (#147).
			c.disk.markFull(work.FileSize)
			refunded = true
		} else if err != nil && !errors.Is(err, errFiltered) && !wasCancelled && work.Attempts < run.maxAttempts {
			retry = time.Now().Add(time.Second * time.Duration(1<<min(work.Attempts-1, 8)))
		}
		finishCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		finishErr := c.work.Finish(finishCtx, work, err, wasCancelled || refunded, retry)
		stop()
		if finishErr != nil {
			run.cancel(fmt.Errorf("finish work: %w", finishErr))
			return
		}
		c.emitFinished(work, err, wasCancelled || refunded || !retry.IsZero())
	}
}

// Bound library-internal RPC timeout retries while allowing large files on
// slow links. An attempt deadline consumes a retry; engine cancellation does not.
func attemptTimeout(size int64) time.Duration {
	seconds := min(max(size, 0)/(16*1024), int64((24*time.Hour)/time.Second))
	return min(2*time.Minute+time.Duration(seconds)*time.Second, 24*time.Hour)
}

// unthrottled lists the run's accounts that Telegram is not currently
// flood-limiting, so workers leave a waiting account's queue alone.
func (r *running) unthrottled() []string {
	ids := make([]string, 0, len(r.ids))
	for _, id := range r.ids {
		if gated, ok := r.accounts[id].(interface{ FloodWaitUntil() time.Time }); ok && !gated.FloodWaitUntil().IsZero() {
			continue
		}
		ids = append(ids, id)
	}
	return ids
}

func (c *Controller) scale(run *running, s Scaling) {
	interval := s.Interval
	if interval <= 0 {
		interval = 5 * time.Second
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-run.ctx.Done():
			return
		case <-tick.C:
		}
		target := int(run.target.Load())
		if len(run.unthrottled()) < len(run.ids) {
			run.target.Store(int32(s.Min))
			continue
		}
		var pending int
		if err := c.reader.QueryRowContext(run.ctx, `SELECT count(*) FROM tgdl_work WHERE status='pending' AND paused=0`).Scan(&pending); err != nil {
			continue
		}
		run.mu.Lock()
		active := len(run.active)
		run.mu.Unlock()
		switch {
		case pending > target*2 && target < s.Max:
			run.target.Store(int32(min(s.Max, target+3)))
			c.wake(run)
		case pending == 0 && active < s.Min && target > s.Min:
			run.target.Store(int32(max(s.Min, active+1)))
		}
	}
}
