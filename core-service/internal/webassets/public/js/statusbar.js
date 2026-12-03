// Sticky status bar — runtime state, queue, active workers, disk usage, WS link.

import { api } from './api.js';
import { ws } from './ws.js';
import { formatBytes, showToast } from './utils.js';
import { t as i18nT, tf as i18nTf } from './i18n.js';
import { subscribe as subscribeMonitorStatus } from './monitor-status.js';
import { openSheet, confirmSheet } from './sheet.js';

const $ = (id) => document.getElementById(id);

function applyState(state) {
    const dot = $('status-dot');
    const lbl = $('status-state');
    const map = {
        running: { color: 'bg-tg-green', text: i18nT('status.monitor_running', 'Engine running') },
        starting: { color: 'bg-tg-blue', text: i18nT('status.starting', 'Starting engine…') },
        stopping: { color: 'bg-tg-orange', text: i18nT('status.stopping', 'Stopping all work…') },
        stopped: { color: 'bg-gray-500', text: i18nT('status.idle', 'Engine stopped') },
        error: { color: 'bg-tg-red', text: i18nT('status.error', 'Engine error') },
    };
    const m = map[state] || map.stopped;
    if (dot) dot.className = `w-2 h-2 rounded-full ${m.color}`;
    if (lbl) lbl.textContent = m.text;
    const running = ['running', 'starting', 'reconnecting'].includes(state);
    document.querySelectorAll('[data-monitor-action]').forEach((button) => {
        const action = button.dataset.monitorAction;
        const visible = action === 'start' ? ['stopped', 'error'].includes(state) :
            action === 'stop' ? running : action === 'restart' && state === 'running';
        button.classList.toggle('hidden', !visible);
        button.disabled = ['starting', 'stopping', 'reconnecting'].includes(state);
    });
    const pillEl = $('engine-status-pill');
    if (pillEl) {
        pillEl.dataset.state = state || 'stopped';
        const pillLbl = pillEl.querySelector('.engine-status-label');
        if (pillLbl) pillLbl.textContent = m.text;
        pillEl.setAttribute(
            'aria-label',
            i18nTf('header.engine_state', { state: m.text }, `Engine: ${m.text} · open controls`),
        );
        pillEl.title = i18nTf(
            'header.engine_state',
            { state: m.text },
            `Engine: ${m.text} · open controls`,
        );
    }
}

function applyMonitor(mon) {
    if (!mon) return;
    applyState(mon.state);
    const q = $('status-queue');
    if (q) q.textContent = mon.queue ?? 0;
    const a = $('status-active');
    if (a) a.textContent = mon.active ?? 0;
    const b = $('status-backfill');
    if (b && mon.backfill != null) b.textContent = mon.backfill;
    const f = $('status-forward');
    if (f && mon.forward != null) f.textContent = mon.forward;
    // Bottom-nav engine badge — surface "there's something happening on
    // the Engine page" without forcing the user to navigate there. The
    // Queue page chips use this same snapshot for their global job counts.
    const navBadge = $('engine-nav-badge');
    if (navBadge) {
        const total = (Number(mon.queue) || 0) + (Number(mon.active) || 0);
        if (total > 0) {
            navBadge.textContent = total > 99 ? '99+' : String(total);
            navBadge.classList.remove('hidden');
        } else {
            navBadge.classList.add('hidden');
        }
    }
}

function _applyStatsToBar(stats) {
    if (!stats) return;
    // A field missing from the payload keeps its last value: the periodic
    // `stats_push` carries files + disk only, and used to reset the chat
    // count to 0.
    const f = $('status-files');
    if (f && stats.totalFiles != null) f.textContent = Number(stats.totalFiles).toLocaleString();
    const d = $('status-disk');
    if (d && (stats.diskUsageFormatted || stats.diskUsage != null)) {
        d.textContent = stats.diskUsageFormatted || formatBytes(stats.diskUsage || 0);
    }
    const g = $('status-groups');
    if (g && stats.totalGroups != null) g.textContent = stats.totalGroups;
}

async function refreshStats() {
    try {
        const stats = await api.get('/api/stats').catch(() => null);
        _applyStatsToBar(stats);
    } catch {
        /* keep last values */
    }
}

