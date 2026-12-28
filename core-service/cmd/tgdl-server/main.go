package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/app"
	"github.com/botnick/telegram-media-downloader/core-service/internal/config"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/botnick/telegram-media-downloader/core-service/internal/version"
	"github.com/botnick/telegram-media-downloader/core-service/internal/webassets"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch strings.ToLower(args[0]) {
		case "config":
			return configCommand(args[1:], systemStartupEnv(), stdout, stderr)
		case "autostart":
			return autostartCommandLine(args[1:], stdout, stderr)
		case "--tray":
			// Start with Windows runs `tgdl-server --tray`.
			if _, set := os.LookupEnv("TGDL_TRAY"); !set {
				_ = os.Setenv("TGDL_TRAY", "1")
			}
			args = args[1:]
		case "speech-server":
			return speechServer(args[1:], stdout, stderr)
		case "setup":
			return setupDashboard(args[1:], os.Stdin, stdout, stderr)
		case "backup-restore":
			return backupRestore(args[1:], stdout, stderr)
		case "backup-decrypt":
			return backupDecrypt(args[1:], stdout, stderr)
		case "backup-oauth":
			return backupOAuth(args[1:], os.Stdin, stdout, stderr)
		case "version", "--version", "-v":
			_, _ = fmt.Fprintf(stdout, "tgdl-server %s %s/%s %s\n", version.AppVersion, runtime.GOOS, runtime.GOARCH, runtime.Version())
			return 0
		case "help", "--help", "-h":
			_, _ = io.WriteString(stdout, "usage: tgdl-server [--tray | version | config --help | autostart on|off | setup --help | speech-server --help | backup-decrypt --help | backup-restore --help | backup-oauth gdrive|dropbox]\nTGDL_DATA_DIR is required for the server (environment or tgdl-server config set TGDL_DATA_DIR=…).\n")
			return 0
		}
	}
	settingsFile, applied, err := systemStartupEnv().loadStartupFile(os.Setenv)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 2
	}
	telegram.ReadEnv()
	cfg, err := config.FromFullEnv(os.Getenv)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		if strings.Contains(err.Error(), "TGDL_DATA_DIR") {
			_, _ = fmt.Fprintln(stderr, "Set it in the environment, or once with: tgdl-server config set TGDL_DATA_DIR=<folder>")
		}
		return 2
	}
	tray := envTrue(os.Getenv("TGDL_TRAY"))
	logPath := strings.TrimSpace(os.Getenv("TGDL_LOG_FILE"))
	if logPath == "" && tray && trayAvailable {
		// A hidden console shows nothing; keep the log where the tray opens it.
		logPath = filepath.Join(cfg.DataDir, "logs", "tgdl-server.log")
	}
	if logPath != "" {
		file, err := openLogFile(logPath)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "TGDL_LOG_FILE: %v\n", err)
			return 2
		}
		defer file.Close()
		stdout, stderr = io.MultiWriter(stdout, file), io.MultiWriter(stderr, file)
		log.SetOutput(stderr)
	}
	if settingsFile != "" {
		log.Printf("startup settings: %s (%d applied; environment variables win)", settingsFile, len(applied))
	}
	static, err := fs.Sub(webassets.FS, "public")
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	httpOptions, err := app.HTTPOptionsFromEnv(os.LookupEnv)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 2
	}
	// A dashboard restore finishes at the next start. Exiting non-zero lets
	// Docker (restart: unless-stopped), systemd (Restart=on-failure) or PM2
	// start the server again.
	var restartRequested, restartSelf atomic.Bool
	var restart func()
	if supervisedRestart(os.Getenv, fileExists) {
		restart = func() {
			restartRequested.Store(true)
			stop()
		}
	}
	a, err := app.New(ctx, app.Config{Restart: restart, HTTP: httpOptions, DataDir: cfg.DataDir, DownloadsDir: cfg.DownloadsDir, Port: cfg.Port, Static: static, CookieName: cfg.CookieName, SessionTTL: cfg.SessionTTL, Output: stdout, SecureCookies: os.Getenv("TGDL_SECURE_COOKIES") == "1", RequireMonitorForwards: true})
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	defer a.Close()
	address := net.JoinHostPort(cfg.BindHost, strconv.Itoa(cfg.Port))
	log.Printf("tgdl-server listening on %s", address)
	server := &http.Server{Addr: address, Handler: a.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 1 << 20}
	if tray {
		stopTray, err := startTray(ctx, trayControls{
			app: a, bindHost: cfg.BindHost, port: cfg.Port, downloadsDir: downloadsFolder(cfg.DataDir, cfg.DownloadsDir), logFile: logPath,
			quit:          stop,
			restartServer: func() { restartSelf.Store(true); stop() },
		})
		if err != nil {
			log.Printf("TGDL_TRAY: %v; running without the icon", err)
		} else {
			hideOwnConsole()
			defer stopTray()
		}
	}
	if err := serve(ctx, server); err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	if restartSelf.Load() {
		if err := startAgain(); err != nil {
			_, _ = fmt.Fprintf(stderr, "restart: %v\n", err)
			return 1
		}
		return 0
	}
	if restartRequested.Load() {
		_, _ = fmt.Fprintln(stdout, "Restarting to finish the restore")
		return restartExitCode
	}
	return 0
}

// restartExitCode asks the supervisor to start the server again.
const restartExitCode = 75

func serve(ctx context.Context, server *http.Server) error {
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return err
	}
	return serveOn(ctx, sanitizeListener{Listener: listener}, server)
}

func serveOn(ctx context.Context, listener net.Listener, server *http.Server) error {
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		err := server.Shutdown(shutdown)
		if err != nil {
			_ = server.Close()
		}
		listenErr := <-done
		if errors.Is(listenErr, http.ErrServerClosed) {
			listenErr = nil
		}
		return errors.Join(err, listenErr)
	}
}

func envTrue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// downloadsFolder mirrors the server's default: data/downloads.
func downloadsFolder(dataDir, downloadsDir string) string {
	if downloadsDir != "" {
		return downloadsDir
	}
	abs, err := filepath.Abs(filepath.Join(dataDir, "downloads"))
	if err != nil {
		return filepath.Join(dataDir, "downloads")
	}
	return abs
}

// startAgain launches this program with the same arguments after a
// shutdown, for the tray's Restart server.
func startAgain() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
