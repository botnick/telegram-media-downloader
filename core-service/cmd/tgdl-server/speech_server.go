package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/seekbar"
	"github.com/botnick/telegram-media-downloader/core-service/internal/speech"
	"github.com/botnick/telegram-media-downloader/core-service/internal/speechserver"
)

const speechServerHelp = `usage: tgdl-server speech-server [--port 3100] [--languages all|th-en] [--threads N] [--dir FOLDER]

Runs only the speech to text engine, for a dashboard on another computer.
Enter the address and the key it prints in that dashboard under
Settings, Speech to text, Choose the engine, Another computer.

Environment: TGDL_SPEECH_KEY (at least 8 characters; made up and kept in the
folder when empty), TGDL_SPEECH_LANGUAGES, TGDL_SPEECH_THREADS, PORT,
TGDL_BIND_HOST, TGDL_DATA_DIR.
`

type speechServerOptions struct {
	host, dir, key, pack string
	port, threads        int
}

func parseSpeechServer(args []string, getenv func(string) string, cores int) (speechServerOptions, error) {
	env := func(name, fallback string) string {
		if v := strings.TrimSpace(getenv(name)); v != "" {
			return v
		}
		return fallback
	}
	o := speechServerOptions{host: env("TGDL_BIND_HOST", ""), key: env("TGDL_SPEECH_KEY", "")}
	if o.host != "" && net.ParseIP(o.host) == nil {
		return o, errors.New("TGDL_BIND_HOST must be a literal IPv4 or IPv6 address")
	}
	if o.key != "" && len(o.key) < 8 {
		return o, errors.New("TGDL_SPEECH_KEY needs at least 8 characters")
	}
	folder := env("TGDL_DATA_DIR", "")
	if folder == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			cache = "."
		}
		folder = filepath.Join(cache, "tgdl")
	}
	flags := flag.NewFlagSet("speech-server", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	port := flags.String("port", env("PORT", "3100"), "")
	threads := flags.String("threads", env("TGDL_SPEECH_THREADS", strconv.Itoa(cores)), "")
	flags.StringVar(&o.pack, "languages", env("TGDL_SPEECH_LANGUAGES", speech.Every), "")
	// Not data/speech: a dashboard with the same folder empties that one.
	flags.StringVar(&o.dir, "dir", filepath.Join(folder, "speech-server"), "")
	if err := flags.Parse(args); err != nil {
		return o, err
	}
	if flags.NArg() > 0 {
		return o, fmt.Errorf("unknown argument %q", flags.Arg(0))
	}
	var err error
	if o.port, err = strconv.Atoi(*port); err != nil || o.port < 1 || o.port > 65535 {
		return o, fmt.Errorf("invalid port %q", *port)
	}
	if o.threads, err = strconv.Atoi(*threads); err != nil || o.threads < 1 || o.threads > 256 {
		return o, fmt.Errorf("threads must be a number from 1 to 256, not %q", *threads)
	}
	if speech.Files(o.pack) == nil {
		return o, errors.New("languages must be all or th-en")
	}
	return o, nil
}

// speechKey is the key from the environment, or one that is made once.
func speechKey(o speechServerOptions) (string, error) {
	if o.key != "" {
		return o.key, nil
	}
	path := filepath.Join(o.dir, "key")
	raw, err := os.ReadFile(path) // #nosec G304 -- in the folder of the server
	if key := strings.TrimSpace(string(raw)); err == nil && len(key) >= 8 {
		return key, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := os.MkdirAll(o.dir, 0o700); err != nil {
		return "", err
	}
	key := rand.Text()
	return key, os.WriteFile(path, []byte(key+"\n"), 0o600)
}

func speechServer(args []string, stdout, stderr io.Writer) int {
	o, err := parseSpeechServer(args, os.Getenv, min(16, runtime.GOMAXPROCS(0)))
	if errors.Is(err, flag.ErrHelp) {
		_, _ = io.WriteString(stdout, speechServerHelp)
		return 0
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "%v\n\n%s", err, speechServerHelp)
		return 2
	}
	key, err := speechKey(o)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	server := speechserver.New(speechserver.Config{
		Dir: o.dir, Key: key, Pack: o.pack, Threads: o.threads, FFmpeg: seekbar.FFmpegPath,
		Log: func(format string, args ...any) { log.Printf("speech server: "+format, args...) },
	})
	listener, err := net.Listen("tcp", net.JoinHostPort(o.host, strconv.Itoa(o.port)))
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "Speech server on port %d\n", o.port)
	if address := ownAddress(o.host); address != "" && !fileExists("/.dockerenv") {
		_, _ = fmt.Fprintf(stdout, "Address: http://%s\n", net.JoinHostPort(address, strconv.Itoa(o.port)))
	}
	if o.key == "" {
		_, _ = fmt.Fprintf(stdout, "Key:     %s\n", key)
	}
	go server.Prepare(ctx)
	if err := serveOn(ctx, listener, &http.Server{Handler: server.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 1 << 16}); err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

// ownAddress is the address other computers most likely reach this one at.
// Nothing is sent: a UDP socket only picks its route.
func ownAddress(host string) string {
	if ip := net.ParseIP(host); ip != nil && !ip.IsUnspecified() {
		return host
	}
	c, err := net.Dial("udp", "192.0.2.1:9")
	if err != nil {
		return ""
	}
	defer c.Close()
	address, _, _ := net.SplitHostPort(c.LocalAddr().String())
	return address
}
