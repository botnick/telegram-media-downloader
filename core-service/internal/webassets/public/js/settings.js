import { deleteNote } from './trash.js';
import { api } from './api.js';
import { showToast, escapeHtml, formatBytes, parseServerTime } from './utils.js';
import * as Notifications from './notifications.js';
import * as Fonts from './fonts.js';
import { ws } from './ws.js';
import { wireJobButton } from './job-buttons.js';

// Tracks whether the font <select> has already had its options +
// change-listener wired this session. Re-populating on every
// loadSettings() open is harmless (sets innerHTML to identical markup)
// but the listener flag prevents stacking duplicate change handlers.
let _fontPickerWired = false;
let _forwardingConfig = {};
import { t as i18nT, tf as i18nTf } from './i18n.js';
import { openSheet, confirmSheet, promptSheet } from './sheet.js';
import { fileTokenQuery } from './media-url.js';

let _sizeExemptGroups = [];
let _sizeGroups = [];
let _sizeGroupsLoad = 0;
let _sizeGroupsPending = false;
let _sizeGroupsFailed = false;
function renderSizeExceptions(force = false) {
    const list = document.getElementById('size-exempt-list');
    const select = document.getElementById('size-exempt-group');
    if (!list || !select) return;
    const name = (id) => _sizeGroups.find((g) => String(g.id) === id)?.name || id;
    list.replaceChildren();
    for (const id of _sizeExemptGroups) {
        const row = document.createElement('div');
        row.className = 'flex items-center justify-between gap-2 text-sm text-tg-text';
        const label = document.createElement('span');
        label.textContent = name(id);
        const remove = document.createElement('button');
        remove.type = 'button';
        remove.textContent = i18nT('settings.size.remove', 'Remove');
        remove.setAttribute('aria-label', `${remove.textContent}: ${name(id)}`);
        remove.onclick = () => {
            _sizeExemptGroups = _sizeExemptGroups.filter((v) => v !== id);
            renderSizeExceptions();
            _scheduleAutoSave();
        };
        row.append(label, remove);
        list.append(row);
    }
    // Do not replace options while the native popup is being used.
    if (!force && document.activeElement === select && select.value) return;
    const selected = select.value;
    select.replaceChildren();
    for (const group of _sizeGroups) {
        const id = String(group.id);
        if (_sizeExemptGroups.includes(id)) continue;
        const option = document.createElement('option');
        option.value = id;
        option.textContent = group.name || id;
        select.append(option);
    }
    const hasGroups = select.options.length > 0;
    if (!hasGroups) {
        const option = document.createElement('option');
        option.value = '';
        option.textContent = _sizeGroupsPending
            ? i18nT('settings.size.groups_loading', 'Loading groups…')
            : _sizeGroupsFailed
                ? i18nT('settings.size.groups_failed', 'Could not load groups; reopen settings to retry')
                : i18nT('settings.size.groups_empty', 'No groups available');
        select.append(option);
    }
    if ([...select.options].some((option) => option.value === selected)) select.value = selected;
    select.disabled = !hasGroups;
    document.getElementById('size-exempt-add').disabled = !hasGroups;
}

// Disk rotation status line under the auto-rotate toggle: current usage
// against the cap and the last sweep that removed files. Refreshed on open
// and after every server-side sweep (disk_rotator_swept).
let _diskRotatorWsWired = false;
function renderDiskRotatorStatus(s) {
    const el = document.getElementById('setting-disk-rotate-status');
    if (!el) return;
    if (!s?.enabled || !(s.capBytes > 0)) {
        el.classList.add('hidden');
        return;
    }
    const parts = [
        i18nTf(
            'settings.disk.rotate_status',
            { used: formatBytes(s.totalBytes || 0), cap: formatBytes(s.capBytes) },
            `Using ${formatBytes(s.totalBytes || 0)} of ${formatBytes(s.capBytes)}.`,
        ),
    ];
    const last = s.last?.lastRotation;
    if (last?.deleted > 0) {
        const when = new Date(last.at).toLocaleString();
        parts.push(
            i18nTf(
                'settings.disk.rotate_last',
                { when, count: last.deleted },
                `Last rotation ${when}: removed ${last.deleted} oldest files.`,
            ),
        );
    }
    if (s.last?.error) {
        parts.push(
            i18nTf('settings.disk.rotate_error', { msg: s.last.error }, `Last sweep failed: ${s.last.error}`),
        );
    }
    el.textContent = parts.join(' ');
    el.classList.remove('hidden');
}

async function refreshDiskRotatorStatus() {
    if (!_diskRotatorWsWired) {
        _diskRotatorWsWired = true;
        ws.on('disk_rotator_swept', () => refreshDiskRotatorStatus());
    }
    try {
        renderDiskRotatorStatus(await api.get('/api/maintenance/disk-rotator/status'));
    } catch {
        renderDiskRotatorStatus(null);
    }
}

