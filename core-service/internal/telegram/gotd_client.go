package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	sessionconv "github.com/botnick/telegram-media-downloader/core-service/internal/session"
	"github.com/gotd/log/logslog"
	"github.com/gotd/td/session"
	gotd "github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
)

type GotdConfig struct {
	AppID       int
	AppHash     string
	SessionPath string
	// EncryptedSessionPath points at the existing gramJS .enc file. When set,
	// the file is converted once into SessionPath without being rewritten.
	EncryptedSessionPath string
	SessionSecret        string
	UpdateHandler        gotd.UpdateHandler
	Proxy                *ProxyConfig
}

const (
	fileDCConnections  = 4
	fileDCConnRequests = 4
)

// GotdClient owns one Telegram account connection. Run is the only method
// that starts network I/O; constructing it validates config and never dials.
type GotdClient struct {
	client *gotd.Client
	guard  *floodGuard
	// unverified holds media identities Telegram has no chunk hashes for.
	unverified sync.Map
	// Shared download pools by datacenter (0 = the account's home DC).
	poolMu sync.Mutex
	pools  map[int]gotd.CloseInvoker
	// threads adapts how many parts of one file are fetched at once.
	threads *threadTuner
	// Requests a datacenter's pool carries at once, by pool kind and DC;
	// more wait here, before their stall timer starts.
	slotMu sync.Mutex
	slots  map[[2]int]chan struct{}
	routes map[int]*mediaRoute
}

// mediaRoute is the health of the media-only addresses of dc for this account.
func (c *GotdClient) mediaRoute(dc int) *mediaRoute {
	c.slotMu.Lock()
	defer c.slotMu.Unlock()
	if c.routes == nil {
		c.routes = map[int]*mediaRoute{}
	}
	if c.routes[dc] == nil {
		c.routes[dc] = &mediaRoute{}
	}
	return c.routes[dc]
}

// requestSlots returns the request slots of one pool: kind 0 is the file
// pool of dc, kind 1 the account's regular pool of dc.
func (c *GotdClient) requestSlots(kind, dc, size int) chan struct{} {
	c.slotMu.Lock()
	defer c.slotMu.Unlock()
	if c.slots == nil {
		c.slots = map[[2]int]chan struct{}{}
	}
	key := [2]int{kind, dc}
	if c.slots[key] == nil {
		c.slots[key] = make(chan struct{}, size)
	}
	return c.slots[key]
}

// FloodWaitUntil reports when Telegram allows this account's requests again
// (zero when it is not flood-limited).
func (c *GotdClient) FloodWaitUntil() time.Time {
	if c == nil || c.guard == nil {
		return time.Time{}
	}
	return c.guard.FloodWaitUntil()
}

func NewGotdClient(cfg GotdConfig) (*GotdClient, error) {
	if cfg.AppID <= 0 {
		return nil, errors.New("telegram app id must be positive")
	}
	if cfg.AppHash == "" {
		return nil, errors.New("telegram app hash is required")
	}
	if cfg.SessionPath == "" {
		return nil, errors.New("telegram session path is required")
	}
	resolver, err := newProxyResolver(cfg.Proxy, nil)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(cfg.SessionPath), 0o700); err != nil {
		return nil, fmt.Errorf("create Telegram session directory: %w", err)
	}
	storage, err := sessionconv.NewEncryptedStorage(cfg.SessionPath, cfg.SessionSecret)
	if err != nil {
		return nil, err
	}
	if err := ensureConvertedSession(cfg, storage); err != nil {
		return nil, err
	}
	guard := newFloodGuard()
	options := gotd.Options{SessionStorage: storage, UpdateHandler: cfg.UpdateHandler, Resolver: resolver, Middlewares: []gotd.Middleware{guard.Middleware()},
		// File pools (#149): 4 connections x 4 part requests per datacenter,
		// the 16 parts in flight that several workers of 4 threads each use,
		// on fewer connections than the 12 one-request ones before.
		FilePoolSize: fileDCConnections, FileConnRequests: fileDCConnRequests}
	// TGDL_TELEGRAM_DEBUG=1 writes the MTProto client's own log (connection
	// drops, reconnects, RPC errors) to stderr for troubleshooting.
	if level := os.Getenv("TGDL_TELEGRAM_DEBUG"); level != "" {
		slogLevel := slog.LevelInfo
		if level == "debug" {
			slogLevel = slog.LevelDebug
		}
		options.Logger = logslog.New(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slogLevel})))
	}
	return &GotdClient{guard: guard, threads: newThreadTuner(maxDownloadThreads), client: gotd.NewClient(cfg.AppID, cfg.AppHash, options)}, nil
}

func ensureConvertedSession(cfg GotdConfig, storage session.Storage) error {
	if info, err := os.Lstat(cfg.SessionPath); err == nil {
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return errors.New("invalid native Telegram session file")
		}
		loader := &session.Loader{Storage: storage}
		if _, err := loader.Load(context.Background()); err != nil {
			return fmt.Errorf("load native Telegram session: %w", err)
		}
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect native Telegram session: %w", err)
	}
	if cfg.EncryptedSessionPath == "" {
		return nil
	}
	data, err := sessionconv.LoadEncrypted(cfg.EncryptedSessionPath, cfg.SessionSecret)
	if err != nil {
		return fmt.Errorf("import Telegram session: %w", err)
	}
	// Mark the one legacy source that can otherwise be confused with a
	// separately named native account. The marker contains no credential data.
	if filepath.Base(cfg.EncryptedSessionPath) == "session.enc" {
		marker := cfg.SessionPath + ".imported"
		file, markerErr := os.OpenFile(marker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if markerErr == nil {
			if _, markerErr = file.WriteString("legacy\n"); markerErr == nil {
				markerErr = file.Sync()
			}
			_ = file.Close()
		} else if !os.IsExist(markerErr) {
			return fmt.Errorf("mark imported Telegram session: %w", markerErr)
		} else {
			markerErr = nil
		}
		if markerErr != nil {
			return fmt.Errorf("mark imported Telegram session: %w", markerErr)
		}
	}
	return sessionconv.WriteGotd(context.Background(), cfg.SessionPath, cfg.SessionSecret, data)
}

func (c *GotdClient) Run(ctx context.Context, ready func(context.Context) error) error {
	if c == nil || c.client == nil {
		return errors.New("Telegram client is not configured")
	}
	return c.client.Run(ctx, ready)
}

func (c *GotdClient) API() *tg.Client {
	if c == nil || c.client == nil {
		return nil
	}
	return c.client.API()
}
