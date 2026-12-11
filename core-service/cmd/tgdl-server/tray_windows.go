//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"fyne.io/systray"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const trayAvailable = true

// startTray shows the notification-area icon until ctx ends. Menu actions
// call back into the running server.
func startTray(ctx context.Context, c trayControls) (func(), error) {
	icons := map[trayState][]byte{}
	for s := trayIdle; s <= trayError; s++ {
		icons[s] = trayIcon(s)
	}
	ready := make(chan struct{})
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		defer close(done)
		systray.Run(func() { trayMenu(ctx, c, icons); close(ready) }, func() {})
	}()
	select {
	case <-ready:
	case <-done:
		return nil, errors.New("the notification-area icon could not be created")
	case <-time.After(10 * time.Second):
		return nil, errors.New("the notification-area icon did not start")
	}
	return func() {
		systray.Quit()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
		}
	}, nil
}

func trayMenu(ctx context.Context, c trayControls, icons map[trayState][]byte) {
	systray.SetIcon(icons[trayStopped])
	systray.SetTitle("tgdl-server")
	systray.SetTooltip("tgdl-server · starting")
	lines := [3]*systray.MenuItem{}
	for i := range lines {
		lines[i] = systray.AddMenuItem("", "")
		lines[i].Disable()
	}
	systray.AddSeparator()
	dashboard := systray.AddMenuItem("Open dashboard", "Open the dashboard in the browser")
	queue := systray.AddMenuItem("Download queue", "Open the Queue page")
	backfills := systray.AddMenuItem("History backfills", "Open the backfill page")
	downloads := systray.AddMenuItem("Downloads folder", "Open the downloads folder")
	logs := systray.AddMenuItem("Logs", "Open the log file")
	if c.logFile == "" {
		logs.Hide()
	}
	systray.AddSeparator()
	pause := systray.AddMenuItem("Pause downloads", "Pause or resume the download queue")
	restartEngine := systray.AddMenuItem("Restart engine", "Stop and start monitoring")
	restartServer := systray.AddMenuItem("Restart server", "Shut the server down and start it again")
	systray.AddSeparator()
	autostart := systray.AddMenuItemCheckbox("Start with Windows", "Start tgdl-server with this icon when you sign in", autostartEnabled())
	quit := systray.AddMenuItem("Quit", "Shut the server down")
	systray.SetOnTapped(func() { openTarget(trayURL(c.bindHost, c.port, "")) })

	paused := false
	refresh := func() {
		status, err := c.app.TrayStatus(ctx)
		if err != nil {
			return
		}
		v := buildTrayView(status)
		systray.SetIcon(icons[v.State])
		systray.SetTooltip(v.Tooltip)
		for i, line := range v.Lines {
			lines[i].SetTitle(line)
		}
		paused = v.Paused
		// Pause and resume act on a running engine, as in the dashboard.
		if v.State == trayStopped || v.State == trayError {
			pause.Disable()
		} else {
			pause.Enable()
		}
		if paused {
			pause.SetTitle("Resume downloads")
		} else {
			pause.SetTitle("Pause downloads")
		}
	}
	go func() {
		refresh()
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				refresh()
			case <-dashboard.ClickedCh:
				openTarget(trayURL(c.bindHost, c.port, ""))
			case <-queue.ClickedCh:
				openTarget(trayURL(c.bindHost, c.port, "#/queue"))
			case <-backfills.ClickedCh:
				openTarget(trayURL(c.bindHost, c.port, "#/backfill"))
			case <-downloads.ClickedCh:
				_ = os.MkdirAll(c.downloadsDir, 0o755)
				openTarget(c.downloadsDir)
			case <-logs.ClickedCh:
				openTarget(c.logFile)
			case <-pause.ClickedCh:
				_ = c.app.SetDownloadsPaused(ctx, !paused)
				refresh()
			case <-restartEngine.ClickedCh:
				_ = c.app.RestartEngine()
			case <-restartServer.ClickedCh:
				systray.SetTooltip("tgdl-server · restarting")
				c.restartServer()
			case <-autostart.ClickedCh:
				if err := setAutostart(!autostart.Checked()); err == nil {
					if autostartEnabled() {
						autostart.Check()
					} else {
						autostart.Uncheck()
					}
				}
			case <-quit.ClickedCh:
				systray.SetTooltip("tgdl-server · shutting down")
				c.quit()
			}
		}
	}()
}

func openTarget(target string) {
	if target == "" {
		return
	}
	_ = windows.ShellExecute(0, windows.StringToUTF16Ptr("open"), windows.StringToUTF16Ptr(target), nil, nil, windows.SW_SHOWNORMAL)
}

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const runValue = "tgdl-server"

// autostartCommand is what Windows runs at sign-in: this executable with
// the tray. The settings file supplies everything else.
func autostartCommand() (string, error) {
	// Keep the path as started: resolving links would turn Scoop's
	// apps\tgdl-server\current into a version folder that the next update
	// removes.
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return `"` + exe + `" --tray`, nil
}

func autostartEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(runValue)
	return err == nil && strings.TrimSpace(v) != ""
}

func setAutostart(on bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		if err := k.DeleteValue(runValue); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	cmd, err := autostartCommand()
	if err != nil {
		return err
	}
	return k.SetStringValue(runValue, cmd)
}

var (
	kernel32                  = windows.NewLazySystemDLL("kernel32.dll")
	user32                    = windows.NewLazySystemDLL("user32.dll")
	procGetConsoleWindow      = kernel32.NewProc("GetConsoleWindow")
	procGetConsoleProcessList = kernel32.NewProc("GetConsoleProcessList")
	procShowWindow            = user32.NewProc("ShowWindow")
)

// hideOwnConsole hides the console window when this process opened it
// (double-click, shortcut, sign-in). A console shared with a shell that
// started the server stays visible.
func hideOwnConsole() {
	hwnd, _, _ := procGetConsoleWindow.Call()
	if hwnd == 0 {
		return
	}
	var pids [4]uint32
	n, _, _ := procGetConsoleProcessList.Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	if n != 1 {
		return
	}
	const swHide = 0
	_, _, _ = procShowWindow.Call(hwnd, swHide)
}