export async function loadSettings() {
    try {
        // Guest sessions can't read /api/config (admin-only). Swallow the 403
        // and continue with an empty config — the localStorage-backed Video
        // Player + Appearance + font wiring below still runs, which is the
        // only Settings surface a guest sees anyway.
        const isGuest = typeof document !== 'undefined' && document.body?.dataset?.role === 'guest';
        let config = {};
        if (!isGuest) {
            config = await api.get('/api/config');
        }
        _forwardingConfig = config.forwarding || {};
        // Settings → Dashboard cards (#143) save on their own.
        if (!isGuest) {
            import('./dashboard-prefs.js')
                .then((m) => m.renderDashboardSettings())
                .catch((e) => console.warn('[settings] dashboard prefs', e));
            import('./telegram-alerts.js')
                .then((m) => m.init())
                .catch((e) => console.warn('[settings] telegram alerts', e));
            import('./automations.js')
                .then((m) => m.init())
                .catch((e) => console.warn('[settings] automations', e));
            import('./webhooks.js')
                .then((m) => m.init())
                .catch((e) => console.warn('[settings] webhooks', e));
            import('./speech-settings.js')
                .then((m) => m.init())
                .catch((e) => console.warn('[settings] speech to text', e));
            import('./file-names.js')
                .then((m) => m.init(config.download))
                .catch((e) => console.warn('[settings] file names', e));
            import('./connections.js')
                .then((m) => m.init())
                .catch((e) => console.warn('[settings] browser and apps', e));
            import('./people.js')
                .then((m) => m.init())
                .catch((e) => console.warn('[settings] people', e));
            import('./two-step.js')
                .then((m) => m.init())
                .catch((e) => console.warn('[settings] two-step sign-in', e));
            import('./passkeys.js')
                .then((m) => m.init())
                .catch((e) => console.warn('[settings] passkeys', e));
            import('./assistant-settings.js')
                .then((m) => m.init())
                .catch((e) => console.warn('[settings] AI', e));
            import('./picture-settings.js')
                .then((m) => m.init())
                .catch((e) => console.warn('[settings] text in pictures', e));
        }

        // Defensive: ensure the font picker is populated every time the
        // user opens the Settings page. The boot-time wire in app.js
        // covers the cold-load case but a stale SW cache or a deferred
        // module load could land us here with an empty <select>; re-
        // populating is idempotent (same markup) so it's safe.
        try {
            const fontSelect = document.getElementById('setting-font');
            if (fontSelect) {
                Fonts.populateSelect(fontSelect);
                if (!_fontPickerWired) {
                    fontSelect.addEventListener('change', () => Fonts.applyFont(fontSelect.value));
                    _fontPickerWired = true;
                }
            }
        } catch (e) {
            console.warn('[settings] font picker re-init:', e);
        }

        const bind = (id, val) => {
            const el = document.getElementById(id);
            if (el) el.value = val !== undefined ? val : '';
        };

        const dl = config.download || {};
        const dm = config.diskManagement || {};
        const tg = config.telegram || {};

        bind('setting-concurrent', dl.concurrent);
        document.getElementById('concurrent-value').textContent = dl.concurrent || 3;

        bind('setting-retries', dl.retries);
        document.getElementById('retries-value').textContent = dl.retries || 5;

        const infoFiles = document.getElementById('setting-info-files');
        if (infoFiles) infoFiles.checked = dl.infoFiles === true;
        const skipDupToggle = document.getElementById('setting-skip-duplicates');
        if (skipDupToggle) {
            skipDupToggle.classList.toggle('active', dl.skipDuplicates === true);
            skipDupToggle.onclick = (e) => {
                e.preventDefault();
                skipDupToggle.classList.toggle('active');
            };
        }

        bind('setting-folder-layout', ['chat_type', 'chat_topic_type', 'chat_type_topic'].includes(dl.folderLayout) ? dl.folderLayout : 'chat_type');
        bind('setting-prevent-sleep', ['off', 'jobs', 'always'].includes(dl.preventSleep) ? dl.preventSleep : 'off');
        bindSchedule(dl.schedule);
        bindMinFreeGB(dl.minFreeGB); // #147
        bind('setting-download-route', ['auto', 'media', 'regular'].includes(dl.route) ? dl.route : 'auto'); // #149
        loadPowerStatus();
        bind('setting-path', dl.path || './data/downloads');

        // Max Download Speed — dual-input (numeric value + unit picker)
        // mirroring whatever bytes are stored on disk. 0 / blank = unlimited.
        // Picks the most natural unit on load (don't show "10240 KB/s" when
        // the user typed "10 MB/s"). The hidden #setting-max-speed input
        // gets the raw bytes so the save path's `get('setting-max-speed')`
        // works unchanged.
        const speedHidden = document.getElementById('setting-max-speed');
        const speedValEl = document.getElementById('setting-max-speed-value');
        const speedUnitEl = document.getElementById('setting-max-speed-unit');
        const speedLabel = document.getElementById('speed-value');
        if (speedHidden && speedValEl && speedUnitEl) {
            const bytes = Number(dl.maxSpeed) || 0;
            let unit = 'MB',
                value = '';
            if (bytes > 0) {
                if (bytes >= 1024 * 1024 * 1024) {
                    unit = 'GB';
                    value = +(bytes / 1073741824).toFixed(2);
                } else if (bytes >= 1024 * 1024) {
                    unit = 'MB';
                    value = +(bytes / 1048576).toFixed(2);
                } else {
                    unit = 'KB';
                    value = +(bytes / 1024).toFixed(2);
                }
            }
            speedValEl.value = value === 0 ? '' : String(value);
            speedUnitEl.value = unit;
            const refresh = () => {
                const v = parseFloat(speedValEl.value);
                const u = speedUnitEl.value;
                if (!Number.isFinite(v) || v <= 0) {
                    speedHidden.value = '0';
                    if (speedLabel)
                        speedLabel.textContent = i18nT('settings.download.unlimited', 'Unlimited');
                    return;
                }
                const mult = u === 'GB' ? 1073741824 : u === 'KB' ? 1024 : 1048576;
                speedHidden.value = String(Math.round(v * mult));
                if (speedLabel) speedLabel.textContent = `${v} ${u}/s`;
            };
            speedValEl.addEventListener('input', refresh);
            speedUnitEl.addEventListener('change', refresh);
            refresh();
        }

        // Total disk cap is split into a numeric input + unit dropdown so
        // mobile + desktop users get a real picker instead of a flaky
        // <input list> autocomplete. parseDiskCap() handles legacy strings
        // like "500GB", "1.5 TB", "250 MB", or a bare number (= MB).
        const parsed = parseDiskCap(dm.maxTotalSize);
        const dvEl = document.getElementById('setting-max-disk-value');
        const duEl = document.getElementById('setting-max-disk-unit');
        if (dvEl) dvEl.value = parsed.value;
        if (duEl) duEl.value = parsed.unit;

        // Keep older or custom limits visible and intact when they are not
        // among the preset options, including during an unrelated autosave.
        for (const [id, value] of [['setting-max-video', dm.maxVideoSize], ['setting-max-image', dm.maxImageSize]]) {
            const select = document.getElementById(id);
            if (!select) continue;
            select.querySelector('[data-custom-limit]')?.remove();
            const limit = value == null ? '' : String(value);
            if (limit && !Array.from(select.options).some((option) => option.value === limit)) {
                const option = document.createElement('option');
                option.value = limit;
                option.textContent = limit;
                option.dataset.customLimit = 'true';
                select.append(option);
            }
            select.value = limit;
        }
        _sizeExemptGroups = Array.isArray(dm.sizeLimitExemptGroups)
            ? [...new Set(dm.sizeLimitExemptGroups.filter((id) => typeof id === 'string' && id))] : [];
        _sizeGroups = [];
        _sizeGroupsPending = !isGuest;
        _sizeGroupsFailed = false;
        const sizeSelect = document.getElementById('size-exempt-group');
        if (sizeSelect) sizeSelect.onblur = () => renderSizeExceptions(true);
        renderSizeExceptions(true);
        const addException = document.getElementById('size-exempt-add');
        if (addException) addException.onclick = () => {
            const id = document.getElementById('size-exempt-group')?.value;
            if (id && !_sizeExemptGroups.includes(id)) {
                _sizeExemptGroups.push(id);
                renderSizeExceptions(true);
                _scheduleAutoSave();
            }
        };
        const sizeGroupsLoad = ++_sizeGroupsLoad;
        if (!isGuest) {
            // Only chats configured for downloads can hit a size limit, so the
            // list comes from the saved groups, not a Telegram dialog fetch.
            const byId = new Map();
            const add = (rows) => {
                if (sizeGroupsLoad !== _sizeGroupsLoad || !Array.isArray(rows)) return;
                for (const group of rows) {
                    if (group?.id == null || String(group.id) === '') continue;
                    byId.set(String(group.id), group);
                }
                _sizeGroups = [...byId.values()];
                renderSizeExceptions();
            };
            Promise.allSettled([api.get('/api/groups').then(add)]).then((results) => {
                if (sizeGroupsLoad !== _sizeGroupsLoad) return;
                _sizeGroupsPending = false;
                _sizeGroupsFailed = results.some((r) => r.status === 'rejected');
                renderSizeExceptions();
                if (results.every((r) => r.status === 'rejected')) {
                    showToast(i18nT('groups.load_failed', 'Failed to load dialogs'), 'error');
                }
            });
        }


        // Auto-rotate toggle (deletes oldest unpinned downloads when the cap
        // is exceeded). Toggle is local-state only; the actual sweep cadence
        // is enforced server-side by src/core/disk-rotator.js.
        const rotateToggle = document.getElementById('setting-disk-rotate');
        if (rotateToggle) {
            rotateToggle.classList.toggle('active', dm.enabled === true);
            rotateToggle.onclick = (e) => {
                e.preventDefault();
                rotateToggle.classList.toggle('active');
                const on = rotateToggle.classList.contains('active');
                showToast(
                    on
                        ? i18nT('toast.rotate_on', 'Auto-rotate enabled — save to apply')
                        : i18nT('toast.rotate_off', 'Auto-rotate disabled — save to apply'),
                    on ? 'success' : 'info',
                );
            };
        }
        if (!isGuest) refreshDiskRotatorStatus();

        // Rescue Mode (global default). Per-group rescueMode='auto' inherits
        // from this toggle; 'on'/'off' override locally. Sweep interval is
        // global — there's only one timer per process.
        const rescueCfg = config.rescue || {};
        const rescueDefaultToggle = document.getElementById('setting-rescue-default');
        if (rescueDefaultToggle) {
            rescueDefaultToggle.classList.toggle('active', rescueCfg.enabled === true);
            rescueDefaultToggle.onclick = (e) => {
                e.preventDefault();
                rescueDefaultToggle.classList.toggle('active');
                const on = rescueDefaultToggle.classList.contains('active');
                showToast(
                    on
                        ? i18nT('toast.rescue_default_on', 'Rescue mode default on — save to apply')
                        : i18nT(
                              'toast.rescue_default_off',
                              'Rescue mode default off — save to apply',
                          ),
                    on ? 'success' : 'info',
                );
            };
        }
        bind('setting-rescue-default-hours', rescueCfg.retentionHours ?? 48);
        bind('setting-rescue-sweep-min', rescueCfg.sweepIntervalMin ?? 10);
        // Refresh stats line — fire-and-forget, fail silently if endpoint
        // isn't up yet (settings panel can re-open).
        refreshRescueStats().catch(() => {});

        const dmToggle = document.getElementById('setting-allow-dm');
        if (dmToggle) {
            dmToggle.classList.toggle('active', config.allowDmDownloads === true);
            dmToggle.onclick = () => {
                dmToggle.classList.toggle('active');
            };
        }

        // Video Player preferences. Pure browser-side (localStorage); the
        // viewer module reads the same keys on every clip .load(). One
        // helper covers all the on/off toggles to avoid 5 copies of the
        // same wire-up.
        const wireBoolPref = (toggleId, key, onMsg, offMsg) => {
            const el = document.getElementById(toggleId);
            if (!el) return;
            const refresh = () => el.classList.toggle('active', localStorage.getItem(key) === '1');
            refresh();
            el.onclick = (e) => {
                e.preventDefault();
                const on = localStorage.getItem(key) !== '1';
                try {
                    localStorage.setItem(key, on ? '1' : '0');
                } catch {
                    /* private mode */
                }
                refresh();
                showToast(on ? i18nT(onMsg, onMsg) : i18nT(offMsg, offMsg), 'info');
            };
        };
        wireBoolPref(
            'setting-viewer-autoplay',
            'viewer-autoplay',
            'toast.viewer_autoplay_on',
            'toast.viewer_autoplay_off',
        );
        wireBoolPref(
            'setting-viewer-start-muted',
            'video-muted',
            'toast.viewer_muted_on',
            'toast.viewer_muted_off',
        );
        wireBoolPref(
            'setting-viewer-loop',
            'viewer-loop',
            'toast.viewer_loop_on',
            'toast.viewer_loop_off',
        );
        wireBoolPref(
            'setting-viewer-auto-advance',
            'viewer-auto-advance',
            'toast.viewer_advance_on',
            'toast.viewer_advance_off',
        );
        // Slideshow interval slider — only visible when auto-advance is on.
        const slideshowRow = document.getElementById('slideshow-interval-row');
        const slideshowSlider = document.getElementById('setting-slideshow-sec');
        const slideshowLabel = document.getElementById('slideshow-sec-label');
        const _showSlideshowRow = () => {
            if (slideshowRow) {
                slideshowRow.style.display =
                    localStorage.getItem('viewer-auto-advance') === '1' ? '' : 'none';
            }
        };
        _showSlideshowRow();
        if (slideshowSlider && slideshowLabel) {
            const stored = parseInt(localStorage.getItem('viewer-slideshow-sec'), 10);
            slideshowSlider.value = Number.isFinite(stored) && stored >= 2 ? stored : 5;
            slideshowLabel.textContent = slideshowSlider.value + 's';
            slideshowSlider.oninput = () => {
                slideshowLabel.textContent = slideshowSlider.value + 's';
                localStorage.setItem('viewer-slideshow-sec', slideshowSlider.value);
            };
        }
        // Re-check slideshow row visibility after auto-advance toggle
        const advToggle = document.getElementById('setting-viewer-auto-advance');
        if (advToggle) {
            const orig = advToggle.onclick;
            advToggle.onclick = (e) => {
                if (orig) orig(e);
                setTimeout(_showSlideshowRow, 50);
            };
        }
        // PiP / Speed button visibility — defaults to ON (legacy behaviour).
        // Use inverted-sense keys ('viewer-hide-pip' = '1' → hidden) so
        // existing users who never touched the toggle keep both visible.
        const wireHidePref = (toggleId, key, applyFn, onMsg, offMsg) => {
            const el = document.getElementById(toggleId);
            if (!el) return;
            const refresh = () => el.classList.toggle('active', localStorage.getItem(key) !== '1');
            const apply = () => applyFn(localStorage.getItem(key) !== '1');
            refresh();
            apply();
            el.onclick = (e) => {
                e.preventDefault();
                const visible = localStorage.getItem(key) !== '1';
                try {
                    localStorage.setItem(key, visible ? '1' : '0');
                } catch {}
                refresh();
                apply();
                showToast(visible ? i18nT(offMsg, offMsg) : i18nT(onMsg, onMsg), 'info');
            };
        };
        wireHidePref(
            'setting-viewer-show-pip',
            'viewer-hide-pip',
            (visible) => {
                const b = document.getElementById('video-pip-btn');
                if (b) b.style.display = visible ? '' : 'none';
            },
            'toast.viewer_pip_on',
            'toast.viewer_pip_off',
        );
        wireHidePref(
            'setting-viewer-show-speed',
            'viewer-hide-speed',
            (visible) => {
                const b = document.getElementById('video-settings-btn');
                if (b) b.style.display = visible ? '' : 'none';
            },
            'toast.viewer_speedbtn_on',
            'toast.viewer_speedbtn_off',
        );
        // Seed default ON for double-tap-fullscreen so the toggle reflects
        // the legacy behaviour on first visit. Once set, user clicks
        // toggle as expected.
        if (localStorage.getItem('viewer-dbl-tap-fs') === null) {
            try {
                localStorage.setItem('viewer-dbl-tap-fs', '1');
            } catch {}
        }
        wireBoolPref(
            'setting-viewer-dbl-tap-fs',
            'viewer-dbl-tap-fs',
            'toast.viewer_dbltap_on',
            'toast.viewer_dbltap_off',
        );
        // Resume defaults to ON (legacy behaviour) — store the OPPOSITE
        // sense ('viewer-no-resume' = 1 when disabled) so existing users
        // who never touched the toggle keep their resume behaviour.
        const resumeEl = document.getElementById('setting-viewer-resume');
        if (resumeEl) {
            const KEY = 'viewer-no-resume';
            const refresh = () =>
                resumeEl.classList.toggle('active', localStorage.getItem(KEY) !== '1');
            refresh();
            resumeEl.onclick = (e) => {
                e.preventDefault();
                const wasOn = localStorage.getItem(KEY) !== '1';
                try {
                    localStorage.setItem(KEY, wasOn ? '1' : '0');
                } catch {
                    /* private mode */
                }
                refresh();
                showToast(
                    wasOn
                        ? i18nT('toast.viewer_resume_off', 'Resume disabled')
                        : i18nT('toast.viewer_resume_on', 'Resume enabled'),
                    'info',
                );
            };
        }
        // Default speed — bound directly to the existing video-speed key
        // so changing it here propagates instantly to every player open.
        const speedSel = document.getElementById('setting-viewer-default-speed');
        if (speedSel) {
            const cur = parseFloat(localStorage.getItem('video-speed') || '1');
            speedSel.value = String(Number.isFinite(cur) && cur > 0 ? cur : 1);
            speedSel.onchange = () => {
                try {
                    localStorage.setItem('video-speed', String(parseFloat(speedSel.value) || 1));
                } catch {}
            };
        }
        // Default volume — same pattern, just clamped 0..1.
        const volSlider = document.getElementById('setting-viewer-default-volume');
        const volLabel = document.getElementById('setting-viewer-default-volume-val');
        if (volSlider) {
            const cur = parseFloat(localStorage.getItem('video-volume') || '1');
            const pct = Math.round((Number.isFinite(cur) ? cur : 1) * 100);
            volSlider.value = String(pct);
            if (volLabel) volLabel.textContent = String(pct);
            volSlider.oninput = () => {
                const n = parseInt(volSlider.value, 10);
                if (volLabel) volLabel.textContent = String(n);
                try {
                    localStorage.setItem('video-volume', String(Math.max(0, Math.min(1, n / 100))));
                } catch {}
            };
        }
        // Skip step (left/right arrow seek seconds) + auto-hide controls
        // delay. Both clamp & persist on every input event so the player
        // picks up changes on the very next clip open.
        const wireNumberPref = (id, key, def, min, max) => {
            const el = document.getElementById(id);
            if (!el) return;
            const cur = parseInt(localStorage.getItem(key) || '', 10);
            el.value = String(Number.isFinite(cur) && cur >= min && cur <= max ? cur : def);
            el.oninput = () => {
                const n = Math.max(min, Math.min(max, parseInt(el.value, 10) || def));
                try {
                    localStorage.setItem(key, String(n));
                } catch {}
            };
        };
        wireNumberPref('setting-viewer-skip-step', 'viewer-skip-step', 5, 1, 60);
        wireNumberPref('setting-viewer-hide-delay', 'viewer-hide-delay', 3, 1, 30);

        const notifyToggle = document.getElementById('setting-notifications');
        if (notifyToggle) {
            const refresh = () =>
                notifyToggle.classList.toggle('active', Notifications.isEnabled());
            refresh();
            notifyToggle.onclick = async (e) => {
                e.preventDefault();
                if (Notifications.isEnabled()) {
                    Notifications.disable();
                    showToast(i18nT('toast.notify_disabled', 'Notifications disabled'), 'info');
                } else {
                    const ok = await Notifications.requestEnable();
                    showToast(
                        ok
                            ? i18nT('toast.notify_enabled', 'Notifications enabled')
                            : i18nT('toast.notify_denied', 'Permission denied'),
                        ok ? 'success' : 'error',
                    );
                }
                refresh();
            };
        }

        const httpsToggle = document.getElementById('setting-force-https');
        if (httpsToggle) {
            const refresh = () =>
                httpsToggle.classList.toggle('active', config.web?.forceHttps === true);
            refresh();
            httpsToggle.onclick = async (e) => {
                e.preventDefault();
                const next = !httpsToggle.classList.contains('active');
                // Enabling Force HTTPS without a working TLS cert behind
                // the reverse proxy locks the operator out — the dashboard
                // 308-redirects every request to https:// and the browser
                // can't reach the cert. Confirm sheet on enable, plain
                // toggle on disable (escape hatch should be friction-free).
                if (next) {
                    const ok = await confirmSheet({
                        title: i18nT(
                            'settings.security.force_https_confirm_title',
                            'Enable Force HTTPS?',
                        ),
                        message: i18nT(
                            'settings.security.force_https_confirm_body',
                            'Every HTTP request will 308-redirect to HTTPS. Make sure your reverse proxy has a working TLS cert and TRUST_PROXY=1 is set, otherwise the dashboard becomes unreachable. Localhost is exempt so you can still recover from the host.',
                        ),
                        confirmLabel: i18nT(
                            'settings.security.force_https_confirm_ok',
                            'Enable Force HTTPS',
                        ),
                        danger: true,
                    });
                    if (!ok) return;
                }
                try {
                    await api.post('/api/config', { web: { forceHttps: next } });
                    httpsToggle.classList.toggle('active', next);
                    showToast(
                        next
                            ? i18nT('toast.https_on', 'Force HTTPS enabled')
                            : i18nT('toast.https_off', 'Force HTTPS disabled'),
                        next ? 'success' : 'info',
                    );
                } catch (err) {
                    showToast(
                        i18nTf(
                            'toast.save_failed',
                            { msg: err.message },
                            `Save failed: ${err.message}`,
                        ),
                        'error',
                    );
                }
            };
        }

        setupCspEditor(config);

        const rlToggle = document.getElementById('setting-rate-limit');
        const rlInput = document.getElementById('setting-rate-limit-rpm');
        if (rlToggle && rlInput) {
            const rlCfg = config.web?.rateLimit || {};
            rlToggle.classList.toggle('active', rlCfg.enabled === true);
            rlInput.value = rlCfg.perMinute || 10000;

            const saveRateLimit = async () => {
                const enabled = rlToggle.classList.contains('active');
                const perMinute = Math.max(
                    10,
                    Math.min(1000000, parseInt(rlInput.value, 10) || 10000),
                );
                rlInput.value = perMinute;
                try {
                    await api.post('/api/config', { web: { rateLimit: { enabled, perMinute } } });
                    showToast(
                        enabled
                            ? i18nTf(
                                  'toast.rate_on',
                                  { n: perMinute },
                                  `Rate limit: ${perMinute}/min`,
                              )
                            : i18nT('toast.rate_off', 'Rate limit disabled'),
                        enabled ? 'success' : 'info',
                    );
                } catch (err) {
                    showToast(
                        i18nTf(
                            'toast.save_failed',
                            { msg: err.message },
                            `Save failed: ${err.message}`,
                        ),
                        'error',
                    );
                }
            };

            rlToggle.onclick = (e) => {
                e.preventDefault();
                rlToggle.classList.toggle('active');
                saveRateLimit();
            };
            rlInput.onchange = saveRateLimit;
        }

        // Telegram API: only the apiId is exposed; apiHash is server-only.
        const apiIdEl = document.getElementById('setting-api-id');
        if (apiIdEl) apiIdEl.value = tg.apiId || '';

        // Proxy
        const proxy = config.proxy || {};
        bind('proxy-type', proxy.type || '');
        bind('proxy-host', proxy.host || '');
        bind('proxy-port', proxy.port || '');
        bind('proxy-username', proxy.username || '');
        bind('proxy-secret', proxy.secret || '');
        // The server never returns the password (only `passwordSet`), and
        // saveProxy() leaves it out when the field is blank so the saved
        // one is kept. Placeholder hint:
        const pw = document.getElementById('proxy-password');
        if (pw)
            pw.placeholder = proxy.passwordSet
                ? i18nT('settings.tg_api.saved_placeholder', '(saved — leave blank to keep)')
                : '';
        const apiHashEl = document.getElementById('setting-api-hash');
        if (apiHashEl)
            apiHashEl.placeholder = tg.apiHashSet
                ? i18nT('settings.tg_api.saved_placeholder', '(saved — leave blank to keep)')
                : i18nT('settings.tg_api.id_placeholder', 'From my.telegram.org');

        // Admin-only sub-panels — skip for guest sessions to avoid 403s.
        if (!isGuest) {
            // Accounts list rendered async (independent from main settings load)
            loadAccounts().catch(() => {});

            // Maintenance panel — wire once. Idempotent because loadSettings can
            // run again on config_updated WS events.
            wireMaintenance();

            // Advanced runtime tunables. Every field falls back to the same
            // hardcoded constant the consumer uses, so a missing `advanced` block
            // (older config.json) renders defaults that match current behaviour.
            loadAdvanced(config);
            wireLowResourceProfile();

            // Guest password sub-block (lives inside Dashboard Security).
            wireGuestPassword();

        }
    } catch (e) {
        console.error('Failed to load settings', e);
    }
}


