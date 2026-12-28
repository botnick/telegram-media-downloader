// Package app composes the production Go HTTP application.
package app

import (
	"context"
	"crypto/sha1" // #nosec G505 -- HTTP cache validators, not authentication.
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/accounts"
	"github.com/botnick/telegram-media-downloader/core-service/internal/auth"
	"github.com/botnick/telegram-media-downloader/core-service/internal/backup"
	"github.com/botnick/telegram-media-downloader/core-service/internal/cluster"
	"github.com/botnick/telegram-media-downloader/core-service/internal/dbread"
	"github.com/botnick/telegram-media-downloader/core-service/internal/download"
	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/jobs"
	"github.com/botnick/telegram-media-downloader/core-service/internal/store"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
	"github.com/gorilla/websocket"
	"golang.org/x/sync/singleflight"
)

type Config struct {
	HTTP                   HTTPOptions
	AccountFactory         engine.Factory
	AccountLoginFactory    telegram.LoginFactory
	DataDir                string
	DownloadsDir           string // empty: <DataDir>/downloads
	Port                   int
	Static                 fs.FS
	CookieName             string
	SessionTTL             time.Duration
	SecureCookies          bool
	Output                 io.Writer
	RequireMonitorForwards bool
	// Restart asks the process supervisor (Docker, systemd, PM2) for a fresh
	// start; nil when the host cannot restart the server.
	Restart func()
	// manualForwards leaves the background forward workers off so a test
	// can drive the forward queue itself (test-only; unexported).
	manualForwards bool
}
type App struct {
	historyNotifyPending atomic.Bool
	unseenNotifyPending  atomic.Bool // unseen badges (#148)
	restart              func()
	bootID               string
	fullBackups          fullBackupDownloads
	imports              importState
	albums               albumCaptions
	relink               relinkState
	archiveJobs          archiveJobState
	archiveRules         *archiveKeeper
	archiveRulesMu       sync.Mutex // one change of the rules at a time
	topicNames           topicNameCache
	topicListerOverride  topicLister
	topicCreatorOverride topicCreator
	topicMirrorMu        sync.Mutex
	httpOptions          HTTPOptions
	proxyPolicy          proxyPolicy
	webPolicy            webPolicyCache
	apiRL                *rateLimiter
	monitor              *engine.Controller
	gateForwards         bool
	manualForwards       bool
	forwarder            forwardSender
	forwardActivityMu    sync.Mutex
	manualForwardMu      sync.Mutex
	activeForwards       map[string]int
	forwards             chan struct{}
	accounts             *accounts.Repository
	accountWizard        *accounts.Wizard
	monitorOp            sync.Mutex
	dialogVersion        uint64             // monitorOp guards confirmed remote removals vs older listings
	dialogListing        singleflight.Group // shares concurrent Telegram listings; never caches settled results
	remoteBlocks         singleflight.Group
	historyMu            sync.Mutex
	historyJobs          map[string]*historyJob
	historyCancel        map[string]context.CancelFunc
	historyDrain         bool // historyMu guards the global Engine pause gate.
	ctx                  context.Context
	cancel               context.CancelFunc
	bootWG               sync.WaitGroup
	ambientWG            sync.WaitGroup
	rescueWake           chan struct{}
	rescueMu             sync.Mutex
	releaseOwnership     func()
	closeOnce            sync.Once
	closeErr             error

	backups              *backup.Manager
	fullOperationMu      sync.Mutex
	fullOperationRunning bool
	fullOperationStatus  map[string]any
	fullRestorePassword  []byte
	db                   *store.DB
	library              *download.Library
	sessions             *auth.SessionStore
	webSockets           webSocketRegistry
	hub                  *ws.Hub
	read                 *dbread.Handler
	config               auth.ConfigStore
	jobs                 *jobs.Tracker
	dataDir              string
	cluster              cluster.Store
	clusterHTTP          *cluster.Client
	clusterMu            sync.Mutex
	clusterWG            sync.WaitGroup
	clusterClosed        bool
	clusterSyncMu        sync.Mutex
	clusterWake          chan struct{}
	clusterCaughtUp      chan struct{} // closed once the peers' lists were read after the start
	clusterSince         time.Time     // when that began
	clusterSockets       *clusterSockets
	clusterSweep         clusterSweepState
	loginRL              *rateLimiter
	loginGlobalRL        *rateLimiter
	codeRL               *rateLimiter
	twoStepRL            *rateLimiter
	playable             playableCopies
	exports              exportState
	musicProbe           chan struct{} // room for one reader of tags
	tokens               tokenStore
	twoStepPending       *pendingTwoStep // guarded by configMu
	passkeys             passkeyTries
	handler              http.Handler
	personRoutes         http.Handler // for people who see chosen chats only
	configMu             sync.Mutex
	dedupMu              sync.Mutex
	dedupWG              sync.WaitGroup
	dedupClosed          bool
	mediaMu              sync.RWMutex
	purgeMu              sync.Mutex
	purgeEpoch           uint64 // guarded by purgeMu; invalidates unresolved URL requests
	purgeWG              sync.WaitGroup
	purgeClosed          bool
	purgeResume          bool
	recoveryWriting      bool
	recoveryMu           sync.Mutex
	recoveryStatus       map[string]any
	purges               map[string]purgeRecord
	maintenanceJobMu     sync.Mutex
	maintenanceJobWG     sync.WaitGroup
	maintenanceActive    atomic.Int64 // background jobs running now (keeps the computer awake, #135)
	power                powerKeeper
	maintenanceClosed    bool
	dedupLastScan        map[string]any
	similar              similarScan
	view                 telegramView
	plays                telegramPlays
	dedupScanStatus      map[string]any
	dedupScanCancel      context.CancelFunc
	dedupDeleteStatus    map[string]any
	downloadsDir         string
	restartMu            sync.Mutex
	restartPending       bool
	restartAttempt       int
	monitorRunningSince  time.Time
	updateMu             sync.Mutex
	updateStatus         map[string]any
	leaveBatchMu         sync.Mutex
	leaveBatchStatus     map[string]any
	faststartMu          sync.Mutex
	faststartStatus      map[string]any
	faststartLastRun     map[string]any
	thumbMu              sync.Mutex
	thumbMisses          thumbMissCache
	thumbBuildStatus     map[string]any
	thumbBuildLastRun    map[string]any
	thumbRebuildStatus   map[string]any
	thumbBuildCancel     context.CancelFunc
	seekbar              *seekbarState
	maintenanceMu        sync.Mutex
	telegramMaintenance  map[string]map[string]any
	storiesOp            sync.Mutex
	dbIntegrityStatus    map[string]any
	filesVerifyStatus    map[string]any
	filesVerifyLastRun   map[string]any
	filesSweeping        atomic.Bool // one integrity pass at a time, manual or periodic
	diskRotatorMu        sync.Mutex  // one rotation pass at a time
	diskRotatorWake      chan struct{}
	trashWake            chan struct{}
	diskRotatorStatus    map[string]any // guarded by maintenanceMu
	reindexStatus        map[string]any
	reindexLastRun       map[string]any
	vacuumStatus         map[string]any
	setupRL              *rateLimiter
	secureCookies        bool
	output               io.Writer
	console              io.Writer // output without the log page: for what only the owner of the server may read
	log                  *serverLog
	forwardDeletes       sync.Mutex
	resetMu              sync.Mutex
	resetTokens          map[string]time.Time
	chatRecheckMu        sync.Mutex
	chatRecheck          chatRecheckState
	chatRecheckWG        sync.WaitGroup
	chatRecheckClosed    bool
	groupRefreshMu       sync.Mutex
	groupRefreshInfo     groupRefreshState
	groupRefreshPhotos   groupRefreshState
	groupRefreshWG       sync.WaitGroup
	groupRefreshClosed   bool
	dialogPhotos         dialogPhotoCache
	nsfw                 *nsfwRuntime
	faces                *facesService
	alerts               *alertService
	hooks                *hookService
	unsent               *unsentService
	automations          *automationService
	assistant            *assistantService
	memories             memoriesStore
	speech               *speechService
	pictureText          *pictureTextService
	pictureSearch        *pictureSearchService
}

