package app

import (
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// The page of server logs shows what the server writes to its own output: the
// last lines are kept here, and new ones go to the pages that are open.

const serverLogLines = 2000

type logLine struct {
	TS     int64  `json:"ts"`
	Source string `json:"source"`
	Level  string `json:"level"` // info, warn or error
	Msg    string `json:"msg"`
}

type serverLog struct {
	out  io.Writer
	tell func(logLine)

	mu    sync.Mutex
	part  []byte
	lines []logLine
}

func (l *serverLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	l.part = append(l.part, p...)
	var fresh []logLine
	for {
		text, rest, found := strings.Cut(string(l.part), "\n")
		if !found {
			break
		}
		l.part = []byte(rest)
		if text = strings.TrimSpace(text); text != "" {
			fresh = append(fresh, readLogLine(text))
		}
	}
	l.mu.Unlock()
	l.add(fresh...)
	return l.out.Write(p)
}

func (l *serverLog) add(lines ...logLine) {
	l.mu.Lock()
	l.lines = append(l.lines, lines...)
	if over := len(l.lines) - serverLogLines; over > 0 {
		l.lines = slices.Delete(l.lines, 0, over)
	}
	l.mu.Unlock()
	if l.tell != nil {
		for _, line := range lines {
			l.tell(line)
		}
	}
}

func (l *serverLog) last(level string, limit int) (lines []logLine, total int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	lines = []logLine{}
	for _, line := range l.lines {
		if level == "" || line.Level == level {
			lines = append(lines, line)
		}
	}
	return slices.Clone(lines[max(0, len(lines)-limit):]), len(l.lines)
}

// readLogLine takes where a line comes from off its beginning: "[ai-faces] …"
// or "Alerts: …".
func readLogLine(text string) logLine {
	line := logLine{TS: time.Now().UnixMilli(), Source: "server", Level: logLevel(text), Msg: text}
	if rest, ok := strings.CutPrefix(text, "["); ok {
		if name, after, ok := strings.Cut(rest, "] "); ok && logSource(name) {
			line.Source, line.Msg = strings.ToLower(name), after
		}
	} else if name, after, ok := strings.Cut(text, ": "); ok && logSource(name) {
		line.Source, line.Msg = strings.ToLower(name), after
	}
	return line
}

func logSource(name string) bool {
	return name != "" && len(name) <= 20 && !strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' })
}

func logLevel(text string) string {
	text = strings.ToLower(text)
	has := func(words ...string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(text, w) })
	}
	switch {
	case has("failed", "error", "crash", "panic", "cannot", "could not", "unable to"):
		return "error"
	case has("paused", "unavailable", "skipping", "gave up", "pending", "retry"):
		return "warn"
	}
	return "info"
}

func (a *App) handleLogRecent(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || limit < 1 || limit > serverLogLines {
		limit = serverLogLines
	}
	lines, total := []logLine{}, 0
	if a.log != nil {
		lines, total = a.log.last(r.URL.Query().Get("level"), limit)
	}
	writeJSON(w, http.StatusOK, map[string]any{"bufferSize": serverLogLines, "logs": lines, "total": total})
}