// ---------------------------------------------------------------------------
// Guest password (admin-only sub-block in Dashboard Security)
// ---------------------------------------------------------------------------
let _guestWired = false;
async function wireGuestPassword() {
    const enableToggle = document.getElementById('setting-guest-enabled');
    const setBtn = document.getElementById('guest-set-btn');
    const clearBtn = document.getElementById('guest-clear-btn');
    const pwInput = document.getElementById('setting-guest-password');
    const status = document.getElementById('guest-enable-status');
    if (!enableToggle || !setBtn || !clearBtn || !pwInput) return;

    const refreshStatus = async () => {
        try {
            const ac = await api.get('/api/auth_check');
            const enabled = !!ac?.guestEnabled;
            enableToggle.classList.toggle('active', enabled);
            if (status) {
                status.textContent = enabled
                    ? i18nT(
                          'settings.security.guest_enabled_on',
                          'Enabled — share the guest password with read-only viewers.',
                      )
                    : i18nT(
                          'settings.security.guest_enabled_off',
                          'Disabled — set a guest password and toggle on to share view-only access.',
                      );
            }
        } catch {
            /* admin-only endpoint should always succeed for admin */
        }
    };
    refreshStatus();

    if (_guestWired) return;
    _guestWired = true;

    enableToggle.addEventListener('click', async (e) => {
        e.preventDefault();
        const willEnable = !enableToggle.classList.contains('active');
        try {
            const r = await api.post('/api/auth/guest-password', { enabled: willEnable });
            enableToggle.classList.toggle('active', !!r.enabled);
            refreshStatus();
            showToast(
                willEnable
                    ? i18nT('settings.security.guest_enabled_toast_on', 'Guest access enabled')
                    : i18nT(
                          'settings.security.guest_enabled_toast_off',
                          'Guest access disabled — existing guest sessions revoked',
                      ),
            );
        } catch (err) {
            showToast(err.data?.error || err.message || 'Failed', 'error');
        }
    });

    setBtn.addEventListener('click', async () => {
        const password = pwInput.value;
        if (!password || password.length < 8) {
            showToast(
                i18nT(
                    'settings.security.guest_password_short',
                    'Guest password must be at least 8 characters',
                ),
                'error',
            );
            return;
        }
        setBtn.disabled = true;
        try {
            await api.post('/api/auth/guest-password', { password });
            pwInput.value = '';
            refreshStatus();
            showToast(i18nT('settings.security.guest_password_saved', 'Guest password saved'));
        } catch (err) {
            const code = err.data?.code;
            if (code === 'SAME_AS_ADMIN') {
                showToast(
                    i18nT(
                        'settings.security.guest_same_as_admin',
                        'Guest password must differ from admin',
                    ),
                    'error',
                );
            } else {
                showToast(err.data?.error || err.message || 'Failed', 'error');
            }
        } finally {
            setBtn.disabled = false;
        }
    });

    clearBtn.addEventListener('click', async () => {
        const ok = await confirmSheet({
            title: i18nT('settings.security.guest_clear_title', 'Clear guest password?'),
            body: i18nT(
                'settings.security.guest_clear_body',
                'This will disable guest access and sign out anyone currently logged in as guest.',
            ),
            confirmText: i18nT('settings.security.guest_clear_confirm', 'Clear'),
            destructive: true,
        });
        if (!ok) return;
        try {
            await api.post('/api/auth/guest-password', { clear: true });
            pwInput.value = '';
            refreshStatus();
            showToast(i18nT('settings.security.guest_cleared_toast', 'Guest access cleared'));
        } catch (err) {
            showToast(err.data?.error || err.message || 'Failed', 'error');
        }
    });
}

// ---------------------------------------------------------------------------
// Advanced runtime tunables (Settings → Advanced panel)
//
// Reading: read into the matching #setting-adv-<key> input. Writing: gathered
// inside saveSettings() below. We always send the full advanced block on save
// so server-side clamping applies uniformly; partial PATCHes would also work
// but full beats half-state debugging by a mile.
// ---------------------------------------------------------------------------
const ADVANCED_DEFAULTS = {
    downloader: {
        minConcurrency: 3,
        maxConcurrency: 20,
        scalerIntervalSec: 5,
    },
    forwarder: { concurrency: 1, queueSize: 256, intervalSec: 1, floodWaitAttempts: 3 },
    history: {
        backpressureCap: 500,
        backpressureMaxWaitMs: 15 * 60 * 1000,
        autoRetries: 5,
        shortBreakEveryN: 100,
        longBreakEveryN: 1000,
    },
    diskRotator: {
        sweepBatch: 50,
        maxDeletesPerSweep: 5000,
    },
    integrity: {
        intervalMin: 60,
        batchSize: 64,
    },
    web: {
        sessionTtlDays: 7,
    },
};

/**
 * Split a disk-cap string like "500GB", "1.5 TB", "250MB", or a bare
 * number-as-MB into { value, unit } for the dual input. Returns
 * `{ value: '', unit: '' }` for empty/null/garbage so the picker shows
 * "no limit". Accepts both upper- and lower-case units.
 */
function parseDiskCap(s) {
    if (s == null || s === '' || s === 0 || s === '0') return { value: '', unit: '' };
    if (typeof s === 'number' && Number.isFinite(s)) return { value: String(s), unit: 'MB' };
    const m = String(s)
        .trim()
        .match(/^([\d.]+)\s*([KMGT]?B?)?$/i);
    if (!m) return { value: '', unit: '' };
    const num = parseFloat(m[1]);
    if (!Number.isFinite(num) || num <= 0) return { value: '', unit: '' };
    let unit = (m[2] || 'MB').toUpperCase();
    if (unit === 'K' || unit === 'KB') unit = 'MB'; // drop sub-MB granularity, the disk rotator works in MB
    if (unit === 'G') unit = 'GB';
    if (unit === 'T') unit = 'TB';
    if (unit === 'M') unit = 'MB';
    if (!['MB', 'GB', 'TB'].includes(unit)) unit = 'GB';
    return { value: String(num), unit };
}