var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true
		}
		u, err := url.Parse(origin)
		return err == nil && u.Host == r.Host
	},
}

func New(ctx context.Context, cfg Config) (*App, error) {
	proxy, err := parseProxyPolicy(cfg.HTTP.TrustProxy)
	if err != nil {
		return nil, err
	}
	level := 6
	if cfg.HTTP.CompressionLevel != nil {
		level = *cfg.HTTP.CompressionLevel
	}
	if level < 0 || level > 9 {
		return nil, errors.New("COMPRESSION_LEVEL must be 0-9")
	}
	release, err := engine.AcquireServerOwnership(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	// A restore verified in the dashboard is swapped in here, before the
	// database opens. It never fails startup.
	backup.ApplyPendingRestore(cfg.DataDir, func(format string, args ...any) {
		if cfg.Output != nil {
			fmt.Fprintf(cfg.Output, format+"\n", args...)
		}
	})
	backup.CleanupRestoreUploads(cfg.DataDir)
	db, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		release()
		return nil, err
	}
	cookie := cfg.CookieName
	if cookie == "" {
		cookie = "tg_dl_session"
	}
	ttl := cfg.SessionTTL
	if ttl <= 0 {
		ttl = 7 * 24 * time.Hour
	}
	read := dbread.NewHandler(filepath.Join(cfg.DataDir, "db.sqlite"), nil)
	a := &App{db: db, sessions: auth.NewSessionStore(db.Writer, cookie, ttl), hub: ws.NewHub(64), read: read, config: auth.ConfigStore{DB: db.Writer}, jobs: jobs.NewTracker(), dataDir: cfg.DataDir, loginRL: newRateLimiter(10, 15*time.Minute), loginGlobalRL: newRateLimiter(100, 15*time.Minute), codeRL: newRateLimiter(20, 15*time.Minute), twoStepRL: newRateLimiter(30, 15*time.Minute), musicProbe: make(chan struct{}, 1), setupRL: newRateLimiter(20, 15*time.Minute), secureCookies: cfg.SecureCookies, output: cfg.Output, resetTokens: make(map[string]time.Time), dedupLastScan: map[string]any{}, dedupScanStatus: dedupIdleStatus("dedupScan"), dedupDeleteStatus: dedupIdleStatus("dedupDelete"), leaveBatchStatus: dedupIdleStatus("chatLeaveBatch"), updateStatus: dedupIdleStatus("autoUpdate"), faststartStatus: faststartIdleStatus(), faststartLastRun: map[string]any{}, thumbBuildStatus: thumbsIdleStatus("thumbsBuild"), thumbRebuildStatus: thumbsIdleStatus("thumbsRebuild"), dbIntegrityStatus: maintenanceIdleStatus("dbIntegrity"), filesVerifyStatus: maintenanceIdleStatus("filesVerify"), reindexStatus: maintenanceIdleStatus("reindex"), vacuumStatus: maintenanceIdleStatus("dbVacuum"), nsfw: newNSFWRuntime()}
	if cfg.Output != nil {
		a.console = cfg.Output
		a.log = &serverLog{out: cfg.Output, tell: func(l logLine) {
			a.hub.Broadcast(ws.Event{Type: "log", Flat: true, Payload: map[string]any{"ts": l.TS, "source": l.Source, "level": l.Level, "msg": l.Msg}, Roles: []string{"admin"}})
		}}
		a.output = a.log
	}
	a.gateForwards = cfg.RequireMonitorForwards
	a.restart = cfg.Restart
	// bootID tells the dashboard that a restart has finished.
	if id, idErr := randomID(); idErr == nil {
		a.bootID = id
	}
	a.manualForwards = cfg.manualForwards
	a.httpOptions, a.proxyPolicy, a.apiRL = cfg.HTTP, proxy, newRateLimiter(10000, time.Minute)
	a.seekbar = newSeekbarState()
	a.faces = newFacesService(a)
	a.hooks = newHookService(a)
	if err := a.hooks.load(ctx); err != nil && a.output != nil {
		fmt.Fprintf(a.output, "Webhooks: %v\n", err)
	}
	a.alerts = newAlertService(a)
	a.unsent = newUnsentService(a)
	a.automations = newAutomationService(a)
	a.assistant = newAssistantService(a)
	a.archiveRules = newArchiveKeeper(a)
	a.speech = newSpeechService(a)
	a.pictureText = newPictureTextService(a)
	a.pictureSearch = newPictureSearchService(a)
	a.downloadsDir = cfg.DownloadsDir
	if a.downloadsDir == "" {
		a.downloadsDir = filepath.Join(cfg.DataDir, "downloads")
	}
	a.ctx, a.cancel = context.WithCancel(ctx)
	a.releaseOwnership = release
	a.cluster = cluster.Store{Writer: db.Writer, Reader: db.Reader}
	if err = a.cluster.Initialize(ctx); err != nil {
		a.Close()
		return nil, err
	}
	a.clusterHTTP = cluster.NewClient(a.cluster)
	a.accounts = accounts.NewRepository(db.Writer, db.Reader, cfg.DataDir, &a.configMu)
	if err = a.accounts.Recover(ctx); err != nil {
		a.Close()
		return nil, err
	}
	a.accountWizard = accounts.NewWizard(a.ctx, accounts.WizardConfig{DataDir: cfg.DataDir, Factory: cfg.AccountLoginFactory, Publish: a.publishAccount})
	a.ensureWatchtowerToken()
	if err := a.finalisePendingUpdates(ctx); err != nil && cfg.Output != nil {
		fmt.Fprintf(cfg.Output, "Update history check failed: %v\n", err)
	}
	a.library, err = download.NewLibraryIn(db.Writer, db.Reader, cfg.DataDir, a.downloadsDir, 64)
	if err != nil {
		a.Close()
		return nil, err
	}
	if err = a.library.Recover(ctx); err != nil {
		a.Close()
		return nil, fmt.Errorf("recover media ingestion: %w", err)
	}
	if err := a.drainFileCleanup(ctx); err != nil && cfg.Output != nil {
		fmt.Fprintf(cfg.Output, "Media cleanup remains pending: %v\n", err)
	}
	a.monitor = engine.New(db.Writer, db.Reader, cfg.DataDir, cfg.AccountFactory, a.monitorFilter, engine.ForwardSinkAdapter{ForwardSink: engine.ForwardSink(a.ingestWorkWithForward)}, a.monitorEvent)
	a.albums.fetch = a.monitor.AlbumMessages
	a.monitor.SetLiveRoute(a.routeLiveScan)
	a.monitor.SetUpdateObserver(a.observeRescueUpdate)
	a.monitor.SetMessageArchiver(a.archiveLiveMessage)
	a.monitor.SetJobObserver(a.relayJobEvent)
	a.forwarder, a.forwards = a.monitor, make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "service": "tgdl-server"})
	})
	mux.HandleFunc("GET /api/auth_check", a.handleAuthCheck)
	// The global limiter caps wrong passwords even if client addresses are
	// forged or rotated; the per-client limiter still stops one noisy caller.
	// Password reset keeps only the per-client limit (its token is random), so
	// an admin can still recover while someone is guessing.
	mux.Handle("POST /api/login", a.loginRL.middleware(a.loginGlobalRL.failedLoginMiddleware(http.HandlerFunc(a.handleLogin))))
	mux.HandleFunc("POST /api/logout", a.handleLogout)
	mux.Handle("POST /api/auth/setup", a.setupRL.middleware(http.HandlerFunc(a.handleSetup)))
	mux.Handle("POST /api/auth/change-password", a.loginRL.middleware(a.requireAdmin(http.HandlerFunc(a.handleChangePassword))))
	mux.Handle("GET /api/auth/two-step", a.requireAdmin(http.HandlerFunc(a.handleTwoStep)))
	mux.Handle("POST /api/auth/two-step/start", a.twoStepRL.middleware(a.requireAdmin(http.HandlerFunc(a.handleTwoStepStart))))
	mux.Handle("POST /api/auth/two-step/confirm", a.twoStepRL.middleware(a.requireAdmin(http.HandlerFunc(a.handleTwoStepConfirm))))
	mux.Handle("POST /api/auth/two-step/recovery-codes", a.twoStepRL.middleware(a.requireAdmin(http.HandlerFunc(a.handleTwoStepRecovery))))
	mux.Handle("POST /api/auth/two-step/off", a.twoStepRL.middleware(a.requireAdmin(http.HandlerFunc(a.handleTwoStepOff))))
	mux.Handle("POST /api/auth/guest-password", a.requireAdmin(http.HandlerFunc(a.handleGuestPassword)))
	mux.Handle("POST /api/auth/reset/request", a.loginRL.middleware(http.HandlerFunc(a.handleResetRequest)))
	mux.Handle("POST /api/auth/reset/confirm", a.loginRL.middleware(http.HandlerFunc(a.handleResetConfirm)))
	mux.Handle("POST /api/downloads/pin", a.requireAdmin(http.HandlerFunc(a.handleBatchPin)))
	mux.Handle("POST /api/downloads/{id}/pin", a.requireAdmin(http.HandlerFunc(a.handlePin)))
	mux.Handle("POST /api/forward-queue", a.requireAdmin(http.HandlerFunc(a.handleManualForwardEnqueue)))
	mux.Handle("POST /api/forward-queue/backfill", a.requireAdmin(http.HandlerFunc(a.handleForwardBackfill)))
	mux.Handle("POST /api/forward-queue/pause", a.requireAdmin(http.HandlerFunc(a.handleForwardQueuePause)))
	mux.Handle("POST /api/forward-queue/resume", a.requireAdmin(http.HandlerFunc(a.handleForwardQueueResume)))
	mux.Handle("POST /api/forward-queue/retry-all", a.requireAdmin(http.HandlerFunc(a.handleForwardQueueRetryAll)))
	mux.Handle("POST /api/forward-queue/{id}/retry", a.requireAdmin(http.HandlerFunc(a.handleForwardQueueRetry)))
	mux.Handle("POST /api/forward-queue/{id}/reconcile", a.requireAdmin(http.HandlerFunc(a.handleForwardQueueReconcile)))
	mux.Handle("PUT /api/forwarding/default-protection", a.requireAdmin(http.HandlerFunc(a.handleGlobalForwardProtection)))
	mux.Handle("GET /api/jobs", a.requireSession(http.HandlerFunc(a.handleJobs)))
	mux.Handle("GET /api/jobs/{id}", a.requireSession(http.HandlerFunc(a.handleJob)))
	mux.Handle("POST /api/jobs/{id}/cancel", a.requireAdmin(http.HandlerFunc(a.handleJobCancel)))
	mux.Handle("POST /api/maintenance/db/backup", a.requireAdmin(http.HandlerFunc(a.handleBackup)))
	registerClusterRoutes(mux, a)
	registerMonitorRoutes(mux, a)
	registerMonitorMaintenance(mux, a)
	registerHistoryRoutes(mux, a)
	registerURLRoutes(mux, a)
	registerSaveRoutes(mux, a)
	registerTokenRoutes(mux, a)
	registerStoryRoutes(mux, a)
	mux.Handle("POST /api/proxy/test", a.requireAdmin(http.HandlerFunc(a.handleProxyProbe)))
	registerQueueRoutes(mux, a)
	registerAccountRoutes(mux, a)
	registerDialogRoutes(mux, a)
	registerChatAccessRoutes(mux, a)
	registerUpdateRoutes(mux, a)
	registerGroupRefreshRoutes(mux, a)
	registerGalleryRoutes(mux, a)
	registerAIRoutes(mux, a)
	registerDedupRoutes(mux, a)
	registerSimilarRoutes(mux, a)
	registerTelegramViewRoutes(mux, a)
	registerWatchRoutes(mux, a)
	registerMusicRoutes(mux, a)
	registerPlayableRoutes(mux, a)
	registerTelegramExportRoutes(mux, a)
	registerAlbumRoutes(mux, a)
	registerUnsentRoutes(mux, a)
	registerTimelineRoutes(mux, a)
	registerAutomationRoutes(mux, a)
	registerTrashRoutes(mux, a)
	registerHookRoutes(mux, a)
	registerFaststartRoutes(mux, a)
	registerThumbRoutes(mux, a)
	registerSeekbarRoutes(mux, a)
	registerNSFWRoutes(mux, a)
	registerMaintenanceRoutes(mux, a)
	registerSystemRoutes(mux, a)
	registerPurgeRoutes(mux, a)
	registerRecoveryRoutes(mux, a)
	registerConfigWriteRoutes(mux, a)
	registerMediaRoutes(mux, a)
	registerArchiveRoutes(mux, a)
	registerBackupRoutes(mux, a)
	registerFullBackupRoutes(mux, a)
	registerArchiveLocationRoutes(mux, a)
	registerMessageArchiveRoutes(mux, a)
	registerUnseenRoutes(mux, a) // unseen badges (#148)
	registerImportRoutes(mux, a)
	registerRelinkRoutes(mux, a)
	registerShareRoutes(mux, a)
	registerAlertRoutes(mux, a)
	registerSpeechRoutes(mux, a)
	registerPictureTextRoutes(mux, a)
	registerAssistantRoutes(mux, a)
	registerPictureSearchRoutes(mux, a)
	registerReadRoutes(mux, read, a.requireSession)
	mux.HandleFunc("GET /ws", a.handleWebSocket)
	static := newStaticHandler(cfg.Static)
	mux.Handle("/", static)
	registerPublicAPIRoutes(mux, a)
	registerPeopleRoutes(mux, a)
	registerPasskeyRoutes(mux, a)
	registerTelegramAppRoutes(mux, a)
	a.personRoutes = a.newPersonRoutes(static)

	a.handler = a.transportPolicy(newCompressionPool(level).middleware(a.gateway(mux)))
	stored, err := a.config.Load(ctx)
	if err != nil {
		a.Close()
		return nil, err
	}
	if err := a.recoverPurges(ctx); err != nil {
		a.Close()
		return nil, fmt.Errorf("recover purge jobs: %w", err)
	}
	if err := a.recoverHistoryJobs(ctx); err != nil {
		a.Close()
		return nil, fmt.Errorf("recover history jobs: %w", err)
	}
	a.applyDownloadSettings(stored)
	a.backups, err = backup.NewManager(a.ctx, backup.Options{
		Writer: db.Writer, Reader: db.Reader, DataDir: a.dataDir, DownloadsDir: a.downloadsDir, Secret: a.shareSecret,
		Publish: func(kind string, payload map[string]any) {
			if kind == "log" && a.log != nil {
				a.log.add(logLine{TS: time.Now().UnixMilli(), Source: toString(payload["source"]), Level: toString(payload["level"]), Msg: toString(payload["msg"])})
				return
			}
			a.hub.Broadcast(ws.Event{Type: kind, Flat: true, Payload: payload, Roles: []string{"admin"}})
		},
		LockSnapshot: func() func() { a.configMu.Lock(); return a.configMu.Unlock },
	})
	if err != nil {
		a.Close()
		return nil, fmt.Errorf("initialize native backups: %w", err)
	}
	if monitor, ok := stored["monitor"].(map[string]any); ok && monitor["autoStart"] == true {
		a.bootWG.Add(1)
		go func() {
			defer a.bootWG.Done()
			a.monitorOp.Lock()
			defer a.monitorOp.Unlock()
			if err := a.startMonitor(a.ctx); err != nil && a.ctx.Err() == nil && a.output != nil {
				fmt.Fprintf(a.output, "Monitor auto-start failed: %v\n", err)
			}
		}()
	}
	if err := a.alerts.load(ctx); err != nil && a.output != nil {
		fmt.Fprintf(a.output, "Alerts: %v\n", err)
	}
	if err := a.speech.load(ctx); err != nil && a.output != nil {
		fmt.Fprintf(a.output, "Speech to text: %v\n", err)
	}
	if err := a.pictureText.load(ctx); err != nil && a.output != nil {
		fmt.Fprintf(a.output, "Text in pictures: %v\n", err)
	}
	if err := a.assistant.load(ctx); err != nil && a.output != nil {
		fmt.Fprintf(a.output, "Assistant: %v\n", err)
	}
	if err := a.pictureSearch.load(ctx); err != nil && a.output != nil {
		fmt.Fprintf(a.output, "Search by picture: %v\n", err)
	}
	a.startAmbient()
	a.resumeSeekbarBuild()
	a.faces.resume()
	return a, nil
}

