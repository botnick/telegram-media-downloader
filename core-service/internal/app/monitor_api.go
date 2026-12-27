package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/engine"
	"github.com/botnick/telegram-media-downloader/core-service/internal/telegram"
	"github.com/botnick/telegram-media-downloader/core-service/internal/ws"
	"github.com/gotd/td/tg"
)

var errNoAPICredentials = errors.New("Telegram API credentials not configured. Add telegram.apiId and telegram.apiHash in Settings first.")
var errNoAccounts = errors.New("No Telegram accounts loaded. Add one in Settings → Accounts first.")

func registerMonitorRoutes(mux *http.ServeMux, a *App) {
	mux.Handle("POST /api/monitor/start", a.requireAdmin(http.HandlerFunc(a.handleMonitorStart)))
	mux.Handle("POST /api/monitor/stop", a.requireAdmin(http.HandlerFunc(a.handleMonitorStop)))
	mux.Handle("POST /api/monitor/restart", a.requireAdmin(http.HandlerFunc(a.handleMonitorRestart)))
}
func (a *App) startMonitor(ctx context.Context) error {
	return a.startTelegramEngine(ctx, true)
}

func (a *App) startTelegramEngine(ctx context.Context, observe bool) error {
	if a.purgePending() {
		return errors.New("a purge must finish before the monitor can start")
	}
	if err := a.accounts.Recover(ctx); err != nil {
		return err
	}
	// Serialize loading and applying the speed with settings saves, so a slow
	// account startup cannot overwrite a newer limit saved by the operator.
	a.configMu.Lock()
	cfg, err := a.config.Load(ctx)
	if err == nil {
		a.applyDownloadSettings(cfg)
	}
	a.configMu.Unlock()
	if err != nil {
		return err
	}
	api, _ := cfg["telegram"].(map[string]any)
	appID := int(number(api["apiId"], 0))
	appHash := strings.TrimSpace(toString(api["apiHash"]))
	if appID <= 0 || appHash == "" {
		return errNoAPICredentials
	}
	proxy, err := telegram.ParseProxy(cfg["proxy"])
	if err != nil {
		return err
	}
	saved, err := telegram.SavedSessions(a.dataDir)
	if err != nil {
		return err
	}
	if len(saved) == 0 {
		return errNoAccounts
	}
	secret, err := os.ReadFile(filepath.Join(a.dataDir, "secret.key"))
	if err != nil {
		return fmt.Errorf("read Telegram session encryption secret: %w", err)
	}
	if len(strings.TrimSpace(string(secret))) == 0 {
		return errors.New("Telegram session encryption secret is empty")
	}
	names := map[string]string{}
	if accounts, ok := cfg["accounts"].([]any); ok {
		for _, raw := range accounts {
			if account, ok := raw.(map[string]any); ok {
				names[toString(account["id"])] = toString(account["name"])
			}
		}
	}
	specs := make([]engine.AccountConfig, 0, len(saved))
	for _, saved := range saved {
		specs = append(specs, engine.AccountConfig{ID: saved.ID, Name: names[saved.ID], Telegram: telegram.GotdConfig{AppID: appID, AppHash: appHash, Proxy: proxy, SessionPath: saved.NativePath, EncryptedSessionPath: saved.ImportPath, SessionSecret: strings.TrimSpace(string(secret))}})
	}
	download, _ := cfg["download"].(map[string]any)
	// 2.x's adaptive downloader: start at "concurrent", grow to maxConcurrency
	// while the queue is long, shrink to minConcurrency when idle or flooded.
	scaler := objectAt(cfg, "advanced", "downloader")
	a.monitor.SetScaling(engine.Scaling{
		Min:      int(number(scaler["minConcurrency"], 3)),
		Max:      int(number(scaler["maxConcurrency"], 20)),
		Interval: time.Duration(number(scaler["scalerIntervalSec"], 5) * float64(time.Second)),
	})
	if !observe {
		return a.monitor.StartJobs(ctx, a.ctx, specs, int(number(download["concurrent"], 10)), int(number(download["retries"], 5)))
	}
	return a.monitor.Start(ctx, a.ctx, specs, int(number(download["concurrent"], 10)), int(number(download["retries"], 5)))
}

func (a *App) applyDownloadSettings(cfg map[string]any) {
	download, _ := cfg["download"].(map[string]any)
	// Old configurations may contain null/string values. Keep their unlimited
	// meaning, and bound conversion before handing an integer to the engine.
	n := number(download["maxSpeed"], 0)
	if n < 0 || n > 1<<53-1 {
		n = 0
	}
	a.monitor.SetMaxSpeed(int64(n))
	a.monitor.SetSchedule(scheduleFromConfig(download))
	a.applyDiskGuard(download) // #147 low-disk pause (disk_guard.go)
	// #149 download route: auto, media or regular (telegram/attachment.go).
	route, _ := download["route"].(string)
	telegram.SetDownloadRoute(route)
}