/**
 * Inverse of parseDiskCap — combines (value, unit) into the string form
 * the server expects. Empty value or empty unit → null (= no limit).
 */
function combineDiskCap(value, unit) {
    const v = String(value ?? '').trim();
    const u = String(unit ?? '')
        .trim()
        .toUpperCase();
    if (!v || !u) return null;
    const n = parseFloat(v);
    if (!Number.isFinite(n) || n <= 0) return null;
    return `${n}${u}`;
}

// Exported so the per-tool maintenance pages (NSFW, thumbs, AI) can
// hydrate their settings cards on enter without going through the
// Settings page. Idempotent — safe to call multiple times.
export function loadAdvanced(config) {
    const adv = config?.advanced || {};
    const set = (id, val) => {
        const el = document.getElementById(id);
        if (el && val != null) el.value = val;
    };
    const dl = { ...ADVANCED_DEFAULTS.downloader, ...(adv.downloader || {}) };
    set('setting-adv-min-concurrency', dl.minConcurrency);
    set('setting-adv-max-concurrency', dl.maxConcurrency);
    set('setting-adv-scaler-sec', dl.scalerIntervalSec);

    const f = { ...ADVANCED_DEFAULTS.forwarder, ...(adv.forwarder || {}) };
    set('setting-adv-forward-concurrency', f.concurrency);
    set('setting-adv-forward-queue-size', f.queueSize);
    set('setting-adv-forward-interval-sec', f.intervalSec);
    set('setting-adv-forward-flood-attempts', f.floodWaitAttempts);
    set('setting-forward-protect-default', config.forwarding?.protect === true);

    const h = { ...ADVANCED_DEFAULTS.history, ...(adv.history || {}) };
    set('setting-adv-backpressure', h.backpressureCap);
    set('setting-adv-backpressure-wait', h.backpressureMaxWaitMs);
    set('setting-adv-history-retries', Number.isFinite(h.autoRetries) ? h.autoRetries : 5);
    // #147 backfill default mode (agent backfill hook).
    set('setting-adv-history-default-mode', h.defaultMode || 'pull-older');
    set('setting-adv-short-break', h.shortBreakEveryN);
    set('setting-adv-long-break', h.longBreakEveryN);
    // Toggle widgets — flip on click, default to ON when undefined.
    const _wireToggle = (id, current) => {
        const el = document.getElementById(id);
        if (!el) return;
        el.classList.toggle('active', current !== false);
        if (!el.dataset.wired) {
            el.dataset.wired = '1';
            el.addEventListener('click', (e) => {
                e.preventDefault();
                el.classList.toggle('active');
            });
        }
    };

    const r = { ...ADVANCED_DEFAULTS.diskRotator, ...(adv.diskRotator || {}) };
    set('setting-adv-sweep-batch', r.sweepBatch);
    set('setting-adv-max-deletes', r.maxDeletesPerSweep);

    const it = { ...ADVANCED_DEFAULTS.integrity, ...(adv.integrity || {}) };
    set('setting-adv-integrity-min', it.intervalMin);
    set('setting-adv-integrity-batch', it.batchSize);

    const w = { ...ADVANCED_DEFAULTS.web, ...(adv.web || {}) };
    set('setting-adv-session-days', w.sessionTtlDays);

    const wireToggle = (id, on) => {
        const el = document.getElementById(id);
        if (!el) return;
        el.classList.toggle('active', on === true);
        if (!el.dataset.wired) {
            el.dataset.wired = '1';
            el.addEventListener('click', (e) => {
                e.preventDefault();
                el.classList.toggle('active');
            });
        }
    };

    // ffmpeg hardware acceleration — written to `advanced.thumbs.hwaccel`.
    // Empty string = off (default); `vaapi` / `qsv` / `cuda` / etc.
    // are passed straight to ffmpeg's `-hwaccel` flag in core/thumbs.js.
    const tHw = adv.thumbs?.hwaccel ?? '';
    const tHwEl = document.getElementById('setting-adv-ffmpeg-hwaccel');
    if (tHwEl) tHwEl.value = String(tHw);
    // Toggle for the consolidated thumb-miss warning. Default on; the
    // server falls back to true when the key is absent so first-run
    // installs see the helpful warning until they explicitly silence it.

    // Seekbar — sprite-sheet generator for the video hover preview.
    // Numeric inputs + format <select> live on the Maintenance → Seekbar
    // page; populating them here from the live config means an operator
    // opening that page sees their persisted values, not the placeholder
    // defaults. The two `.tg-toggle` widgets (enabled / autoOnDownload)
    // are wired by `maintenance-seekbar.js _syncToggleState` so the
    // optimistic-flip-then-POST behaviour matches the AI page.
    const sk = adv.seekbar || {};
    const _setIfNum = (id, val, def) => {
        const el = document.getElementById(id);
        if (!el) return;
        el.value = Number.isFinite(Number(val)) ? String(val) : String(def);
    };
    _setIfNum('setting-adv-seekbar-intervalSec', sk.intervalSec, 4);
    _setIfNum('setting-adv-seekbar-tileWidth', sk.tileWidth, 160);
    _setIfNum('setting-adv-seekbar-columns', sk.columns, 10);
    _setIfNum('setting-adv-seekbar-maxTiles', sk.maxTiles, 240);
    _setIfNum('setting-adv-seekbar-quality', sk.quality, 75);
    _setIfNum('setting-adv-seekbar-concurrency', sk.concurrency, 4);
    const skFmt = document.getElementById('setting-adv-seekbar-format');
    if (skFmt) skFmt.value = String(sk.format || 'webp').toLowerCase();
    const skHw = document.getElementById('setting-adv-seekbar-hwaccel');
    if (skHw) skHw.value = String(sk.hwaccel || '').toLowerCase();
    // Master + auto toggles — same idempotent wiring pattern as the
    // NSFW toggles; their optimistic POST is owned by maintenance-seekbar.js
    // but we still mirror the visual `.active` state here so a fresh
    // Settings open shows the persisted values immediately.
    wireToggle('setting-adv-seekbar-enabled', sk.enabled !== false);
    wireToggle('setting-adv-seekbar-autoOnDownload', sk.autoOnDownload !== false);

    // Probe button — fetch /thumbs/hwaccel-probe and render available
    // backends as small chips. Idempotent wire-up via `dataset.wired`.
    const probeBtn = document.getElementById('setting-adv-ffmpeg-hwaccel-probe');
    const probeOut = document.getElementById('setting-adv-ffmpeg-hwaccel-probe-result');
    if (probeBtn && !probeBtn.dataset.wired) {
        probeBtn.dataset.wired = '1';
        probeBtn.addEventListener('click', async (e) => {
            e.preventDefault();
            probeBtn.disabled = true;
            const orig = probeBtn.innerHTML;
            probeBtn.innerHTML = `<i class="ri-loader-4-line animate-spin"></i><span>${escapeHtml(i18nT('common.loading', 'Loading…'))}</span>`;
            if (probeOut) probeOut.innerHTML = '';
            try {
                const r = await api.get('/api/maintenance/thumbs/hwaccel-probe');
                if (probeOut) {
                    if (!r?.available?.length) {
                        probeOut.innerHTML = `<span class="px-2 py-0.5 rounded-full bg-tg-bg/40 text-tg-textSecondary text-[11px]">${escapeHtml(i18nT('settings.advanced.thumbs.hwaccel_probe_none', 'No hardware backends available — CPU only'))}</span>`;
                    } else {
                        probeOut.innerHTML = r.available
                            .map(
                                (b) =>
                                    `<span class="px-2 py-0.5 rounded-full bg-tg-blue/15 text-tg-blue text-[11px] inline-flex items-center gap-1">
                                <i class="ri-check-line"></i>${escapeHtml(b)}
                            </span>`,
                            )
                            .join('');
                    }
                }
            } catch (err) {
                if (probeOut) {
                    probeOut.innerHTML = `<span class="text-red-300 text-[11px]">${escapeHtml(err?.message || 'Probe failed')}</span>`;
                }
            } finally {
                probeBtn.disabled = false;
                probeBtn.innerHTML = orig;
            }
        });
    }
}

function gatherAdvanced() {
    const get = (id) => document.getElementById(id)?.value;
    const num = (id, def) => {
        const v = parseInt(get(id), 10);
        return Number.isFinite(v) ? v : def;
    };
    return {
        downloader: {
            minConcurrency: num(
                'setting-adv-min-concurrency',
                ADVANCED_DEFAULTS.downloader.minConcurrency,
            ),
            maxConcurrency: num(
                'setting-adv-max-concurrency',
                ADVANCED_DEFAULTS.downloader.maxConcurrency,
            ),
            scalerIntervalSec: num(
                'setting-adv-scaler-sec',
                ADVANCED_DEFAULTS.downloader.scalerIntervalSec,
            ),
        },
        forwarder: {
            concurrency: num('setting-adv-forward-concurrency', ADVANCED_DEFAULTS.forwarder.concurrency),
            queueSize: num('setting-adv-forward-queue-size', ADVANCED_DEFAULTS.forwarder.queueSize),
            intervalSec: num('setting-adv-forward-interval-sec', ADVANCED_DEFAULTS.forwarder.intervalSec),
            floodWaitAttempts: num('setting-adv-forward-flood-attempts', ADVANCED_DEFAULTS.forwarder.floodWaitAttempts),
        },
        history: {
            backpressureCap: num(
                'setting-adv-backpressure',
                ADVANCED_DEFAULTS.history.backpressureCap,
            ),
            backpressureMaxWaitMs: num(
                'setting-adv-backpressure-wait',
                ADVANCED_DEFAULTS.history.backpressureMaxWaitMs,
            ),
            autoRetries: num('setting-adv-history-retries', ADVANCED_DEFAULTS.history.autoRetries),
            // #147 backfill default mode (agent backfill hook).
            defaultMode: get('setting-adv-history-default-mode') || 'pull-older',
            shortBreakEveryN: num(
                'setting-adv-short-break',
                ADVANCED_DEFAULTS.history.shortBreakEveryN,
            ),
            longBreakEveryN: num(
                'setting-adv-long-break',
                ADVANCED_DEFAULTS.history.longBreakEveryN,
            ),
        },
        diskRotator: {
            sweepBatch: num('setting-adv-sweep-batch', ADVANCED_DEFAULTS.diskRotator.sweepBatch),
            maxDeletesPerSweep: num(
                'setting-adv-max-deletes',
                ADVANCED_DEFAULTS.diskRotator.maxDeletesPerSweep,
            ),
        },
        integrity: {
            intervalMin: num('setting-adv-integrity-min', ADVANCED_DEFAULTS.integrity.intervalMin),
            batchSize: num('setting-adv-integrity-batch', ADVANCED_DEFAULTS.integrity.batchSize),
        },
        web: {
            sessionTtlDays: num('setting-adv-session-days', ADVANCED_DEFAULTS.web.sessionTtlDays),
        },
        thumbs: {
            hwaccel: String(get('setting-adv-ffmpeg-hwaccel') || ''),
        },
    };
}

/**
 * Refresh the "X pending / Y rescued / cleared Z last sweep" line under the
 * Rescue panel. Cheap GET — fine to call on every settings open.
 */