async function paintVersion() {
    const el = $('status-version');
    if (!el) return;
    try {
        const r = await api.get('/api/version').catch(() => null);
        if (!r) return;
        const short = r.commit && r.commit !== 'dev' ? r.commit : 'dev';
        // v2.2.0 · a1b2c3d   ← compact, mono, click → repo
        el.textContent = `v${r.version} · ${short}`;
        if (r.builtAt) {
            const d = new Date(r.builtAt);
            if (!isNaN(d)) el.title = `built ${d.toLocaleString()} · commit ${r.commit}`;
        }
        // Pin the link to the actual commit on GitHub when we have a real SHA.
        if (r.commit && r.commit !== 'dev') {
            el.href = `https://github.com/botnick/telegram-media-downloader/commit/${r.commit}`;
        }
    } catch {
        /* best-effort cosmetic */
    }
}

// Update-check: poll /api/version/check (server-cached at 6 h) and surface a
// "vX.Y.Z" pill next to the version chip if a newer GitHub release exists.
// Per-version dismissal lives in localStorage so we don't nag forever; a
// per-session toast fires once so the user notices even if the chip is off-
// screen on a narrow viewport. Cosmetic — fail-soft on every error path.
const UPDATE_DISMISS_KEY = 'tgdl.update.dismissed';
const UPDATE_TOASTED_KEY = 'tgdl.update.toasted';
async function paintUpdateBadge() {
    const badge = $('status-update-badge');
    const dismiss = $('status-update-dismiss');
    if (!badge) return;
    const hide = () => {
        badge.classList.add('hidden');
        if (dismiss) dismiss.classList.add('hidden');
    };
    try {
        const r = await api.get('/api/version/check').catch(() => null);
        if (!r || !r.updateAvailable || !r.latest) {
            hide();
            return;
        }
        if (localStorage.getItem(UPDATE_DISMISS_KEY) === r.latest) {
            hide();
            return;
        }

        const latest = r.latest;
        badge.textContent = `${i18nT('update.available', 'Update available')} → ${latest}`;
        badge.title = i18nT(
            'update.click_to_install',
            'v{version} is out — click for install / release notes',
        ).replace('{version}', latest);
        // Click opens a tiny chooser sheet so admins can pick between
        // one-click install (when configured) and the release-notes link.
        badge.href =
            r.releaseUrl ||
            `https://github.com/botnick/telegram-media-downloader/releases/tag/${latest}`;
        badge.onclick = (e) => {
            e.preventDefault();
            _openUpdateChooser(latest, r.releaseUrl).catch(() => {});
        };
        badge.classList.remove('hidden');
        if (dismiss) {
            dismiss.classList.remove('hidden');
            // Re-bind on every paint since the badge may render different
            // versions over the lifetime of the tab; guard against
            // double-fires from rapid clicks before hide() lands.
            let dismissing = false;
            dismiss.onclick = () => {
                if (dismissing) return;
                dismissing = true;
                try {
                    localStorage.setItem(UPDATE_DISMISS_KEY, latest);
                } catch {
                    /* private mode */
                }
                hide();
            };
        }

        if (sessionStorage.getItem(UPDATE_TOASTED_KEY) !== latest) {
            try {
                sessionStorage.setItem(UPDATE_TOASTED_KEY, latest);
            } catch {
                /* private mode */
            }
            const msg = i18nT('update.toast', 'Update available — {version}').replace(
                '{version}',
                latest,
            );
            showToast(msg, 'info', 6000);
        }
    } catch {
        hide();
    }
}

let _updatePollHandle = null;
let _booted = false;