func webBoolValue(web map[string]any, key string, fallback bool) bool {
	if web == nil {
		return fallback
	}
	value, ok := web[key].(bool)
	if !ok {
		return fallback
	}
	return value
}

func ensureMap(root map[string]any, key string) map[string]any {
	if value, ok := root[key].(map[string]any); ok {
		return value
	}
	value := map[string]any{}
	root[key] = value
	return value
}

func (a *App) handlePin(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "Invalid id")
		return
	}
	body, ok := readAuthBody(w, r)
	if !ok {
		return
	}
	pinned, valid := body["pinned"].(bool)
	if !valid {
		writeJSONError(w, http.StatusBadRequest, "Body must include `pinned` (boolean)")
		return
	}
	result, err := a.db.Writer.ExecContext(r.Context(), `UPDATE downloads SET pinned = ? WHERE id = ?`, boolInt(pinned), id)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Update failed")
		return
	}
	if count, _ := result.RowsAffected(); count == 0 {
		writeJSONError(w, http.StatusNotFound, "Not found")
		return
	}
	a.hub.Broadcast(ws.Event{Type: "download_pinned", Flat: true, Payload: map[string]any{"id": id, "pinned": pinned}})
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "id": id, "pinned": pinned})
}

func (a *App) handleBatchPin(w http.ResponseWriter, r *http.Request) {
	body, ok := readAuthBody(w, r)
	if !ok {
		return
	}
	pinned, valid := body["pinned"].(bool)
	if !valid {
		writeJSONError(w, http.StatusBadRequest, "Body must include `pinned` (boolean)")
		return
	}
	rawIDs, valid := body["ids"].([]any)
	if !valid || len(rawIDs) == 0 {
		writeJSONError(w, http.StatusBadRequest, "`ids` must be a non-empty array")
		return
	}
	if len(rawIDs) > 5000 {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "Too many ids in one request (max 5000)", "max": 5000})
		return
	}
	ids := make([]int64, 0, len(rawIDs))
	seen := map[int64]bool{}
	for _, raw := range rawIDs {
		var id int64
		switch value := raw.(type) {
		case float64:
			id = int64(value)
		case string:
			id, _ = strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		}
		if id > 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	tx, err := a.db.Writer.BeginTx(r.Context(), nil)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Update failed")
		return
	}
	updated := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		result, err := tx.ExecContext(r.Context(), `UPDATE downloads SET pinned = ? WHERE id = ?`, boolInt(pinned), id)
		if err != nil {
			_ = tx.Rollback()
			writeJSONError(w, http.StatusInternalServerError, "Update failed")
			return
		}
		if count, _ := result.RowsAffected(); count > 0 {
			updated = append(updated, id)
		}
	}
	if err := tx.Commit(); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Update failed")
		return
	}
	if len(updated) > 0 {
		a.hub.Broadcast(ws.Event{Type: "downloads_pinned", Flat: true, Payload: map[string]any{"ids": updated, "pinned": pinned}})
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "pinned": pinned, "ids": updated, "updated": len(updated)})
}