async function refreshRescueStats() {
    const line = document.getElementById('rescue-stats-line');
    if (!line) return;
    // Endpoint is admin-only; the rescue line lives inside an admin-only
    // section that's hidden for guests anyway, but skip the call so the
    // console stays quiet.
    if (typeof document !== 'undefined' && document.body?.dataset?.role === 'guest') return;
    try {
        const s = await api.get('/api/rescue/stats');
        line.textContent = i18nTf(
            'settings.rescue.stats',
            { pending: s.pending || 0, rescued: s.rescued || 0, swept: s.lastSweepCleared || 0 },
            `${s.pending || 0} pending · ${s.rescued || 0} rescued · ${s.lastSweepCleared || 0} cleared last sweep`,
        );
    } catch {
        line.textContent = i18nT('settings.rescue.stats_unavailable', 'Rescue stats unavailable.');
    }
}

// ---- Auto-save -----------------------------------------------------------
//
// Debounced auto-save for every editable Setting field — operators stop
// having to scroll to the bottom of the page to hit "Save". The button
// stays as a manual flush escape hatch (still works) and as the visible
// affordance that says "yes this page persists changes".
//
// Lifecycle:
//   1. Edit a field → onInput → schedule flush in AUTOSAVE_DEBOUNCE_MS.
//   2. Field blurs early → flush immediately (operator's done with it).
//   3. Tab visibility flips to hidden → flush immediately (best-effort
//      "don't lose unsaved changes when the user closes the tab").
//   4. Status indicator: idle → "Saving…" → "Saved at HH:MM:SS" → idle
//      after 4 s. Errors stick until the next successful save.
//
// `_autoSaveSnapshot` records the last saved JSON of the gathered config
// so we don't issue a no-op POST when the operator only tabbed through
// fields without changing values.

const AUTOSAVE_DEBOUNCE_MS = 800;
let _autoSaveTimer = null;
let _autoSaveInflight = false;
let _autoSaveSnapshot = null;
let _autoSaveStatusFadeTimer = null;
let _autoSaveBound = false;

// State shape on the autosave pill:
//   idle    — invisible, no message (the manual Save button used to live here)
//   dirty   — pencil icon, "Editing…" — fades in as soon as a field changes
//   saving  — spinner, "Saving…"
//   saved   — green check + "Saved at HH:MM:SS", auto-fades back to idle
//             after 2.5s; the same event also pulses a notification bell row
//             so the operator gets durable confirmation even after the chip
//             fades.
//   error   — red triangle, error msg, sticks until the next successful save.
//
// Per-page label for the toast on non-settings pages. The autosave chip
// in #page-settings says "Saved at 12:34:56" because that page touches
// every config key — the timestamp is the useful anchor. On maintenance
// pages only one section's keys move, so the operator wants a label
// ("Build thumbnails settings saved") not a clock.
function _autoSaveContextLabel() {
    const page = document.body?.dataset?.page || '';
    if (page === 'maintenance-thumbs') {
        return i18nT('settings.autosave.label.thumbs', 'Build thumbnails settings');
    }
    if (page === 'maintenance-ai') {
        return i18nT('settings.autosave.label.ai', 'AI settings');
    }
    return i18nT('settings.autosave.label.default', 'Settings');
}

// CSS state is driven by `data-state="…"` on the pill so animations + colors
// live in main.css next to the rest of the chip styles.
function _setAutosaveStatus(state, msg) {
    const root = document.getElementById('settings-autosave-status');
    const iconEl = document.getElementById('settings-autosave-icon');
    const textEl = document.getElementById('settings-autosave-text');
    // The autosave pill lives inside `#page-settings` but stays in the
    // DOM (just hidden) when the operator navigates to other pages —
    // so a plain element-presence check would treat every page as
    // "Settings page is here". Resolve the actually-visible page via
    // `body.dataset.page` instead. Maintenance pages (Thumbs, Video,
    // NSFW, AI) get a toast for terminal states; Settings page keeps
    // the existing inline pill (no toast spam there).
    const currentPage = document.body?.dataset?.page || '';
    const isSettingsPage = currentPage === 'settings';
    if (!isSettingsPage) {
        if (state === 'saved') {
            // Toast says WHAT was saved, not the clock — the inline pill
            // owns the timestamp. `msg` from the flush already includes
            // the time; replace it with the page label instead.
            const label = _autoSaveContextLabel();
            showToast(
                i18nTf('settings.autosave.saved_label', { label }, `${label} saved`),
                'success',
            );
        } else if (state === 'error') {
            showToast(msg || i18nT('common.save_failed', 'Save failed'), 'error');
        }
        // Still update the (hidden) pill for consistency — cheap, and
        // the moment the operator navigates back to Settings the
        // pill reflects the latest state without a re-flush.
    }
    if (!root || !iconEl || !textEl) return;
    if (_autoSaveStatusFadeTimer) {
        clearTimeout(_autoSaveStatusFadeTimer);
        _autoSaveStatusFadeTimer = null;
    }
    const ICON = {
        idle: '',
        dirty: '<i class="ri-edit-2-line"></i>',
        saving: '<i class="ri-loader-4-line"></i>',
        saved: '<i class="ri-checkbox-circle-fill"></i>',
        error: '<i class="ri-error-warning-fill"></i>',
    };
    iconEl.innerHTML = ICON[state] || '';
    textEl.textContent = msg || '';
    root.dataset.state = state || 'idle';
    if (state === 'saved') {
        _autoSaveStatusFadeTimer = setTimeout(() => _setAutosaveStatus('idle', ''), 2500);
    }
}

// Pipe the saved/error event into the notification bell so the operator
// has a persistent record of every config save (the chip fades; the bell
// keeps history). `pushLogToNotify` is the public hook the bell exposes;
// importing it lazily keeps the settings module stand-alone in tests.
async function _notifyAutoSave(level, msg) {
    try {
        const { pushLogToNotify } = await import('./header-mobile.js');
        pushLogToNotify({ ts: Date.now(), source: 'settings', level, msg });
    } catch {
        /* bell not available (e.g. tests / cold-load race) — silent */
    }
}

async function _autoSaveFlush() {
    if (_autoSaveInflight) {
        // Re-arm — the in-flight POST will re-trigger via finally() but
        // we may have newer edits that landed between the previous flush
        // and now.
        _scheduleAutoSave();
        return;
    }
    if (_autoSaveTimer) {
        clearTimeout(_autoSaveTimer);
        _autoSaveTimer = null;
    }

    // _gatherSettingsPayload() reads every `setting-*` input in the DOM and
    // builds the FULL config tree. On a maintenance page only a handful of
    // those IDs exist, so the unrelated sections would collapse to defaults
    // and silently overwrite saved values. Pick a scoped payload per page so
    // each tool's "auto-save" stays narrow to the keys it actually owns.
    let payload;
    try {
        const page = document.body?.dataset?.page || '';
        payload = _gatherScopedPayload(page);
        if (!payload) {
            _setAutosaveStatus('idle', '');
            return;
        }
    } catch (e) {
        _setAutosaveStatus(
            'error',
            i18nT('settings.autosave.error', 'Could not gather settings: ') + (e?.message || e),
        );
        return;
    }

    const json = JSON.stringify(payload);
    if (json === _autoSaveSnapshot) {
        // No-op — fields visually changed (or focus events fired) but the
        // serialized payload matches the last saved snapshot.
        _setAutosaveStatus('idle', '');
        return;
    }

    _autoSaveInflight = true;
    _setAutosaveStatus('saving', i18nT('settings.autosave.saving', 'Saving…'));
    try {
        await api.post('/api/config', payload);
        _autoSaveSnapshot = json;
        const ts = new Date();
        const hh = String(ts.getHours()).padStart(2, '0');
        const mm = String(ts.getMinutes()).padStart(2, '0');
        const ss = String(ts.getSeconds()).padStart(2, '0');
        const savedMsg = i18nTf(
            'settings.autosave.saved',
            { time: `${hh}:${mm}:${ss}` },
            `Saved at ${hh}:${mm}:${ss}`,
        );
        _setAutosaveStatus('saved', savedMsg);
        // Mirror to the notification bell as `info` — bell only surfaces
        // warn/error in its dropdown by default, but `info` writes into
        // the buffer so admins who turn on "show all levels" can audit
        // every save.
        _notifyAutoSave('info', i18nT('settings.autosave.notify.saved', 'Settings saved.'));
    } catch (e) {
        const failMsg = i18nTf(
            'settings.autosave.failed',
            { msg: e?.message || String(e) },
            `Save failed: ${e?.message || e}`,
        );
        _setAutosaveStatus('error', failMsg);
        // Bell DOES surface this — `error` level pings the badge so the
        // operator notices a failed save even after they scrolled away.
        _notifyAutoSave('error', failMsg);
    } finally {
        _autoSaveInflight = false;
    }
}

function _scheduleAutoSave() {
    if (_autoSaveTimer) clearTimeout(_autoSaveTimer);
    _setAutosaveStatus('dirty', i18nT('settings.autosave.dirty', 'Editing…'));
    _autoSaveTimer = setTimeout(_autoSaveFlush, AUTOSAVE_DEBOUNCE_MS);
}

// Per-page scoped autosave. Maintenance pages render only their tool's
// settings card (e.g. ffmpeg hwaccel + warnMisses on /maintenance/thumbs);
// gathering the full Settings payload there would read NaN/empty for every
// missing input and erase the rest of the user's config on save. Returns
// null when the page has no settings to autosave (so the flush is a no-op).
function _gatherScopedPayload(page) {
    const get = (id) => document.getElementById(id)?.value;
    if (page === 'settings') return _gatherSettingsPayload();
    if (page === 'maintenance-thumbs') {
        return {
            advanced: {
                thumbs: {
                    hwaccel: String(get('setting-adv-ffmpeg-hwaccel') || ''),
                },
            },
        };
    }
    if (page === 'maintenance-seekbar') {
        // Master + auto toggles live in the same card as the numeric knobs
        // (interval / tile / quality / hwaccel). The two toggles ALSO have
        // their own optimistic `_toggleFlag()` POST in maintenance-seekbar.js
        // — we still mirror them here so a blur/change on any other input
        // (and the body-level autosave flush) sends a consistent merged
        // body. Server-side deep-merge means there's no risk of stomping
        // one over the other.
        const num = (id, def) => {
            const v = parseInt(get(id), 10);
            return Number.isFinite(v) ? v : def;
        };
        return {
            advanced: {
                seekbar: {
                    enabled:
                        document
                            .getElementById('setting-adv-seekbar-enabled')
                            ?.classList.contains('active') !== false,
                    autoOnDownload:
                        document
                            .getElementById('setting-adv-seekbar-autoOnDownload')
                            ?.classList.contains('active') !== false,
                    intervalSec: num('setting-adv-seekbar-intervalSec', 4),
                    tileWidth: num('setting-adv-seekbar-tileWidth', 160),
                    columns: num('setting-adv-seekbar-columns', 10),
                    maxTiles: num('setting-adv-seekbar-maxTiles', 240),
                    quality: num('setting-adv-seekbar-quality', 75),
                    concurrency: num('setting-adv-seekbar-concurrency', 4),
                    format: String(get('setting-adv-seekbar-format') || 'webp')
                        .toLowerCase()
                        .trim(),
                    // Empty string `''` from the auto option means "inherit
                    // from advanced.thumbs.hwaccel"; the server allow-list
                    // accepts it as-is.
                    hwaccel: String(get('setting-adv-seekbar-hwaccel') || '')
                        .toLowerCase()
                        .trim(),
                },
            },
        };
    }
    return null;
}

