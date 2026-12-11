package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Startup settings file (#139). The server reads KEY=VALUE lines from
// tgdl-server.env so it can be started by double-click, at sign-in or from a
// shortcut without a launcher script. Real environment variables always
// win, so Docker, systemd, Scoop's TGDL_DATA_DIR and existing scripts keep
// working unchanged.
//
// The first file found is used:
//  1. the path in TGDL_CONFIG
//  2. tgdl-server.env next to the executable (portable installs)
//  3. tgdl-server/tgdl-server.env in the user's config folder
//     (%APPDATA% on Windows, ~/.config on Linux, ~/Library/Application
//     Support on macOS)
const startupFileName = "tgdl-server.env"

// startupKey limits the file to the server's own settings.
var startupKey = regexp.MustCompile(`^(TGDL_[A-Z0-9_]+|PORT)$`)

type startupEnv struct {
	getenv     func(string) string
	lookupEnv  func(string) (string, bool)
	executable func() (string, error)
	configDir  func() (string, error)
	readFile   func(string) ([]byte, error)
}

func systemStartupEnv() startupEnv {
	return startupEnv{getenv: os.Getenv, lookupEnv: os.LookupEnv, executable: os.Executable, configDir: os.UserConfigDir, readFile: os.ReadFile}
}

// startupCandidates lists where the settings file is looked for, in order.
// An explicit TGDL_CONFIG is the only candidate.
func (e startupEnv) startupCandidates() []string {
	if explicit := strings.TrimSpace(e.getenv("TGDL_CONFIG")); explicit != "" {
		return []string{explicit}
	}
	var out []string
	if exe, err := e.executable(); err == nil {
		out = append(out, filepath.Join(filepath.Dir(exe), startupFileName))
	}
	if dir, err := e.configDir(); err == nil && dir != "" {
		out = append(out, filepath.Join(dir, "tgdl-server", startupFileName))
	}
	return out
}

// defaultStartupPath is where `tgdl-server config` writes when no file
// exists yet: the user's config folder, which survives updates.
func (e startupEnv) defaultStartupPath() (string, error) {
	if explicit := strings.TrimSpace(e.getenv("TGDL_CONFIG")); explicit != "" {
		return explicit, nil
	}
	dir, err := e.configDir()
	if err != nil || dir == "" {
		return "", errors.New("no user config folder; set TGDL_CONFIG to the settings file path")
	}
	return filepath.Join(dir, "tgdl-server", startupFileName), nil
}

// findStartupFile returns the settings file in use, or "" when there is none.
func (e startupEnv) findStartupFile() (string, error) {
	explicit := strings.TrimSpace(e.getenv("TGDL_CONFIG")) != ""
	for _, path := range e.startupCandidates() {
		if _, err := e.readFile(path); err == nil {
			return path, nil
		} else if !errors.Is(err, fs.ErrNotExist) || explicit {
			return "", fmt.Errorf("startup settings %s: %w", path, err)
		}
	}
	return "", nil
}

// parseStartupFile reads KEY=VALUE lines. Blank lines and # comments are
// skipped, "export " is allowed, and a value may be wrapped in single or
// double quotes. Unknown keys are an error so a typo is not silently lost.
func parseStartupFile(r io.Reader) (map[string]string, error) {
	values := map[string]string{}
	scanner := bufio.NewScanner(r)
	for n := 1; scanner.Scan(); n++ {
		line := strings.TrimSpace(strings.TrimPrefix(scanner.Text(), "\uFEFF"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			return nil, fmt.Errorf("line %d: expected KEY=VALUE", n)
		}
		if !startupKey.MatchString(key) {
			return nil, fmt.Errorf("line %d: %s is not a tgdl-server setting (TGDL_… or PORT)", n, key)
		}
		if key == "TGDL_CONFIG" {
			return nil, fmt.Errorf("line %d: TGDL_CONFIG can only be set in the environment", n)
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' && value[len(value)-1] == '"' || value[0] == '\'' && value[len(value)-1] == '\'') {
			value = value[1 : len(value)-1]
		} else if i := strings.Index(value, " #"); i >= 0 {
			value = strings.TrimSpace(value[:i])
		}
		values[key] = value
	}
	return values, scanner.Err()
}

// loadStartupFile applies the settings file to the process environment
// without overriding variables that are already set. Relative paths in
// TGDL_DATA_DIR, TGDL_DOWNLOADS_DIR and TGDL_LOG_FILE are taken relative to
// the file, so a portable folder can be moved as a whole.
func (e startupEnv) loadStartupFile(setenv func(string, string) error) (string, []string, error) {
	path, err := e.findStartupFile()
	if err != nil || path == "" {
		return "", nil, err
	}
	data, err := e.readFile(path)
	if err != nil {
		return "", nil, fmt.Errorf("startup settings %s: %w", path, err)
	}
	values, err := parseStartupFile(strings.NewReader(string(data)))
	if err != nil {
		return "", nil, fmt.Errorf("startup settings %s: %w", path, err)
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var applied []string
	for _, key := range keys {
		if _, set := e.lookupEnv(key); set {
			continue
		}
		value := values[key]
		if startupPathKey(key) && value != "" && !filepath.IsAbs(value) {
			value = filepath.Join(filepath.Dir(path), value)
		}
		if err := setenv(key, value); err != nil {
			return "", nil, err
		}
		applied = append(applied, key)
	}
	return path, applied, nil
}

func startupPathKey(key string) bool {
	return key == "TGDL_DATA_DIR" || key == "TGDL_DOWNLOADS_DIR" || key == "TGDL_LOG_FILE"
}

// writeStartupFile stores values sorted by key, keeping a short header.
func writeStartupFile(path string, values map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("# tgdl-server startup settings. Environment variables override these.\n")
	b.WriteString("# Edit with: tgdl-server config set KEY=VALUE\n")
	for _, key := range keys {
		value := values[key]
		if strings.ContainsAny(value, " #\"'") {
			value = `"` + value + `"`
		}
		fmt.Fprintf(&b, "%s=%s\n", key, value)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