// scheduleFromConfig reads download.schedule (#140). Missing or invalid
// values keep the queue order.
func scheduleFromConfig(download map[string]any) engine.Schedule {
	raw, _ := download["schedule"].(map[string]any)
	policy, _ := raw["policy"].(string)
	thresholdMB := number(raw["thresholdMB"], 50)
	maxWait := number(raw["maxWaitMin"], 120)
	if thresholdMB < 0 || thresholdMB > 1<<20 {
		thresholdMB = 50
	}
	if maxWait < 0 || maxWait > 7*24*60 {
		maxWait = 120
	}
	schedule := engine.Schedule{
		Policy:         policy,
		ThresholdBytes: int64(thresholdMB * 1024 * 1024),
		MaxWait:        time.Duration(maxWait * float64(time.Minute)),
	}
	if hours, _ := raw["hours"].(map[string]any); hours["enabled"] == true && validateHours(hours) == "" {
		schedule.From, _ = clockMinutes(hours["from"])
		schedule.To, _ = clockMinutes(hours["to"])
		schedule.Zone, _ = time.LoadLocation(toString(hours["timezone"]))
	}
	return schedule
}

// clockMinutes reads "HH:MM" as minutes after midnight.
func clockMinutes(value any) (int, bool) {
	text, _ := value.(string)
	t, err := time.Parse("15:04", text)
	return t.Hour()*60 + t.Minute(), err == nil && len(text) == 5
}

func validateHours(value any) string {
	hours, ok := value.(map[string]any)
	if !ok {
		return "download.schedule.hours must be an object"
	}
	if on, present := hours["enabled"]; present {
		if _, ok := on.(bool); !ok {
			return "download.schedule.hours.enabled must be true or false"
		}
	}
	if hours["enabled"] != true {
		return ""
	}
	from, ok := clockMinutes(hours["from"])
	to, okTo := clockMinutes(hours["to"])
	if !ok || !okTo || from == to {
		return "download.schedule.hours needs two different times, written HH:MM"
	}
	zone, _ := hours["timezone"].(string)
	if _, err := time.LoadLocation(zone); err != nil || zone == "" {
		return "download.schedule.hours.timezone is not a known time zone"
	}
	return ""
}
func (a *App) setAutoStart(ctx context.Context, value bool) error {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	cfg, err := a.config.Load(ctx)
	if err != nil {
		return err
	}
	ensureMap(cfg, "monitor")["autoStart"] = value
	return a.config.Save(ctx, cfg)
}
func (a *App) writeMonitorResult(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		switch {
		case errors.Is(err, errNoAPICredentials):
			writeJSON(w, 503, map[string]any{"error": err.Error(), "code": "NO_API_CREDS"})
		case errors.Is(err, errNoAccounts):
			writeJSONError(w, 409, err.Error())
		default:
			writeJSONError(w, 500, err.Error())
		}
		return
	}
	status, err := a.monitor.Status(r.Context())
	if err != nil {
		writeJSONError(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"success": true, "status": status})
}
func (a *App) handleMonitorStart(w http.ResponseWriter, r *http.Request) {
	a.writeMonitorResult(w, r, a.startMonitorDetached(r, false))
}

// startMonitorDetached starts (or restarts) monitoring on the server's own
// context. A start can spend many minutes repairing missed channel history;
// a dashboard request timing out or the tab closing must not cancel it.
// The reply waits up to monitorStartWait, then reports the current state
// (usually "starting"); the dashboard follows monitor_state events.
var monitorStartWait = 20 * time.Second

func (a *App) startMonitorDetached(r *http.Request, restart bool) error {
	done := make(chan error, 1)
	launched := a.launchMaintenance(func() {
		a.monitorOp.Lock()
		defer a.monitorOp.Unlock()
		var err error
		if restart {
			err = a.monitor.Stop(a.ctx)
		}
		if err == nil {
			err = a.startMonitor(a.ctx)
		}
		if err == nil {
			err = a.setAutoStart(a.ctx, true)
		}
		done <- err
	})
	if !launched {
		return errors.New("Server is stopping")
	}
	timer := time.NewTimer(monitorStartWait)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
	case <-r.Context().Done():
	}
	return nil
}
func (a *App) handleMonitorStop(w http.ResponseWriter, r *http.Request) {
	// Cancel first so an operator can stop an in-progress startup promptly.
	err := a.monitor.StopObserving(r.Context())
	a.monitorOp.Lock()
	defer a.monitorOp.Unlock()
	// A concurrent start may still have been preparing settings when the first
	// cancellation ran. Serialize a second stop after that preparation finishes.
	if err == nil {
		err = a.monitor.StopObserving(r.Context())
	}
	if err == nil {
		err = a.setAutoStart(r.Context(), false)
	}
	a.writeMonitorResult(w, r, err)
}
func (a *App) handleMonitorRestart(w http.ResponseWriter, r *http.Request) {
	a.writeMonitorResult(w, r, a.startMonitorDetached(r, true))
}
func (a *App) ingestWork(ctx context.Context, work *engine.Work, message *tg.Message, transport telegram.MediaDownloader) error {
	return a.ingestWorkWithForward(ctx, work, message, transport, nil)
}