// Single source of truth for the saved JSON shape. Both the manual Save
// button and the auto-save flush call this — keeps validation / clamping
// logic in lock-step.
function _gatherSettingsPayload() {
    const get = (id) => document.getElementById(id)?.value;
    const dmActive =
        document.getElementById('setting-allow-dm')?.classList.contains('active') === true;
    const rescueDefaultOn =
        document.getElementById('setting-rescue-default')?.classList.contains('active') === true;
    const rescueHours = Math.max(
        1,
        Math.min(720, parseInt(get('setting-rescue-default-hours'), 10) || 48),
    );
    const rescueSweep = Math.max(
        1,
        Math.min(1440, parseInt(get('setting-rescue-sweep-min'), 10) || 10),
    );
    return {
        download: {
            concurrent: parseInt(get('setting-concurrent')),
            retries: parseInt(get('setting-retries')),
            maxSpeed: parseInt(get('setting-max-speed')) || 0,
            skipDuplicates:
                document.getElementById('setting-skip-duplicates')?.classList.contains('active') ===
                true,
            infoFiles: document.getElementById('setting-info-files')?.checked === true,
            folderLayout: get('setting-folder-layout') || 'chat_type',
            preventSleep: get('setting-prevent-sleep') || 'off',
            schedule: readSchedule(),
            minFreeGB: readMinFreeGB(), // #147
            route: ['auto', 'media', 'regular'].includes(get('setting-download-route')) ? get('setting-download-route') : 'auto', // #149
        },
        diskManagement: {
            maxTotalSize: combineDiskCap(
                get('setting-max-disk-value'),
                get('setting-max-disk-unit'),
            ),
            maxVideoSize: get('setting-max-video') || null,
            maxImageSize: get('setting-max-image') || null,
            sizeLimitExemptGroups: [..._sizeExemptGroups],
            enabled:
                document.getElementById('setting-disk-rotate')?.classList.contains('active') ===
                true,
        },
        rescue: {
            enabled: rescueDefaultOn,
            retentionHours: rescueHours,
            sweepIntervalMin: rescueSweep,
        },
        advanced: gatherAdvanced(),
        forwarding: { ..._forwardingConfig, protect: document.getElementById('setting-forward-protect-default')?.checked === true },
        allowDmDownloads: dmActive,
    };
}

/**
 * Wire auto-save listeners. Idempotent — safe to call on every settings
 * page render; the `_autoSaveBound` flag short-circuits re-binding.
 *
 * Watches: `[id^="setting-"]` (every Setting input/select), `.tg-toggle`
 * (custom-rendered toggles that don't fire native change events on
 * .classList toggle), and explicit click events for preset buttons.
 */
export function setupAutoSave() {
    if (_autoSaveBound) return;
    _autoSaveBound = true;

    // Bind to <body> instead of #page-settings so per-tool settings cards
    // on the maintenance pages (e.g. NSFW model id, ffmpeg hwaccel) auto-
    // save through the same pipeline. The id-prefix filter keeps it from
    // firing on unrelated form fields.
    const root = document.body;
    if (!root) return;

    // Capture the baseline so an "untouched page renders + scrolls" doesn't
    // trip a save. loadSettings() will fire input events as it populates,
    // we delay the first arm by a microtask so they don't all queue saves.
    queueMicrotask(() => {
        try {
            _autoSaveSnapshot = JSON.stringify(_gatherSettingsPayload());
        } catch {}
    });

    // Inputs that opt in to autosave are flagged either by an `id` that
    // starts with `setting-` (legacy convention) or a `data-autosave`
    // attribute (newer modules). The closure bundles both checks.
    const isAutosaveInput = (t) => {
        if (!t) return false;
        if (t.id === 'setting-api-id' || t.id === 'setting-api-hash') return false;
        if (t.id && t.id.startsWith('setting-')) return true;
        if (typeof t.closest === 'function' && t.closest('[data-autosave]')) return true;
        return false;
    };

    // Native input/change events from <input> / <select> / <textarea>.
    root.addEventListener('input', (e) => {
        if (!isAutosaveInput(e.target)) return;
        _scheduleAutoSave();
    });
    root.addEventListener('change', (e) => {
        if (!isAutosaveInput(e.target)) return;
        _scheduleAutoSave();
    });

    // tg-toggle is a div+class trick — listen on click bubbling. Restrict
    // to toggles whose id matches the autosave convention so unrelated
    // toggles (e.g. theme switch) don't queue saves.
    root.addEventListener('click', (e) => {
        const t = e.target.closest('.tg-toggle');
        if (!t || !t.id || !t.id.startsWith('setting-')) return;
        // Defer so the toggle handler that flips .active runs first.
        setTimeout(_scheduleAutoSave, 0);
    });

    // Flush early when the user blurs a field (they're done with it).
    root.addEventListener('focusout', (e) => {
        if (!_autoSaveTimer) return;
        if (!isAutosaveInput(e.target)) return;
        _autoSaveFlush();
    });

    // Tab close / hide → best-effort flush so unsaved edits don't vanish
    // when the operator switches tabs and doesn't come back.
    document.addEventListener('visibilitychange', () => {
        if (document.hidden && _autoSaveTimer) _autoSaveFlush();
    });
}

export async function saveSettings() {
    const get = (id) => document.getElementById(id)?.value;

    const dmActive =
        document.getElementById('setting-allow-dm')?.classList.contains('active') === true;
    // Rescue Mode global config. Hours / sweep min get clamped server-side too,
    // but we sanitise here so the toast doesn't confusingly say "saved" when
    // the value was rejected.
    const rescueDefaultOn =
        document.getElementById('setting-rescue-default')?.classList.contains('active') === true;
    const rescueHours = Math.max(
        1,
        Math.min(720, parseInt(get('setting-rescue-default-hours'), 10) || 48),
    );
    const rescueSweep = Math.max(
        1,
        Math.min(1440, parseInt(get('setting-rescue-sweep-min'), 10) || 10),
    );

    const data = {
        download: {
            concurrent: parseInt(get('setting-concurrent')),
            retries: parseInt(get('setting-retries')),
            maxSpeed: parseInt(get('setting-max-speed')) || 0,
            skipDuplicates:
                document.getElementById('setting-skip-duplicates')?.classList.contains('active') ===
                true,
            infoFiles: document.getElementById('setting-info-files')?.checked === true,
            folderLayout: get('setting-folder-layout') || 'chat_type',
            preventSleep: get('setting-prevent-sleep') || 'off',
            schedule: readSchedule(),
            minFreeGB: readMinFreeGB(), // #147
            route: ['auto', 'media', 'regular'].includes(get('setting-download-route')) ? get('setting-download-route') : 'auto', // #149
        },
        diskManagement: {
            maxTotalSize: combineDiskCap(
                get('setting-max-disk-value'),
                get('setting-max-disk-unit'),
            ),
            maxVideoSize: get('setting-max-video') || null,
            maxImageSize: get('setting-max-image') || null,
            sizeLimitExemptGroups: [..._sizeExemptGroups],
            enabled:
                document.getElementById('setting-disk-rotate')?.classList.contains('active') ===
                true,
        },
        rescue: {
            enabled: rescueDefaultOn,
            retentionHours: rescueHours,
            sweepIntervalMin: rescueSweep,
        },
        // Server clamps every value, so worst-case typos still produce a
        // working config. Sending the full block keeps the on-disk shape
        // self-documenting (see DEFAULT_CONFIG.advanced in src/config/manager.js).
        advanced: gatherAdvanced(),
        forwarding: { ..._forwardingConfig, protect: document.getElementById('setting-forward-protect-default')?.checked === true },
        allowDmDownloads: dmActive,
    };

    try {
        await api.post('/api/config', data);
        showToast(i18nT('toast.settings_saved', 'Settings saved!'), 'success');
    } catch (e) {
        showToast(
            i18nTf(
                'toast.settings_save_failed',
                { msg: e.message },
                `Failed to save settings: ${e.message}`,
            ),
            'error',
        );
    }
}

export function applyPreset(type) {
    if (type === 'safe') {
        document.getElementById('setting-concurrent').value = 1;
    } else if (type === 'balanced') {
        document.getElementById('setting-concurrent').value = 3;
    } else if (type === 'fast') {
        document.getElementById('setting-concurrent').value = 5;
    }

    document.getElementById('setting-concurrent').dispatchEvent(new Event('input'));
}

function wireLowResourceProfile() {
    const button = document.getElementById('setting-low-resource-profile');
    if (!button || button.dataset.wired) return;
    button.dataset.wired = '1';
    button.addEventListener('click', async () => {
        button.disabled = true;
        try {
            if (_autoSaveTimer) await _autoSaveFlush();
            await api.post('/api/config', {
                download: { concurrent: 2 },
                advanced: {
                    downloader: { minConcurrency: 1, maxConcurrency: 2 },
                    history: { backpressureCap: 100 },
                    seekbar: { autoOnDownload: false, concurrency: 1 },
                    nsfw: { enabled: false, preload: false },
                    ai: { enabled: false },
                },
            });
            for (const kind of ['speech', 'picture-text', 'picture-search']) await api.put(`/api/${kind}`, { auto: false }).catch(() => {});
            for (const [id, value] of [
                ['setting-concurrent', 2],
                ['setting-adv-min-concurrency', 1],
                ['setting-adv-max-concurrency', 2],
                ['setting-adv-backpressure', 100],
                ['setting-adv-seekbar-concurrency', 1],
            ]) {
                const input = document.getElementById(id);
                if (input) input.value = String(value);
            }
            const concurrentValue = document.getElementById('concurrent-value');
            if (concurrentValue) concurrentValue.textContent = '2';
            const seekbarAuto = document.getElementById('setting-adv-seekbar-autoOnDownload');
            if (seekbarAuto) {
                seekbarAuto.classList.remove('active');
                seekbarAuto.setAttribute('aria-checked', 'false');
            }
            showToast(
                i18nT(
                    'settings.resource_profile.applied',
                    'Low-resource profile applied. Existing queue preserved.',
                ),
                'success',
            );
        } catch (e) {
            showToast(
                i18nTf(
                    'settings.autosave.failed',
                    { msg: e?.message || String(e) },
                    `Save failed: ${e?.message || e}`,
                ),
                'error',
            );
        } finally {
            button.disabled = false;
        }
    });
}

// ====== Proxy ===============================================================

export async function saveProxy() {
    const get = (id) => document.getElementById(id)?.value.trim();
    const type = get('proxy-type');
    const host = get('proxy-host');
    const port = get('proxy-port');
    if (!type) {
        // Clearing the proxy → send proxy:null and let the server overwrite.
        await api.post('/api/config', { proxy: null });
        showToast(i18nT('toast.proxy_disabled', 'Proxy disabled'), 'info');
        return;
    }
    if (!host || !port) {
        showToast(i18nT('toast.proxy_host_port_required', 'Host and port required'), 'error');
        return;
    }
    const proxy = { type, host, port: parseInt(port, 10) };
    const username = get('proxy-username');
    if (username) proxy.username = username;
    const password = get('proxy-password');
    if (password) proxy.password = password;
    const secret = get('proxy-secret');
    if (secret) proxy.secret = secret;
    try {
        await api.post('/api/config', { proxy });
        showToast(
            i18nT('toast.proxy_saved', 'Proxy saved — restart the monitor for it to take effect'),
            'success',
        );
    } catch (e) {
        showToast(
            i18nTf('toast.save_failed', { msg: e.message }, `Save failed: ${e.message}`),
            'error',
        );
    }
}

export async function testProxy() {
    const get = (id) => document.getElementById(id)?.value.trim();
    const host = get('proxy-host');
    const port = get('proxy-port');
    const status = document.getElementById('proxy-status');
    if (!host || !port) {
        showToast(i18nT('toast.proxy_host_port_required', 'Host and port required'), 'error');
        return;
    }
    if (status) {
        status.textContent = i18nT('settings.proxy.connecting', 'Connecting…');
        status.className = 'text-xs text-tg-textSecondary mt-2';
    }
    try {
        const r = await api.post('/api/proxy/test', { host, port: parseInt(port, 10) });
        if (status) {
            if (r.ok) {
                status.textContent = i18nTf(
                    'toast.proxy_reachable',
                    { ms: r.ms },
                    `✓ Reachable (${r.ms}ms TCP) — protocol handshake happens at monitor start.`,
                );
                status.className = 'text-xs text-tg-green mt-2';
            } else {
                status.textContent = i18nTf(
                    'toast.proxy_failed',
                    { msg: r.error },
                    `✗ Failed: ${r.error}`,
                );
                status.className = 'text-xs text-red-400 mt-2';
            }
        }
    } catch (e) {
        if (status) {
            status.textContent = i18nTf('toast.proxy_failed', { msg: e.message }, `✗ ${e.message}`);
            status.className = 'text-xs text-red-400 mt-2';
        }
    }
}

