package main

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/botnick/telegram-media-downloader/core-service/internal/app"
)

func TestTrayStateFollowsTheServer(t *testing.T) {
	cases := []struct {
		s    app.TrayStatus
		want trayState
	}{
		{app.TrayStatus{Engine: "error", Active: 3}, trayError},
		{app.TrayStatus{Engine: "stopped", Queued: 4}, trayStopped},
		{app.TrayStatus{Engine: "running", Paused: true, Active: 1}, trayPaused},
		{app.TrayStatus{Engine: "running", Active: 2}, trayDownloading},
		{app.TrayStatus{Engine: "running", Backfills: 1}, trayMonitoring},
		{app.TrayStatus{Engine: "running", Backups: 1}, trayMonitoring},
		{app.TrayStatus{Engine: "starting"}, trayIdle},
		{app.TrayStatus{Engine: "running"}, trayIdle},
	}
	for _, tc := range cases {
		if got := trayStateOf(tc.s); got != tc.want {
			t.Errorf("%+v: %v, want %v", tc.s, got, tc.want)
		}
	}
}

func TestTrayViewText(t *testing.T) {
	v := buildTrayView(app.TrayStatus{Engine: "running", Active: 3, Queued: 120, BytesPerSecond: 5 << 20, Backfills: 1, Forwards: 2, Backups: 4, Maintenance: true, KeepAwake: true})
	if v.State != trayDownloading {
		t.Fatalf("state %v", v.State)
	}
	if v.Lines[1] != "3 downloading · 120 queued · 5.0 MB/s" {
		t.Errorf("line 1 %q", v.Lines[1])
	}
	if v.Lines[2] != "Backfills 1 · Forwards 2 · Backups 4 · Maintenance running · Keeping the computer awake" {
		t.Errorf("line 2 %q", v.Lines[2])
	}
	if !strings.HasPrefix(v.Tooltip, "tgdl-server · Downloading\n3 downloading") {
		t.Errorf("tooltip %q", v.Tooltip)
	}
	long := buildTrayView(app.TrayStatus{Engine: "error", EngineError: strings.Repeat("database is locked ", 20), Queued: 1 << 30, Active: 1 << 20, BytesPerSecond: 1 << 40})
	if n := utf8.RuneCountInString(long.Tooltip); n > 127 {
		t.Errorf("tooltip has %d characters; Windows shows 127", n)
	}
	if !strings.HasPrefix(long.Lines[0], "Engine error: database is locked") {
		t.Errorf("error line %q", long.Lines[0])
	}
}

func TestTrayIconIsAValidIco(t *testing.T) {
	for s := trayIdle; s <= trayError; s++ {
		ico := trayIcon(s)
		if binary.LittleEndian.Uint16(ico[2:]) != 1 || binary.LittleEndian.Uint16(ico[4:]) != 1 {
			t.Fatalf("%v: not an icon header", s)
		}
		size := binary.LittleEndian.Uint32(ico[14:])
		offset := binary.LittleEndian.Uint32(ico[18:])
		if int(offset+size) != len(ico) {
			t.Fatalf("%v: entry %d+%d, file %d", s, offset, size, len(ico))
		}
		img, err := png.Decode(bytes.NewReader(ico[offset:]))
		if err != nil || img.Bounds().Dx() != 32 {
			t.Fatalf("%v: %v", s, err)
		}
	}
	if bytes.Equal(trayIcon(trayError), trayIcon(trayDownloading)) {
		t.Fatal("states share one icon")
	}
}

func TestTrayURL(t *testing.T) {
	for _, tc := range [][2]string{
		{"", "http://localhost:3000/#/queue"},
		{"0.0.0.0", "http://localhost:3000/#/queue"},
		{"127.0.0.1", "http://127.0.0.1:3000/#/queue"},
		{"::1", "http://[::1]:3000/#/queue"},
	} {
		if got := trayURL(tc[0], 3000, "#/queue"); got != tc[1] {
			t.Errorf("%q: %s", tc[0], got)
		}
	}
}