func (a *App) handleJobs(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"jobs": a.jobs.List()})
}

func (a *App) handleJob(w http.ResponseWriter, r *http.Request) {
	snapshot, ok := a.jobs.Get(r.PathValue("id"))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "Job not found")
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}

func (a *App) handleJobCancel(w http.ResponseWriter, r *http.Request) {
	if err := a.jobs.Cancel(r.PathValue("id")); err != nil {
		if errors.Is(err, jobs.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "Job not found")
			return
		}
		writeJSONError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "cancelled": true})
}

func (a *App) handleBackup(w http.ResponseWriter, r *http.Request) {
	result, err := backup.Snapshot(r.Context(), a.db.Writer, filepath.Join(a.dataDir, "backups"), "manual")
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "backup": result})
}

func decodeBody(w http.ResponseWriter, r *http.Request, dst any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	err := decoder.Decode(dst)
	if err != nil {
		if !errors.Is(err, io.EOF) {
			writeJSONError(w, http.StatusBadRequest, "Invalid JSON body")
		} else {
			writeJSONError(w, http.StatusBadRequest, "Request body is required")
		}
	}
	return err
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	body, err := json.Marshal(value)
	if err != nil {
		status = http.StatusInternalServerError
		body = []byte(`{"error":"Internal error"}`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	sum := sha1.Sum(body) // #nosec G401 -- HTTP ETag wire compatibility.
	w.Header().Set("ETag", `W/"`+strconv.FormatInt(int64(len(body)), 16)+`-`+base64.RawStdEncoding.EncodeToString(sum[:])+`"`)
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"error": message})
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func (a *App) Handler() http.Handler { return a.handler }
func (a *App) Close() error {
	if a == nil {
		return nil
	}
	a.closeOnce.Do(func() {
		a.maintenanceJobMu.Lock()
		a.maintenanceClosed = true
		a.maintenanceJobMu.Unlock()
		a.purgeMu.Lock()
		a.purgeClosed = true
		a.purgeMu.Unlock()
		a.dedupMu.Lock()
		a.dedupClosed = true
		a.dedupMu.Unlock()
		a.chatRecheckMu.Lock()
		a.chatRecheckClosed = true
		a.chatRecheckMu.Unlock()
		a.groupRefreshMu.Lock()
		a.groupRefreshClosed = true
		a.groupRefreshMu.Unlock()
		if a.cancel != nil {
			a.cancel()
		}
		a.closeDialogPhotos()
		a.closeWebSockets()
		a.ambientWG.Wait()
		a.clusterMu.Lock()
		a.clusterClosed = true
		a.clusterMu.Unlock()
		a.clusterWG.Wait()
		if a.clusterHTTP != nil {
			a.clusterHTTP.Close()
		}
		if a.backups != nil {
			a.backups.Close()
		}
		a.chatRecheckWG.Wait()
		a.groupRefreshWG.Wait()
		a.bootWG.Wait()
		a.dedupWG.Wait()
		a.purgeWG.Wait()
		a.maintenanceJobWG.Wait()
		if a.accountWizard != nil {
			a.closeErr = errors.Join(a.closeErr, a.accountWizard.Close())
		}
		a.monitorOp.Lock()
		defer a.monitorOp.Unlock()
		if a.monitor != nil {
			a.closeErr = a.monitor.Stop(context.Background())
		}
		if a.hub != nil {
			a.hub.Close()
		}
		if a.read != nil {
			a.read.Close()
		}
		if a.db != nil {
			if a.db.Reader != nil {
				a.db.Reader.Close()
			}
			a.closeErr = errors.Join(a.closeErr, a.db.Writer.Close())
		}
		if a.releaseOwnership != nil {
			a.releaseOwnership()
		}
	})
	return a.closeErr
}

func registerReadRoutes(mux *http.ServeMux, read *dbread.Handler, guard func(http.Handler) http.Handler) {
	handle := func(pattern string, fn http.Handler) { mux.Handle(pattern, guard(fn)) }
	handle("POST /v1/db/group-aggregates", read)
	handle("POST /v1/db/stats", http.HandlerFunc(read.Stats))
	handle("POST /v1/db/group-stats", http.HandlerFunc(read.GroupStats))
	handle("POST /v1/db/group-files", http.HandlerFunc(read.GroupFiles))
	handle("POST /v1/db/group-download-ids", http.HandlerFunc(read.GroupDownloadIDs))
	handle("POST /v1/db/downloads/all", http.HandlerFunc(read.AllDownloads))
	handle("POST /v1/db/downloads/group", http.HandlerFunc(read.DownloadsGroup))
	handle("POST /v1/db/downloads/by-ids", http.HandlerFunc(read.DownloadsByIDs))
	handle("POST /v1/db/downloads/search", http.HandlerFunc(read.Search))
	handle("POST /v1/db/share-links", http.HandlerFunc(read.ShareLinks))
	handle("POST /v1/db/update-history", http.HandlerFunc(read.UpdateHistory))
	handle("POST /v1/db/nsfw-tiers", http.HandlerFunc(read.NsfwTiers))
	handle("POST /v1/db/nsfw-histogram", http.HandlerFunc(read.NsfwHistogram))
	handle("POST /v1/db/nsfw-list", http.HandlerFunc(read.NsfwList))
	handle("POST /v1/db/nsfw-candidates", http.HandlerFunc(read.NsfwCandidates))
	handle("POST /v1/db/people", http.HandlerFunc(read.People))
	handle("POST /v1/db/thumbs-list", http.HandlerFunc(read.ThumbsList))
	handle("POST /v1/db/seekbar-list", http.HandlerFunc(read.SeekbarList))
	handle("POST /v1/db/faces-by-download", http.HandlerFunc(read.FacesByDownload))
	handle("POST /v1/db/person-groups", http.HandlerFunc(read.PersonGroups))
	handle("POST /v1/db/person-photos", http.HandlerFunc(read.PersonPhotos))
	handle("POST /v1/db/face-embeddings", http.HandlerFunc(read.FaceEmbeddings))
	handle("POST /v1/db/ai-counts", http.HandlerFunc(read.AICounts))
	handle("POST /v1/db/ai-candidates", http.HandlerFunc(read.AICandidates))
	handle("POST /v1/db/ai-pending", http.HandlerFunc(read.AIPending))
	handle("POST /v1/db/quality-candidates", http.HandlerFunc(read.QualityCandidates))
	handle("POST /v1/db/recovery-stats", http.HandlerFunc(read.RecoveryStats))
	handle("POST /v1/db/cluster-downloads", http.HandlerFunc(read.ClusterDownloads))
	handle("POST /v1/db/cluster-downloads-since", http.HandlerFunc(read.ClusterDownloadsSince))
	handle("POST /v1/db/cluster-search", http.HandlerFunc(read.ClusterSearch))
	handle("POST /v1/db/telegram-media-candidates", http.HandlerFunc(read.TelegramMediaCandidates))
	handle("POST /v1/db/file-hash-candidates", http.HandlerFunc(read.FileHashCandidates))
	handle("POST /v1/db/file-name-candidates", http.HandlerFunc(read.FileNameCandidates))
	handle("POST /v1/db/dedup-stats", http.HandlerFunc(read.DedupStats))
	handle("POST /v1/db/seekbar-stats", http.HandlerFunc(read.SeekbarStats))
	handle("POST /v1/db/seekbar-candidates", http.HandlerFunc(read.SeekbarCandidates))
	handle("POST /v1/db/faststart-candidates", http.HandlerFunc(read.FaststartCandidates))
	handle("POST /v1/db/faststart-stats", http.HandlerFunc(read.FaststartStats))
	handle("POST /v1/db/disk-rotator-candidates", http.HandlerFunc(read.DiskRotatorCandidates))
	handle("POST /v1/db/integrity-candidates", http.HandlerFunc(read.IntegrityCandidates))
	handle("POST /v1/db/integrity-check", http.HandlerFunc(read.IntegrityCheck))
	handle("POST /v1/db/dedup-candidates", http.HandlerFunc(read.DedupCandidates))
	handle("POST /v1/db/dedup-groups", http.HandlerFunc(read.DedupGroups))
	handle("POST /v1/db/dedup-files", http.HandlerFunc(read.DedupFiles))
}