// ====== Telegram API credentials ============================================

export async function saveApiCredentials() {
    const apiId = document.getElementById('setting-api-id')?.value.trim();
    const apiHash = document.getElementById('setting-api-hash')?.value.trim();
    if (!apiId) {
        showToast(i18nT('toast.api_id_required', 'API ID required'), 'error');
        return;
    }
    const body = { telegram: { apiId } };
    if (apiHash) body.telegram.apiHash = apiHash;
    try {
        await api.post('/api/config', body);
        showToast(i18nT('toast.credentials_saved', 'Credentials saved'), 'success');
        document.getElementById('setting-api-hash').value = '';
        loadSettings();
    } catch (e) {
        showToast(
            i18nTf('toast.credentials_failed', { msg: e.message }, `Failed: ${e.message}`),
            'error',
        );
    }
}

// ====== Accounts ============================================================

export async function loadAccounts() {
    const container = document.getElementById('accounts-list');
    if (!container) return;
    try {
        const accounts = await api.get('/api/accounts');
        if (!accounts.length) {
            container.innerHTML = `<p class="text-tg-textSecondary text-sm">${i18nT('settings.accounts.empty_html', 'No Telegram accounts yet. Click <strong>Add account</strong> above to get started.')}</p>`;
            return;
        }
        const removeLbl = i18nT('settings.accounts.remove', 'Remove');
        const defaultLbl = i18nT('settings.accounts.default', 'default');
        container.innerHTML = accounts
            .map((a) => {
                const star = a.isDefault
                    ? `<span class="text-tg-blue text-xs">★ ${escapeHtml(defaultLbl)}</span>`
                    : '';
                const sub = [a.username && `@${a.username}`, a.phone].filter(Boolean).join(' • ');
                return `
            <div class="flex items-center justify-between bg-tg-bg/40 rounded-lg p-3" data-account="${escapeHtml(a.id)}">
                <div class="min-w-0">
                    <div class="text-tg-text text-sm font-medium truncate">${escapeHtml(a.name || a.id)} ${star}</div>
                    <div class="text-tg-textSecondary text-xs truncate">${escapeHtml(sub || a.id)}</div>
                </div>
                <button class="tg-btn-secondary text-xs px-3 py-1 text-red-400 hover:bg-red-500/10" data-action="remove-account" data-id="${escapeHtml(a.id)}">
                    ${escapeHtml(removeLbl)}
                </button>
            </div>`;
            })
            .join('');
        container.querySelectorAll('[data-action="remove-account"]').forEach((btn) => {
            btn.addEventListener('click', () => removeAccount(btn.dataset.id));
        });
    } catch (e) {
        container.innerHTML = `<p class="text-red-400 text-sm">${escapeHtml(i18nTf('settings.accounts.load_failed', { msg: e.message }, `Failed to load accounts: ${e.message}`))}</p>`;
    }
}

async function removeAccount(id) {
    if (
        !(await confirmSheet({
            title: i18nT('settings.accounts.remove', 'Remove'),
            message: i18nTf(
                'account.remove.confirm',
                { id },
                `Remove account "${id}"? The encrypted session file will be deleted.`,
            ),
            confirmLabel: i18nT('settings.accounts.remove', 'Remove'),
            danger: true,
        }))
    )
        return;
    try {
        await api.delete(`/api/accounts/${encodeURIComponent(id)}`);
        showToast(i18nT('account.remove.success', 'Account removed'), 'success');
        loadAccounts();
    } catch (e) {
        showToast(
            i18nTf('account.remove.failed', { msg: e.message }, `Remove failed: ${e.message}`),
            'error',
        );
    }
}

// ====== Dashboard security =================================================

export async function changePassword() {
    const cur = document.getElementById('sec-current')?.value;
    const next = document.getElementById('sec-new')?.value;
    if (!cur || !next) {
        showToast(i18nT('toast.password_both_required', 'Both fields required'), 'error');
        return;
    }
    if (next.length < 8) {
        showToast(
            i18nT('toast.password_short', 'New password must be at least 8 characters'),
            'error',
        );
        return;
    }
    try {
        await api.post('/api/auth/change-password', { currentPassword: cur, newPassword: next });
        document.getElementById('sec-current').value = '';
        document.getElementById('sec-new').value = '';
        showToast(i18nT('toast.password_changed', 'Password changed'), 'success');
    } catch (e) {
        showToast(
            i18nTf(
                'toast.password_change_failed',
                { msg: e.message },
                `Change failed: ${e.message}`,
            ),
            'error',
        );
    }
}

export async function signOut() {
    try {
        await api.post('/api/logout');
    } catch {
        /* ignore — we're leaving anyway */
    }
    window.location.href = '/login.html';
}

// ====== Maintenance =========================================================
//
// Each button maps to one /api/maintenance/* endpoint. Destructive actions
// (restart monitor, vacuum, sign-out-all, session export, factory-reset) gate
// behind a confirm() dialog AND send {confirm:true} so the server's
// _requireConfirm guard is satisfied. Read endpoints (resync dialogs, db
// integrity, log download, raw config) skip the confirm because they don't
// mutate user data.
//
// We attach handlers idempotently — loadSettings() can fire repeatedly on
// config_updated WS events, but every binding uses a sentinel data-attribute
// so we don't stack listeners.
function wireMaintenance() {
    const once = (el, fn) => {
        if (!el || el.dataset.maintWired === '1') return;
        el.dataset.maintWired = '1';
        el.addEventListener('click', fn);
    };

    once(document.getElementById('maint-db-check-btn'), maintDbIntegrity);
    once(document.getElementById('maint-db-vacuum-btn'), maintDbVacuum);
    once(document.getElementById('maint-shares-btn'), maintManageShares);
    once(document.getElementById('maint-signout-all-btn'), maintRevokeAllSessions);

    // Hydrate every fire-and-forget admin button + subscribe to its
    // `*_done` WS event so a job started on phone re-paints the
    // desktop's button when it finishes.
    wireMaintenanceJobToasts();
}

async function maintManageShares() {
    try {
        const m = await import('./share.js');
        await m.openAllSharesSheet();
    } catch (e) {
        console.error('shares sheet load:', e);
        showToast(i18nT('share.error.load', 'Could not open share manager — try again'), 'error');
    }
}

async function maintDbIntegrity() {
    try {
        showToast(i18nT('maintenance.db_check.running', 'Checking database integrity…'), 'info');
        const r = await api.post('/api/maintenance/db/integrity', {});
        if (!r?.started && !r?.success) throw new Error('Failed to start');
    } catch (e) {
        if (e?.data?.code === 'ALREADY_RUNNING') {
            showToast(
                i18nT(
                    'jobs.already_running',
                    'Already running on another tab — waiting for it to finish.',
                ),
                'info',
            );
            return;
        }
        showToast(
            i18nTf('maintenance.failed', { msg: e.message }, `Failed: ${e.message}`),
            'error',
        );
    }
}

async function maintDbVacuum() {
    if (
        !(await confirmSheet({
            title: i18nT('maintenance.db_vacuum.title', 'VACUUM database'),
            message: i18nT(
                'maintenance.db_vacuum.confirm',
                'Run VACUUM on the SQLite database? It briefly locks the DB and may take a minute on large datasets.',
            ),
            confirmLabel: i18nT('maintenance.db_vacuum.action', 'Vacuum'),
        }))
    )
        return;
    try {
        showToast(i18nT('maintenance.db_vacuum.running', 'Running VACUUM…'), 'info');
        const r = await api.post('/api/maintenance/db/vacuum', { confirm: true });
        if (!r?.started && !r?.success) throw new Error('Failed to start');
    } catch (e) {
        if (e?.data?.code === 'ALREADY_RUNNING') {
            showToast(
                i18nT(
                    'jobs.already_running',
                    'Already running on another tab — waiting for it to finish.',
                ),
                'info',
            );
            return;
        }
        showToast(
            i18nTf('maintenance.failed', { msg: e.message }, `Failed: ${e.message}`),
            'error',
        );
    }
}

// Wire all `*_done` WS subscribers + button hydration once per session.
// Done events fire here regardless of which client started the job, so
// a phone-triggered VACUUM still pops a result toast on the desktop.
let _maintWsWired = false;
function wireMaintenanceJobToasts() {
    if (_maintWsWired) return;
    _maintWsWired = true;

    // files/verify
    ws.on('files_verify_done', (m) => {
        if (m?.error) {
            const msg = i18nTf('maintenance.failed', { msg: m.error }, `Failed: ${m.error}`);
            showToast(msg, 'error');
            // Persist failures to the bell so the operator sees them after
            // the toast auto-dismisses (especially relevant for jobs that
            // started on another device).
            import('./header-mobile.js')
                .then((mod) =>
                    mod.pushLogToNotify({
                        level: 'error',
                        source: 'verify',
                        msg,
                        ts: Date.now(),
                    }),
                )
                .catch(() => {});
            return;
        }
        const scanned = m?.scanned ?? 0;
        const pruned = m?.pruned ?? 0;
        const msg = i18nTf(
            'maintenance.verify.done',
            { scanned, pruned },
            `Verified ${scanned} files — pruned ${pruned} missing rows`,
        );
        showToast(msg, pruned > 0 ? 'warning' : 'success');
        import('./header-mobile.js')
            .then((mod) =>
                mod.pushLogToNotify({
                    level: pruned > 0 ? 'warn' : 'info',
                    source: 'verify',
                    msg,
                    ts: Date.now(),
                }),
            )
            .catch(() => {});
    });

    // db/integrity
    wireJobButton({
        btn: document.getElementById('maint-db-check-btn'),
        statusUrl: '/api/maintenance/db/integrity/status',
        eventPrefix: 'db_integrity',
        runUrl: '/api/maintenance/db/integrity',
        attachClick: false,
    });
    ws.on('db_integrity_done', (m) => {
        if (m?.error) {
            showToast(
                i18nTf('maintenance.failed', { msg: m.error }, `Failed: ${m.error}`),
                'error',
            );
            return;
        }
        if (m?.ok) {
            showToast(i18nT('maintenance.db_check.ok', 'Database integrity: ok'), 'success');
        } else {
            const msg = (m?.messages || []).slice(0, 3).join(' / ') || 'unknown';
            showToast(
                i18nTf('maintenance.db_check.bad', { msg }, `Database issues: ${msg}`),
                'error',
            );
        }
    });

    // db/vacuum — confirm sheet handled by maintDbVacuum, so the
    // wireJobButton click is suppressed (would double-POST otherwise).
    wireJobButton({
        btn: document.getElementById('maint-db-vacuum-btn'),
        statusUrl: '/api/maintenance/db/vacuum/status',
        eventPrefix: 'db_vacuum',
        runUrl: '/api/maintenance/db/vacuum',
        runBody: { confirm: true },
        attachClick: false,
    });
    ws.on('db_vacuum_done', (m) => {
        if (m?.error) {
            showToast(
                i18nTf('maintenance.failed', { msg: m.error }, `Failed: ${m.error}`),
                'error',
            );
            return;
        }
        const reclaimed = formatBytesShort(m?.reclaimedBytes || 0);
        showToast(
            i18nTf(
                'maintenance.db_vacuum.done',
                { bytes: reclaimed },
                `VACUUM done — reclaimed ${reclaimed}`,
            ),
            'success',
        );
    });

    // restart-monitor
    ws.on('restart_monitor_done', (m) => {
        if (m?.error) {
            showToast(
                i18nTf('maintenance.failed', { msg: m.error }, `Failed: ${m.error}`),
                'error',
            );
            return;
        }
        if (m?.restarted) {
            showToast(i18nT('maintenance.restart.done', 'Monitor restarted'), 'success');
        } else {
            showToast(
                m?.note || i18nT('maintenance.restart.idle', 'Monitor was not running.'),
                'info',
            );
        }
    });

    // resync-dialogs
    ws.on('resync_dialogs_done', (m) => {
        if (m?.error) {
            showToast(
                i18nTf('maintenance.failed', { msg: m.error }, `Failed: ${m.error}`),
                'error',
            );
            return;
        }
        showToast(
            i18nTf(
                'maintenance.resync.done',
                { updated: m?.updated || 0, scanned: m?.scanned || 0 },
                `Resynced ${m?.updated || 0} of ${m?.scanned || 0} groups`,
            ),
            'success',
        );
    });
}

