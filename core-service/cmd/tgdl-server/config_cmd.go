package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const configUsage = `usage: tgdl-server config [show | path | set KEY=VALUE... | unset KEY...]

Startup settings are read from tgdl-server.env (TGDL_CONFIG, next to the
executable, or the user config folder). Environment variables win.
Useful keys:
  TGDL_DATA_DIR       data folder (settings, database, sessions)
  TGDL_DOWNLOADS_DIR  downloads folder
  PORT                dashboard port (default 3000)
  TGDL_BIND_HOST      listen address
  TGDL_LOG_FILE       also write the log to this file
  TGDL_TRAY           1 = show the notification-area icon (Windows)
`

// configCommand manages the startup settings file.
func configCommand(args []string, env startupEnv, stdout, stderr io.Writer) int {
	sub := "show"
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
		args = args[1:]
	}
	if sub == "help" || sub == "--help" || sub == "-h" {
		_, _ = io.WriteString(stdout, configUsage)
		return 0
	}
	// TGDL_CONFIG names the file even before it exists, so set can create it.
	path, err := "", error(nil)
	if explicit := strings.TrimSpace(env.getenv("TGDL_CONFIG")); explicit != "" {
		path = explicit
	} else {
		path, err = env.findStartupFile()
	}
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	if path == "" {
		if path, err = env.defaultStartupPath(); err != nil {
			_, _ = fmt.Fprintln(stderr, err)
			return 1
		}
	}
	values := map[string]string{}
	if data, err := env.readFile(path); err == nil {
		if values, err = parseStartupFile(strings.NewReader(string(data))); err != nil {
			_, _ = fmt.Fprintf(stderr, "%s: %v\n", path, err)
			return 1
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	switch sub {
	case "path":
		_, _ = fmt.Fprintln(stdout, path)
		return 0
	case "show":
		_, _ = fmt.Fprintf(stdout, "Settings file: %s\n", path)
		if len(values) == 0 {
			_, _ = io.WriteString(stdout, "(no settings)\n")
		}
		keys := make([]string, 0, len(values))
		for key := range values {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			note := ""
			if v, set := env.lookupEnv(key); set && v != values[key] {
				note = "   (overridden by the environment)"
			}
			_, _ = fmt.Fprintf(stdout, "%s=%s%s\n", key, values[key], note)
		}
		return 0
	case "set", "unset":
		if len(args) == 0 {
			_, _ = io.WriteString(stderr, configUsage)
			return 2
		}
		for _, arg := range args {
			if sub == "unset" {
				delete(values, strings.TrimSpace(arg))
				continue
			}
			key, value, ok := strings.Cut(arg, "=")
			key = strings.TrimSpace(key)
			if !ok || !startupKey.MatchString(key) || key == "TGDL_CONFIG" {
				_, _ = fmt.Fprintf(stderr, "%q is not KEY=VALUE with a TGDL_… or PORT key\n", arg)
				return 2
			}
			values[key] = strings.TrimSpace(value)
		}
		if err := writeStartupFile(path, values); err != nil {
			_, _ = fmt.Fprintln(stderr, err)
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "Saved %s. Restart tgdl-server to apply.\n", path)
		return 0
	}
	_, _ = io.WriteString(stderr, configUsage)
	return 2
}

// openLogFile appends to TGDL_LOG_FILE, keeping one previous file once it
// grows past 10 MB.
func openLogFile(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if info, err := os.Stat(path); err == nil && info.Size() > 10<<20 {
		_ = os.Remove(path + ".1")
		_ = os.Rename(path, path+".1")
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
}