export function initStatusBar() {
    // Idempotent — a stray double call (hot-reload, recovery flow) would
    // otherwise re-bind every WS handler below and fire each event 2×.
    if (_booted) return;
    _booted = true;

    // Build/version chip — fired once at boot, then on every config_updated
    // (which usually means the SPA was reloaded into a new container).
    paintVersion();
    ws.on('config_updated', paintVersion);

    // Update-check chip — one fetch at boot, refresh every 6 h (server caches).
    paintUpdateBadge();
    if (_updatePollHandle) clearInterval(_updatePollHandle);
    _updatePollHandle = setInterval(paintUpdateBadge, 6 * 60 * 60 * 1000);

    // Monitor state/queue/active: piggy-back on the shared monitor-status
    // poller (one /api/monitor/status fetch, three subscribers).
    subscribeMonitorStatus(applyMonitor);

    // Stats — pure WS push. One HTTP fetch on boot to fill the bar before
    // the first event, then every trigger (download_complete, bulk_delete,
    // file_deleted, purge_all, group_purged, config_updated) lands as a
    // `stats_update` frame with the full payload — no client refetch needed.
    // Server-side debouncing keeps a 50-row bulk delete to a single push.
    refreshStats();
    ws.on('stats_update', (msg) => _applyStatsToBar(msg?.stats || msg?.payload || null));
    // Legacy `stats_push` envelope kept for one release while older server
    // builds in the wild upgrade — harmless on new servers (never fires).
    ws.on('stats_push', (msg) => _applyStatsToBar(msg?.payload || msg?.stats || null));
    ws.on('__ws_open', () => refreshStats());

    // Live cues from the WebSocket
    ws.on('__ws_open', () => {
        const dot = $('status-ws');
        if (dot) dot.className = 'inline-block w-2 h-2 rounded-full bg-tg-green mr-1';
    });
    ws.on('__ws_close', () => {
        const dot = $('status-ws');
        if (dot) dot.className = 'inline-block w-2 h-2 rounded-full bg-tg-red mr-1';
    });
    // Surface a one-time toast + offer manual retry when ws.js gives up
    // after MAX_ATTEMPTS_BEFORE_PAUSE so the user isn't left looking at a
    // dead red dot with no way to recover other than F5.
    ws.on('__ws_giveup', () => {
        const dot = $('status-ws');
        if (dot) {
            dot.className = 'inline-block w-2 h-2 rounded-full bg-tg-orange mr-1 cursor-pointer';
            dot.title = i18nT('ws.giveup_retry', 'Connection lost — click to retry');
            dot.onclick = () => {
                dot.className = 'inline-block w-2 h-2 rounded-full bg-gray-500 mr-1';
                dot.onclick = null;
                ws.retry();
            };
        }
        showToast(
            i18nT('ws.giveup', 'Lost connection to server — click WS dot to retry.'),
            'warning',
            8000,
        );
    });
    ws.on('monitor_state', (m) => applyState(m.state));
    for (const [id, action, toastKey, fallback, kind] of [
        ['monitor-start-btn', 'start', 'toast.monitor_started', 'Monitor started', 'success'],
        ['monitor-restart-btn', 'restart', 'toast.monitor_restarted', 'Monitor restarted', 'success'],
        ['monitor-stop-btn', 'stop', 'toast.monitor_stopped', 'Monitor stopped', 'info'],
    ]) {
        $(id)?.addEventListener('click', async () => {
            const button = $(id);
            button.disabled = true;
            try {
                const result = await api.post(`/api/monitor/${action}`);
                applyMonitor(result.status);
                showToast(i18nT(toastKey, fallback), kind);
            } catch (error) {
                showToast(error?.data?.error || error?.message || `${fallback} failed`, 'error');
            } finally {
                button.disabled = false;
            }
        });
    }
    // No per-event refetch: queue / active counters ride the 3 s
    // `monitor_status_push` and file / disk / group counters ride the
    // server's debounced `stats_update` push (both wired above). The old
    // listener refetched /api/monitor/status + /api/stats on every
    // download_complete / file_deleted — a request flood during backfills.

    // Auto-update — server fires this right BEFORE watchtower kills the
    // container. We surface a full-screen overlay so the operator knows
    // the disconnect that's about to happen is intentional, not a crash.
    // The browser's WS reconnect loop handles getting back in once the
    // new image is up; on reconnect we sniff the version and reload to
    // pick up the new SPA bundle.
    ws.on('update_started', () => _showUpdateOverlay());
    // The autoUpdate JobTracker emits `update_done` when its runFn settles.
    // Success path: the route already broadcast `update_started`, the
    // overlay is up, and the imminent WS disconnect + reload handler
    // will tear it down. Error path: runAutoUpdate() threw mid-pipeline
    // (snapshot failed, watchtower auth rejected, etc.) — surface the
    // structured error code via the dedicated translation key so the
    // operator gets a concrete fix instead of the raw exception text.
    ws.on('update_done', (m) => {
        if (!m?.error) return;
        // Pre-flight failure path — the overlay may already be up
        // (broadcast happens before the work). Tear it down + clear the
        // stall timer defensively.
        _hideUpdateOverlay();
        const code = m.error_code || m.code || null;
        // Dedicated translation per error code; falls back to the raw
        // server message when the code is unknown / new.
        const codeKey = code ? `update.error.${code}` : null;
        const translated = codeKey ? i18nT(codeKey, '') : '';
        const detail = translated && translated !== codeKey ? translated : m.error;
        showToast(
            i18nTf('update.failed', { msg: detail }, `Update failed: ${detail}`),
            'error',
            8000,
        );
    });
    let _versionAtBoot = null;
    api.get('/api/version')
        .then((r) => {
            _versionAtBoot = r?.version || null;
        })
        .catch(() => {});
    ws.on('__ws_open', async () => {
        // Only check after a real reconnect (we have the boot version
        // cached). If the version changed we reload — the new SPA bundle
        // is live in the new container.
        if (!_versionAtBoot) return;
        try {
            const r = await api.get('/api/version');
            if (r?.version && r.version !== _versionAtBoot) {
                showToast(
                    i18nTf(
                        'update.completed',
                        { version: r.version },
                        `Updated to v${r.version} — reloading`,
                    ),
                    'success',
                    3000,
                );
                setTimeout(() => location.reload(), 1500);
            }
        } catch {
            /* ignore — overlay will time out */
        }
    });
}