func (a *App) ingestWorkWithForward(ctx context.Context, work *engine.Work, message *tg.Message, transport telegram.MediaDownloader, directForward func(context.Context, telegram.ForwardMessageRequest) error) error {
	cfg, err := a.config.Load(ctx)
	if err != nil {
		return err
	}
	allowed := false
	var chat map[string]any
	for _, group := range configuredGroupList(cfg) {
		if toString(group["id"]) == work.GroupID {
			chat = group
			pin := toString(group["monitorAccount"])
			allowed = (group["enabled"] == true || work.Origin == "history" || work.Origin == "url" || work.Origin == "stories") && group["suspended"] != true && !chatCompleted(group) && (pin == "" || pin == work.AccountID)
			break
		}
	}
	if !allowed {
		return engine.ErrFiltered
	}
	// Size limits (#131) and rules saved after an item was queued still apply.
	if work.Origin == "live" || work.Origin == "history" {
		if media, err := telegram.MessageAttachment(message); err == nil && (oversized(cfg, media.FilterKey(), media, work.GroupID) || a.rulesReject(ctx, chat, work.AccountID, media, message) != "") {
			return engine.ErrFiltered
		}
	}
	if work.Origin == "live" || work.Origin == "history" {
		if settings, accountID, mode := scanRouteSettings(cfg, work.GroupID); mode == "direct" || mode == "both" {
			if err := a.queueDirectScan(ctx, work.GroupID, work.GroupName, accountID, settings, cfg, message); err != nil {
				return err
			}
			if mode == "direct" {
				return nil
			}
		}
	}
	if work.Origin == "url" || work.Origin == "stories" {
		_, allowed, err = a.monitorFilterConfig(engine.WithOrigin(ctx, work.Origin), cfg, work.AccountID, message, nil)
		if err != nil {
			return err
		}
		if !allowed {
			return engine.ErrFiltered
		}
	}
	_, err = a.ingestTelegramWithForward(ctx, message, work.GroupID, work.GroupName, work.AccountID, transport, directForward)
	return err
}
func (a *App) monitorEvent(state string, err error) {
	var cause any
	if err != nil {
		cause = err.Error()
	}
	a.hub.Broadcast(ws.Event{Type: "monitor_state", Flat: true, Payload: map[string]any{"state": state, "error": cause}})
	if a.output != nil && state != "starting" {
		if err != nil {
			fmt.Fprintf(a.output, "Monitor %s: %v\n", state, err)
		} else {
			fmt.Fprintf(a.output, "Monitor %s\n", state)
		}
	}
	switch state {
	case "running":
		a.restartMu.Lock()
		a.monitorRunningSince = time.Now()
		a.restartMu.Unlock()
		select {
		case a.forwards <- struct{}{}:
		default:
		}
	case "error":
		a.scheduleMonitorRestart()
	}
}

// Delays before restarting a monitor that stopped on an error while it is
// meant to run (autoStart). A channel gap ("requires history recovery") is
// repaired by the next start, so the first retry comes quickly; repeated
// failures back off to 5 minutes. A run that lasted 10 minutes resets it.
var monitorRestartDelays = []time.Duration{5 * time.Second, 30 * time.Second, time.Minute, 5 * time.Minute}

func (a *App) scheduleMonitorRestart() {
	a.restartMu.Lock()
	if a.restartPending {
		a.restartMu.Unlock()
		return
	}
	if !a.monitorRunningSince.IsZero() && time.Since(a.monitorRunningSince) > 10*time.Minute {
		a.restartAttempt = 0
	}
	a.monitorRunningSince = time.Time{}
	delay := monitorRestartDelays[min(a.restartAttempt, len(monitorRestartDelays)-1)]
	a.restartAttempt++
	a.restartPending = true
	a.restartMu.Unlock()
	launched := a.launchMaintenance(func() {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-a.ctx.Done():
			return
		case <-timer.C:
		}
		a.restartMu.Lock()
		a.restartPending = false
		a.restartMu.Unlock()
		a.monitorOp.Lock()
		retry := false
		if a.monitorShouldRestart() {
			if err := a.startMonitor(a.ctx); err != nil && a.ctx.Err() == nil {
				if a.output != nil {
					fmt.Fprintf(a.output, "Monitor restart failed: %v\n", err)
				}
				retry = true
			}
		}
		a.monitorOp.Unlock()
		if retry {
			a.scheduleMonitorRestart()
		}
	})
	if !launched {
		a.restartMu.Lock()
		a.restartPending = false
		a.restartMu.Unlock()
	}
}

// monitorShouldRestart: the operator left monitoring on and it is still
// stopped on an error (not stopped by hand or already running again).
func (a *App) monitorShouldRestart() bool {
	cfg, err := a.config.Load(a.ctx)
	if err != nil {
		return false
	}
	monitor, _ := cfg["monitor"].(map[string]any)
	if monitor["autoStart"] != true {
		return false
	}
	status, err := a.monitor.Status(a.ctx)
	return err == nil && (status["state"] == "error" || status["state"] == "stopped")
}