let autoClearTimer = null;

async function maintRevokeAllSessions() {
    if (
        !(await confirmSheet({
            title: i18nT('maintenance.signout_all.title', 'Sign out everywhere'),
            message: i18nT(
                'maintenance.signout_all.confirm',
                'Sign out every browser? You will be redirected to the login page.',
            ),
            confirmLabel: i18nT('maintenance.signout_all.action', 'Sign out all'),
            danger: true,
        }))
    )
        return;
    // Require the dashboard password — without it a stolen cookie could
    // mass-evict everyone else off the dashboard.
    const password = await promptSheet({
        title: i18nT('maintenance.signout_all.title', 'Sign out everywhere'),
        message: i18nT(
            'maintenance.signout_all.password_prompt',
            'Enter your dashboard password to sign out every browser:',
        ),
        inputType: 'password',
        confirmLabel: i18nT('maintenance.signout_all.action', 'Sign out all'),
    });
    if (password == null || password === '') return;
    try {
        await api.post('/api/maintenance/sessions/revoke-all', { confirm: true, password });
        showToast(i18nT('maintenance.signout_all.done', 'All sessions revoked'), 'success');
        setTimeout(() => {
            window.location.href = '/login.html';
        }, 600);
    } catch (e) {
        showToast(
            i18nTf('maintenance.failed', { msg: e.message }, `Failed: ${e.message}`),
            'error',
        );
    }
}

// Tiny formatter so we don't pull in utils.formatBytes (which has slightly
// different output). KB-based; locale-agnostic.
function formatBytesShort(bytes) {
    const n = Number(bytes) || 0;
    if (n < 1024) return n + ' B';
    const units = ['KB', 'MB', 'GB', 'TB'];
    let v = n / 1024;
    let i = 0;
    while (v >= 1024 && i < units.length - 1) {
        v /= 1024;
        i++;
    }
    return v.toFixed(v >= 10 ? 0 : 1) + ' ' + units[i];
}

// Content-Security-Policy editor (Settings -> Dashboard security). The markup
// is built here (not in index.html) and inserted before the guest-access block.
const _cspToggle = (id) => `<div id="${id}" class="tg-toggle shrink-0"></div>`;
function _cspSectionHtml() {
    const t = i18nT;
    return `<h4 class="text-tg-text text-sm font-medium mb-1 flex items-center gap-2">
            <i class="ri-shield-check-line text-tg-blue"></i>
            <span>${escapeHtml(t('settings.csp.title', 'Content Security Policy'))}</span>
        </h4>
        <p class="text-xs text-tg-textSecondary mb-3">${escapeHtml(t('settings.csp.help', 'Controls which sites the dashboard may load scripts, styles, fonts, images and frames from. One source per line. Changes apply on the next request. If you lock yourself out, start the server with TGDL_CSP=off.'))}</p>
        <p id="csp-env-note" class="hidden text-xs text-amber-300 mb-2">${escapeHtml(t('settings.csp.env_off', 'TGDL_CSP=off is set on the server: CSP is disabled regardless of these settings.'))}</p>
        <div class="flex items-center justify-between gap-3 py-1">
            <div class="text-tg-text text-sm">${escapeHtml(t('settings.csp.enabled', 'Enable CSP'))}</div>
            ${_cspToggle('setting-csp-enabled')}
        </div>
        <p id="csp-warn-off" class="hidden text-xs text-amber-300 mb-2">${escapeHtml(t('settings.csp.warn_off', 'CSP is off: the browser will not restrict what the dashboard can load.'))}</p>
        <div class="flex items-start justify-between gap-3 py-1">
            <div class="min-w-0">
                <div class="text-tg-text text-sm">${escapeHtml(t('settings.csp.report_only', 'Report-only'))}</div>
                <p class="text-xs text-tg-textSecondary mt-0.5">${escapeHtml(t('settings.csp.report_only_help', 'Violations are logged in the browser console but not blocked.'))}</p>
            </div>
            ${_cspToggle('setting-csp-report-only')}
        </div>
        <div id="csp-directives" class="space-y-3 mt-2"></div>
        <div class="flex gap-2 mt-3">
            <button id="csp-save-btn" type="button" class="tg-btn-secondary text-sm flex-1">${escapeHtml(t('settings.csp.save', 'Save'))}</button>
            <button id="csp-reset-btn" type="button" class="tg-btn-secondary text-sm flex-1">${escapeHtml(t('settings.csp.reset', 'Reset to defaults'))}</button>
        </div>`;
}

async function setupCspEditor(config) {
    const card = document.getElementById('settings-card-security');
    if (!card) return;
    let sec = document.getElementById('csp-section');
    if (!sec) {
        sec = document.createElement('div');
        sec.id = 'csp-section';
        sec.className = 'mt-4 pt-4 border-t border-tg-border/50';
        const guest = card.querySelector('#setting-guest-enabled')?.closest('.mt-4');
        if (guest) guest.before(sec);
        else card.querySelector('.space-y-3')?.append(sec);
    }
    sec.innerHTML = _cspSectionHtml();
    const box = document.getElementById('csp-directives');
    const enabledT = document.getElementById('setting-csp-enabled');
    const reportT = document.getElementById('setting-csp-report-only');
    if (!box || !enabledT || !reportT) return;
    let info;
    try {
        info = await api.get('/api/csp');
    } catch {
        sec.remove(); // guests / older server
        return;
    }
    const defaults = info.defaults;
    const warn = () =>
        document
            .getElementById('csp-warn-off')
            ?.classList.toggle('hidden', enabledT.classList.contains('active'));
    const render = (csp) => {
        enabledT.classList.toggle('active', csp.enabled !== false);
        reportT.classList.toggle('active', csp.reportOnly === true);
        const dirs = csp.directives || defaults.directives;
        box.innerHTML = Object.keys(defaults.directives)
            .map(
                (name) => `<div>
                    <label class="text-tg-text text-xs block mb-1"><code>${escapeHtml(name)}</code></label>
                    <textarea data-csp-dir="${escapeHtml(name)}" rows="${Math.max(2, (dirs[name] || []).length)}" spellcheck="false" class="tg-input w-full text-xs font-mono">${escapeHtml((dirs[name] || []).join('\n'))}</textarea>
                </div>`,
            )
            .join('');
        warn();
    };
    render(config.web?.csp || defaults);
    document.getElementById('csp-env-note')?.classList.toggle('hidden', !info.envOff);
    for (const t of [enabledT, reportT]) {
        t.onclick = (e) => {
            e.preventDefault();
            t.classList.toggle('active');
            warn();
        };
    }
    const fail = (err) =>
        showToast(
            i18nTf('toast.save_failed', { msg: err.message }, `Save failed: ${err.message}`),
            'error',
        );
    document.getElementById('csp-save-btn').onclick = async () => {
        const directives = {};
        for (const ta of box.querySelectorAll('textarea[data-csp-dir]')) {
            directives[ta.dataset.cspDir] = ta.value
                .split('\n')
                .map((l) => l.trim())
                .filter(Boolean);
        }
        const csp = {
            enabled: enabledT.classList.contains('active'),
            reportOnly: reportT.classList.contains('active'),
            directives,
        };
        try {
            await api.post('/api/config', { web: { csp } });
            config.web = { ...(config.web || {}), csp };
            showToast(
                i18nT('settings.csp.saved', 'CSP saved. Applies on the next request.'),
                'success',
            );
        } catch (err) {
            fail(err);
        }
    };
    document.getElementById('csp-reset-btn').onclick = async () => {
        try {
            await api.post('/api/config', { web: { csp: null } });
            if (config.web) delete config.web.csp;
            render(defaults);
            showToast(i18nT('settings.csp.reset_done', 'CSP reset to defaults.'), 'info');
        } catch (err) {
            fail(err);
        }
    };
}

// Keep the computer awake (#135): the server reports whether it is holding
// sleep right now; the line under the setting shows it.
export function renderPowerStatus(st) {
    if (!st) return;
    const el = document.getElementById('setting-prevent-sleep-status');
    if (!el) return;
    el.classList.remove('hidden', 'text-tg-green', 'text-red-400', 'text-tg-textSecondary');
    if (st.error) {
        el.classList.add('text-red-400');
        el.textContent = i18nTf('settings.download.prevent_sleep.error', { msg: st.error }, `Could not keep the computer awake: ${st.error}`);
    } else if (st.active) {
        el.classList.add('text-tg-green');
        const reason = i18nT(`power.reason.${st.reasonCode}`, st.reason || '');
        el.textContent = i18nTf('settings.download.prevent_sleep.active', { reason }, `Keeping the computer awake now (${reason}).`);
    } else if (st.mode && st.mode !== 'off') {
        el.classList.add('text-tg-textSecondary');
        el.textContent = i18nT('settings.download.prevent_sleep.idle', 'Nothing is running, so the computer may sleep.');
    } else {
        el.classList.add('hidden');
    }
}

async function loadPowerStatus() {
    if (document.body.dataset.role === 'guest') return;
    try {
        renderPowerStatus(await api.get('/api/power/status'));
    } catch {
        /* status is informational only */
    }
}

ws.on('power_status', (m) => renderPowerStatus(m));

// Download order (#140): download.schedule = {policy, thresholdMB, maxWaitMin}.
const SCHEDULE_POLICIES = ['order', 'smallest', 'largest', 'threshold'];

function syncScheduleFields() {
    const policy = document.getElementById('setting-schedule-policy')?.value || 'order';
    document.getElementById('setting-schedule-threshold-wrap')?.classList.toggle('hidden', policy !== 'threshold');
    document.getElementById('setting-schedule-maxwait-wrap')?.classList.toggle('hidden', policy === 'order');
}

function bindSchedule(raw) {
    const sch = raw && typeof raw === 'object' ? raw : {};
    const policy = document.getElementById('setting-schedule-policy');
    const threshold = document.getElementById('setting-schedule-threshold');
    const maxWait = document.getElementById('setting-schedule-maxwait');
    if (policy) {
        policy.value = SCHEDULE_POLICIES.includes(sch.policy) ? sch.policy : 'order';
        if (!policy.dataset.wired) {
            policy.dataset.wired = '1';
            policy.addEventListener('change', syncScheduleFields);
        }
    }
    const t = Number(sch.thresholdMB);
    if (threshold) threshold.value = Number.isFinite(t) && t > 0 ? String(t) : '50';
    const w = Number(sch.maxWaitMin);
    if (maxWait) maxWait.value = Number.isInteger(w) && w >= 0 ? String(w) : '120';
    syncScheduleFields();
}

// ---- #147 low-disk pause: download.minFreeGB (GB, default 1, 0 = off) ----
function bindMinFreeGB(raw) {
    const el = document.getElementById('setting-min-free-gb');
    if (!el) return;
    const n = Number(raw);
    el.value = raw == null || !Number.isFinite(n) || n < 0 ? '1' : String(n);
}

function readMinFreeGB() {
    const raw = document.getElementById('setting-min-free-gb')?.value;
    const n = Number(raw);
    if (raw == null || raw === '' || !Number.isFinite(n) || n < 0) return 1;
    return Math.min(n, 1048576);
}
// ---- end #147 ----

function readSchedule() {
    const policy = document.getElementById('setting-schedule-policy')?.value;
    const t = Number(document.getElementById('setting-schedule-threshold')?.value);
    const w = Number(document.getElementById('setting-schedule-maxwait')?.value);
    return {
        policy: SCHEDULE_POLICIES.includes(policy) ? policy : 'order',
        thresholdMB: Number.isFinite(t) && t > 0 ? Math.min(t, 1048576) : 50,
        maxWaitMin: Number.isFinite(w) && w >= 0 ? Math.min(Math.round(w), 10080) : 120,
    };
}