// ---- Update chooser sheet --------------------------------------------------
//
// Triggered by clicking the "Update available" pill. Two paths:
//   1. Install update — calls /api/update if the watchtower sidecar is up,
//                        otherwise opens a help section explaining how to
//                        enable the auto-update profile.
//   2. View release notes — opens the GitHub release page in a new tab.

export async function _openUpdateChooser(latest, releaseUrl) {
    let status = { available: false };
    try {
        status = await api.get('/api/update/status');
    } catch {
        /* ignore */
    }

    const installButtonHtml = status.available
        ? `<button id="upd-install-btn" class="tg-btn w-full flex items-center justify-center gap-2">
              <i class="ri-download-cloud-2-line"></i><span>${i18nTf(
                  'update.install_now',
                  { version: latest },
                  `Install v${latest}`,
              )}</span>
           </button>`
        : `<button class="tg-btn-secondary w-full flex items-center justify-center gap-2 opacity-60 cursor-not-allowed" disabled
                   title="${
                       !status.inDocker
                           ? i18nT('update.not_docker', 'Auto-update only works inside Docker.')
                           : i18nT(
                                 'update.no_watchtower',
                                 'Watchtower sidecar is not configured. Set WATCHTOWER_HTTP_API_TOKEN in .env and run docker compose up -d.',
                             )
}">
              <i class="ri-download-cloud-2-line"></i><span>${i18nT('update.install_disabled', 'Install (unavailable)')}</span>
           </button>`;

    const helpHtml = !status.available
        ? `<div class="mt-3 p-3 rounded-lg bg-tg-bg/40 border border-tg-border/40 text-xs text-tg-textSecondary">
            ${
                !status.inDocker
                    ? i18nT(
                          'update.help_not_docker',
                          'This server runs outside Docker, so it cannot replace itself. To update the native server: open the release page below, download the archive for your system (for example tgdl-server-vX-windows-amd64.tar.gz), stop the server, replace tgdl-server (tgdl-server.exe on Windows) with the one in the archive, and start it again. Your data folder is kept. With a git checkout launcher (runner.sh, run_safe.bat, npm start, PM2), run git pull and restart instead.',
                      )
                    : i18nT(
                          'update.help_no_watchtower_html',
                          'To enable: <code>docker compose up -d</code> after setting <code>WATCHTOWER_HTTP_API_TOKEN</code> in <code>.env</code>. See <code>docker-compose.yml</code> for the full setup.',
                      )
            }
        </div>`
        : '';

    const sheet = openSheet({
        title: i18nTf('update.sheet_title', { version: latest }, `Update available — v${latest}`),
        size: 'sm',
        content: `
            <p class="text-xs text-tg-textSecondary mb-3">${i18nT(
                'update.sheet_help',
                'Installing pulls the new image and recreates this container. Your data volume and config are preserved; the SQLite database is snapshotted to data/backups/ first. The dashboard reconnects automatically once the new container passes its healthcheck.',
            )}</p>
            <div class="space-y-2">
                ${installButtonHtml}
                <a class="tg-btn-secondary w-full flex items-center justify-center gap-2"
                   href="${releaseUrl || `https://github.com/botnick/telegram-media-downloader/releases/tag/${latest}`}"
                   target="_blank" rel="noopener">
                    <i class="ri-github-line"></i><span>${i18nT('update.view_release', 'View release notes')}</span>
                </a>
            </div>
            ${helpHtml}`,
    });

    const installBtn = sheet?.body?.querySelector('#upd-install-btn');
    if (installBtn) {
        installBtn.addEventListener('click', async () => {
            const ok = await confirmSheet({
                title: i18nT('update.confirm_title', 'Install update now?'),
                body: i18nT(
                    'update.confirm_body',
                    'The dashboard will go offline briefly while the new image swaps in (~30 seconds). This page will reconnect automatically.',
                ),
                confirmText: i18nT('update.confirm_btn', 'Install update'),
            });
            if (!ok) return;
            installBtn.disabled = true;
            installBtn.innerHTML = `<i class="ri-loader-4-line animate-spin"></i><span>${i18nT('update.starting', 'Starting…')}</span>`;
            try {
                await api.post('/api/update', {});
                _showUpdateOverlay();
                sheet?.close?.();
            } catch (e) {
                installBtn.disabled = false;
                installBtn.innerHTML = `<i class="ri-download-cloud-2-line"></i><span>${i18nTf(
                    'update.install_now',
                    { version: latest },
                    `Install v${latest}`,
                )}</span>`;
                showToast(e?.data?.error || e.message || 'Update failed', 'error');
            }
        });
    }
}

// ---- Full-screen "Updating…" overlay --------------------------------------
//
// Shown while the new container is being pulled / started. Covers the
// entire viewport so the operator doesn't poke at a stale UI mid-swap.
// Auto-removed when the WS reconnects to the new container (the
// reconnect handler above reloads the page if the version changed).
// Past the stall window we render a "stalled" panel so the user can
// dismiss instead of staring at an indefinite spinner.
//
// Window defaults to 120 s (covers slow image pulls on thin home
// connections) and is overridable via UPDATE_OVERLAY_STALL_MS on the
// server, which surfaces the value via /api/update/status. The SPA
// fetches it lazily on first overlay show.
const UPDATE_OVERLAY_STALL_DEFAULT_MS = 120_000;
let _updateStallTimer = null;
let _overlayStallMs = UPDATE_OVERLAY_STALL_DEFAULT_MS;
let _overlayStallFetched = false;
async function _ensureOverlayStallMs() {
    if (_overlayStallFetched) return _overlayStallMs;
    _overlayStallFetched = true;
    try {
        const s = await api.get('/api/update/status').catch(() => null);
        if (s && Number.isFinite(s.overlayStallMs) && s.overlayStallMs > 0) {
            _overlayStallMs = s.overlayStallMs;
        }
    } catch {
        /* keep default */
    }
    return _overlayStallMs;
}

function _showUpdateOverlay() {
    if (document.getElementById('tgdl-update-overlay')) return;
    const div = document.createElement('div');
    div.id = 'tgdl-update-overlay';
    div.style.cssText = `
        position: fixed; inset: 0; z-index: 100000;
        background: rgba(15, 23, 42, 0.92);
        display: flex; align-items: center; justify-content: center;
        backdrop-filter: blur(4px); -webkit-backdrop-filter: blur(4px);
    `;
    div.innerHTML = `
        <div data-overlay-stage="updating" style="text-align: center; color: #E2E8F0; max-width: 440px; padding: 32px;">
            <div style="display: inline-block; width: 48px; height: 48px; border: 4px solid rgba(255,255,255,0.18); border-top-color: #2AABEE; border-radius: 50%; animation: tgdl-spin 1s linear infinite; margin-bottom: 20px;"></div>
            <h2 style="font-size: 18px; font-weight: 600; margin-bottom: 8px;">${i18nT('update.overlay_title', 'Updating…')}</h2>
            <p style="font-size: 13px; opacity: 0.8; line-height: 1.5;">${i18nT(
                'update.overlay_body',
                'Pulling the new image and restarting the container. The dashboard will reconnect automatically once the new version passes its healthcheck.',
            )}</p>
        </div>
        <style>@keyframes tgdl-spin { to { transform: rotate(360deg); } }</style>`;
    document.body.appendChild(div);

    if (_updateStallTimer) clearTimeout(_updateStallTimer);
    // Fire the stall timer using whatever value we already have; if the
    // server's value differs and arrives mid-flight, reset.
    _updateStallTimer = setTimeout(() => {
        _renderUpdateOverlayStalled();
    }, _overlayStallMs);
    _ensureOverlayStallMs().then((ms) => {
        if (ms === _overlayStallMs) return;
        if (_updateStallTimer) clearTimeout(_updateStallTimer);
        _updateStallTimer = setTimeout(() => {
            _renderUpdateOverlayStalled();
        }, ms);
    });
}

function _hideUpdateOverlay() {
    if (_updateStallTimer) {
        clearTimeout(_updateStallTimer);
        _updateStallTimer = null;
    }
    const overlay = document.getElementById('tgdl-update-overlay');
    if (overlay) overlay.remove();
}

// The swap took longer than the stall window. Either watchtower failed
// silently after the 200 OK, the new container is failing its
// healthcheck, or the image pull is just slow on a constrained link.
// Replace the spinner with a panel that surfaces the situation honestly
// and gives the operator a way out instead of a forever-spinner.
function _renderUpdateOverlayStalled() {
    const overlay = document.getElementById('tgdl-update-overlay');
    if (!overlay) return;
    overlay.innerHTML = `
        <div data-overlay-stage="stalled" style="text-align: center; color: #E2E8F0; max-width: 480px; padding: 32px;">
            <div style="display: inline-block; width: 48px; height: 48px; border-radius: 50%; background: rgba(245, 158, 11, 0.18); display: inline-flex; align-items: center; justify-content: center; margin-bottom: 20px; font-size: 24px;">⚠</div>
            <h2 style="font-size: 18px; font-weight: 600; margin-bottom: 8px;">${i18nT('update.stalled_title', 'Update appears stalled')}</h2>
            <p style="font-size: 13px; opacity: 0.85; line-height: 1.5; margin-bottom: 20px;">${i18nT(
                'update.stalled_body',
                'The new container has not come online after 2 minutes. Watchtower may be still pulling a slow image, or the new container may be failing its healthcheck. Check `docker logs <watchtower>` and `docker logs <main-container>` for clues.',
            )}</p>
            <div style="display: flex; gap: 8px; justify-content: center;">
                <button id="tgdl-overlay-retry" style="padding: 8px 16px; border-radius: 8px; border: 1px solid rgba(255,255,255,0.2); background: rgba(255,255,255,0.08); color: inherit; cursor: pointer; font-size: 13px;">${i18nT('update.stalled_retry', 'Retry connect')}</button>
                <button id="tgdl-overlay-dismiss" style="padding: 8px 16px; border-radius: 8px; border: 1px solid rgba(255,255,255,0.2); background: transparent; color: inherit; cursor: pointer; font-size: 13px;">${i18nT('update.stalled_dismiss', 'Dismiss')}</button>
            </div>
        </div>`;
    document.getElementById('tgdl-overlay-retry')?.addEventListener('click', () => {
        // Hard reload — same final step the version-change reconnect
        // path takes. If the new container is genuinely up and just had
        // a slow handshake, the reload will land on it.
        window.location.reload();
    });
    document.getElementById('tgdl-overlay-dismiss')?.addEventListener('click', () => {
        _hideUpdateOverlay();
    });
}
