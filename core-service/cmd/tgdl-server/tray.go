package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"strings"

	"github.com/botnick/telegram-media-downloader/core-service/internal/app"
)

// Notification-area icon (#139). This file is the platform-neutral part:
// what the icon, tooltip and menu say for a given server status. The
// Windows glue lives in tray_windows.go.

type trayState int

const (
	trayIdle        trayState = iota // engine running, nothing to do
	trayMonitoring                   // engine running, background jobs only
	trayDownloading                  // files are downloading
	trayPaused                       // the download queue is paused
	trayStopped                      // engine stopped
	trayError                        // engine failed
)

func (s trayState) String() string {
	return [...]string{"Idle", "Monitoring", "Downloading", "Paused", "Engine stopped", "Engine error"}[s]
}

// trayView is everything the tray shows.
type trayView struct {
	State   trayState
	Tooltip string    // Windows shows at most 127 characters
	Lines   [3]string // disabled status lines at the top of the menu
	Paused  bool
}

func trayStateOf(s app.TrayStatus) trayState {
	switch {
	case s.Engine == "error":
		return trayError
	case s.Engine == "stopped" || s.Engine == "":
		return trayStopped
	case s.Paused:
		return trayPaused
	case s.Active > 0:
		return trayDownloading
	case s.Backfills > 0 || s.Forwards > 0 || s.Backups > 0 || s.Maintenance || s.Queued > 0:
		return trayMonitoring
	}
	return trayIdle
}

func buildTrayView(s app.TrayStatus) trayView {
	v := trayView{State: trayStateOf(s), Paused: s.Paused}
	downloads := fmt.Sprintf("%d downloading · %d queued", s.Active, s.Queued)
	if s.BytesPerSecond > 0 {
		downloads += " · " + trayRate(s.BytesPerSecond)
	}
	jobs := fmt.Sprintf("Backfills %d · Forwards %d · Backups %d", s.Backfills, s.Forwards, s.Backups)
	var extra []string
	if s.Maintenance {
		extra = append(extra, "Maintenance running")
	}
	if s.KeepAwake {
		extra = append(extra, "Keeping the computer awake")
	}
	state := v.State.String()
	if v.State == trayError && s.EngineError != "" {
		state += ": " + s.EngineError
	}
	v.Lines = [3]string{trayClip(state, 60), downloads, jobs}
	if len(extra) > 0 {
		v.Lines[2] = jobs + " · " + strings.Join(extra, " · ")
	}
	v.Tooltip = trayClip("tgdl-server · "+trayClip(state, 40)+"\n"+downloads+"\n"+jobs, 127)
	return v
}

func trayRate(bps int64) string {
	units := []string{"B/s", "KB/s", "MB/s", "GB/s"}
	f := float64(bps)
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d %s", bps, units[0])
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}

// trayClip shortens s to at most n runes.
func trayClip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// trayColors are the icon dot colours per state.
var trayColors = map[trayState]color.NRGBA{
	trayIdle:        {0x8a, 0x94, 0xa3, 0xff}, // grey
	trayMonitoring:  {0x2a, 0xab, 0xee, 0xff}, // Telegram blue
	trayDownloading: {0x31, 0xb5, 0x45, 0xff}, // green
	trayPaused:      {0xf5, 0xa6, 0x23, 0xff}, // orange
	trayStopped:     {0x5c, 0x64, 0x70, 0xff}, // dark grey
	trayError:       {0xe5, 0x39, 0x35, 0xff}, // red
}

// trayIcon draws a 32×32 icon: a down-arrow on a coloured disc, packed as
// an .ico file with one PNG image (Windows Vista and later).
func trayIcon(state trayState) []byte {
	const size = 32
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	fill := trayColors[state]
	white := color.NRGBA{0xff, 0xff, 0xff, 0xff}
	c := float64(size-1) / 2
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			d := math.Hypot(float64(x)-c, float64(y)-c)
			if d > c+0.5 {
				continue
			}
			px := fill
			// Arrow: a stem and a head pointing down.
			fx, fy := float64(x)-c, float64(y)-c
			stem := math.Abs(fx) <= 2.5 && fy >= -9 && fy <= 2
			head := fy >= 0 && fy <= 8 && math.Abs(fx) <= 8-fy
			bar := fy >= 9.5 && fy <= 11.5 && math.Abs(fx) <= 8
			if stem || head || bar {
				px = white
			}
			if d > c-0.5 { // soft edge
				px.A = uint8(float64(px.A) * (c + 0.5 - d))
			}
			img.SetNRGBA(x, y, px)
		}
	}
	var pngData bytes.Buffer
	_ = png.Encode(&pngData, img)
	var out bytes.Buffer
	// ICONDIR, one ICONDIRENTRY, then the PNG.
	_ = binary.Write(&out, binary.LittleEndian, struct{ Reserved, Type, Count uint16 }{0, 1, 1})
	_ = binary.Write(&out, binary.LittleEndian, struct {
		Width, Height, Colors, Reserved uint8
		Planes, BitCount                uint16
		Size, Offset                    uint32
	}{size, size, 0, 0, 1, 32, uint32(pngData.Len()), 6 + 16})
	out.Write(pngData.Bytes())
	return out.Bytes()
}

// trayURL is the dashboard address the tray opens.
func trayURL(bindHost string, port int, fragment string) string {
	host := "localhost"
	if bindHost != "" && bindHost != "0.0.0.0" && bindHost != "::" {
		host = bindHost
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
	}
	return fmt.Sprintf("http://%s:%d/%s", host, port, fragment)
}

// trayControls connects the icon to the running server.
type trayControls struct {
	app           *app.App
	bindHost      string
	port          int
	downloadsDir  string
	logFile       string
	quit          func() // graceful shutdown
	restartServer func() // shut down, then start this program again
}

// autostartCommandLine handles `tgdl-server autostart on|off|status`.
func autostartCommandLine(args []string, stdout, stderr io.Writer) int {
	sub := "status"
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	switch sub {
	case "status":
		if !trayAvailable {
			_, _ = fmt.Fprintln(stderr, errTrayUnsupportedText)
			return 1
		}
		state := "off"
		if autostartEnabled() {
			state = "on"
		}
		_, _ = fmt.Fprintf(stdout, "Start with Windows: %s\n", state)
		return 0
	case "on", "off":
		if err := setAutostart(sub == "on"); err != nil {
			_, _ = fmt.Fprintln(stderr, err)
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "Start with Windows: %s\n", sub)
		return 0
	}
	_, _ = io.WriteString(stderr, "usage: tgdl-server autostart [status | on | off]\n")
	return 2
}

const errTrayUnsupportedText = "the notification-area icon and Start with Windows are only available on Windows"
