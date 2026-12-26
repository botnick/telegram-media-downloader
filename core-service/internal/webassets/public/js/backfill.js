// Backfill page — dedicated top-level surface for the History Backfill
// feature (formerly buried in the Group Settings modal). Three stacked
// cards: active jobs, start a new backfill, recent jobs (last 30 days).
//
// Server contract:
//   GET  /api/history/jobs               → { active: [...], past: [...] }
//   GET  /api/history/defaults           → { defaultMode, modes }
//   POST /api/history { groupId, limit, mode, minDate, offsetDate, startFrom } → { jobId, ... }
//   POST /api/history/:jobId/cancel
//
// WS events consumed:
//   history_progress  — patches a row in place
//   history_done      — flashes green ~2 s then drops the row
//   history_error     — flashes red, drops the row, shows toast
//   history_cancelled — flashes amber, drops the row, shows toast
//
// State is intentionally local — only the active-jobs map and the
// preselected group survive between renders. Recent jobs come from the
// server's kv['history_jobs'] row (SQLite) via /api/history/jobs so a
// tab refresh always shows the canonical list.

import { state, getGroupName } from './store.js';
import { api } from './api.js';
import { ws } from './ws.js';
import { escapeHtml, showToast } from './utils.js';
import { t as i18nT, tf as i18nTf, applyToDOM as applyI18n } from './i18n.js';
import { confirmSheet, openSheet } from './sheet.js';
import { whenHistoryIdle } from './overlay-history.js';
import {
    accessAdvice,
    accessBadgeHtml,
    accessFor,
    accessReason,
    isBlockedAccess,
    recheckChat,
} from './chat-access.js';

const PRESETS = [
    { value: 100, key: 'backfill.preset.last_100', fallback: 'Last 100' },
    { value: 1000, key: 'backfill.preset.last_1k', fallback: 'Last 1k' },
    { value: 10000, key: 'backfill.preset.last_10k', fallback: 'Last 10k' },
    { value: 0, key: 'backfill.preset.all', fallback: 'All' },
];

const activeJobs = new Map(); // jobId → { id, group, groupId, processed, downloaded, limit, startedAt, ... }
let recentJobs = []; // server-provided list of finished jobs
let selectedGroupId = null;
let initialised = false;
let elapsedTimer = null;

// ────────────────────────────────────────────────────────────────────
// Public API
// ────────────────────────────────────────────────────────────────────

export function initBackfillPage() {
    if (initialised) return;
    initialised = true;

    setupGroupPicker();
    setupPageOptions();
    setupStartButton();

    // Recent backfills "Clear all" — wired once, button stays hidden until
    // there's at least one row to clear (renderRecent toggles visibility).
    const clearBtn = document.getElementById('backfill-recent-clear');
    if (clearBtn) clearBtn.addEventListener('click', clearAllRecent);

    // WS event handlers — keep the page reactive even when the user
    // isn't currently looking at it (so re-opening shows a fresh state).
    ws.on('history_progress', onProgress);
    ws.on('history_done', onDone);
    ws.on('history_error', onError);
    ws.on('history_cancelled', onCancelled);
    // Server still emits this transitional event when a cancel is
    // requested but the loop hasn't bailed yet — surface it as a status.
    ws.on('history_cancelling', onCancelling);
    // Cross-tab: another admin tab deleted a row → drop it locally too.
    ws.on('history_deleted', (m) => {
        if (!m?.jobId) return;
        recentJobs = recentJobs.filter((j) => String(j.id) !== String(m.jobId));
        renderRecent();
    });
    ws.on('history_cleared', () => {
        recentJobs = recentJobs.filter((j) => j.state === 'running');
        renderRecent();
    });
}

/**
 * Called whenever the route lands on #/backfill (or #/backfill/<groupId>).
 * Loads the latest server-side snapshot and renders all three cards.
 */
export async function showBackfillPage(params = {}) {
    initBackfillPage();
    await Promise.all([refreshFromServer(), applyDefaultMode(pageOpts)]);
    if (params.groupId) preselectGroup(params.groupId);
    renderAll();
    startElapsedTimer();
}

/**
 * Called by the modal's quick-shortcut buttons — opens this page with a
 * group preselected and a limit applied (but doesn't auto-start, so the
 * user still has the chance to back out).
 */
export function deepLinkFromModal(groupId, limit) {
    selectedGroupId = String(groupId);
    Object.assign(pageOpts, newBackfillOptions(limit === 0 || limit === '0' ? 0 : parseInt(limit, 10) || 100));
    // Hand off to the router — the route handler calls showBackfillPage()
    // which renders everything in the right order.
    // The Group Settings modal was just closed, which steps back over its
    // history entry asynchronously — navigate once that has landed.
    whenHistoryIdle(() => {
        location.hash = `#/backfill/${encodeURIComponent(String(groupId))}`;
    });
}

// ────────────────────────────────────────────────────────────────────
// One-step backfill sheet — pick how far back + Start in one place, then
// follow the job's progress right there. Opened from Group Settings →
// Data, the empty chat gallery and the chat header menu. The Backfill
// page keeps the full picture (every running job + history).
// ────────────────────────────────────────────────────────────────────

// ────────────────────────────────────────────────────────────────────
// Shared backfill options (#147) — one renderer for the per-chat sheet
// and the Backfill page: mode, how many messages, optional date window
// and an optional "start from message" (ID or t.me link).
// ────────────────────────────────────────────────────────────────────

const MODES = [
    {
        value: 'pull-older',
        key: 'backfill.mode.pull_older',
        fallback: 'Pull older',
        helpKey: 'backfill.mode.pull_older_help',
        help: 'Continue further back from the oldest message already downloaded.',
    },
    {
        value: 'catch-up',
        key: 'backfill.mode.catch_up',
        fallback: 'Catch up',
        helpKey: 'backfill.mode.catch_up_help',
        help: 'Get messages sent after the newest one already downloaded.',
    },
    {
        value: 'rescan',
        key: 'backfill.mode.rescan',
        fallback: 'Rescan',
        helpKey: 'backfill.mode.rescan_help',
        help: 'Go through messages again and re-check files already downloaded.',
    },
    {
        value: 'from-first',
        key: 'backfill.mode.from_first',
        fallback: 'From the first message',
        helpKey: 'backfill.mode.from_first_help',
        help: 'Starts at the very first message of the chat and moves forward, so files are queued in the order they were posted.',
    },
];

// from-first walks oldest to newest (#151): it counts from the start of the
// chat and takes no date window.
const FROM_FIRST = 'from-first';

/** "Last N" / "First N" / "All" for a run's message limit. */
function limitLabel(limit, mode, allKey = 'backfill.preset.all', allFallback = 'All') {
    if (limit === null || limit === undefined || limit === 0) return i18nT(allKey, allFallback);
    const n = formatLimit(limit);
    return mode === FROM_FIRST
        ? i18nTf('backfill.preset.first_n', { n }, `First ${n}`)
        : i18nTf('backfill.preset.last_n', { n }, `Last ${n}`);
}

function presetLabel(x, mode) {
    return mode === FROM_FIRST && x.value > 0 ? limitLabel(x.value, mode) : i18nT(x.key, x.fallback);
}

function limitHeading(mode) {
    return mode === FROM_FIRST
        ? i18nT('backfill.sheet.how_many', 'How many messages?')
        : i18nT('backfill.sheet.how_far', 'How far back?');
}

function startHelp(mode) {
    return mode === FROM_FIRST
        ? i18nT('backfill.options.start_help_first', 'Begins at this message and goes newer. A link must be from this chat.')
        : i18nT('backfill.options.start_help', 'Begins at this message instead of the newest one and goes older. A link must be from this chat.');
}

function modeLabel(mode) {
    const m = MODES.find((x) => x.value === mode);
    return m ? i18nT(m.key, m.fallback) : '';
}

/** Fresh form state. mode null = not chosen yet (the default fills it). */
function newBackfillOptions(limit = 100) {
    const preset = PRESETS.some((p) => p.value === limit);
    return {
        mode: null,
        modeTouched: false,
        limit: preset ? limit : 100,
        custom: preset ? '' : String(limit),
        fromDate: '',
        toDate: '',
        start: '',
    };
}

// Server default (Settings → Advanced → history.defaultMode). A run's own
// choice never changes the setting.
async function applyDefaultMode(st) {
    let mode = 'pull-older';
    try {
        const r = await api.get('/api/history/defaults');
        if (MODES.some((m) => m.value === r?.defaultMode)) mode = r.defaultMode;
    } catch {}
    if (!st.modeTouched) st.mode = mode;
    return mode;
}

function optionsLimit(st) {
    if (st.custom.trim()) {
        const v = parseInt(st.custom, 10);
        if (!Number.isFinite(v) || v < 1) return null;
        return Math.min(50000, v);
    }
    return st.limit;
}

function backfillOptionsHtml(st, p) {
    const lim = optionsLimit(st);
    const mode = st.mode || 'pull-older';
    const more = !!(st.moreOpen || st.fromDate || st.toDate || st.start.trim());
    return `
        <div class="bf-label" id="${p}-mode-label">${escapeHtml(i18nT('backfill.mode.label', 'What to fetch'))}</div>
        <div class="flex flex-col gap-1" role="radiogroup" aria-labelledby="${p}-mode-label">
            ${MODES.map(
                (m) => `<label class="flex items-start gap-2 p-2 rounded-lg border cursor-pointer ${m.value === mode ? 'border-tg-blue' : 'border-tg-border'}" data-bf-mode-row="${m.value}">
                    <input type="radio" name="${p}-mode" value="${m.value}" class="accent-tg-blue mt-1" data-bf-mode ${m.value === mode ? 'checked' : ''}>
                    <span class="min-w-0"><span class="block text-sm text-tg-text">${escapeHtml(i18nT(m.key, m.fallback))}</span><span class="bf-help block">${escapeHtml(i18nT(m.helpKey, m.help))}</span></span>
                </label>`,
            ).join('')}
        </div>
        <div class="bf-label" id="${p}-limit-label" data-bf-limit-label>${escapeHtml(limitHeading(mode))}</div>
        <div class="gf-seg" role="radiogroup" aria-labelledby="${p}-limit-label">
            ${PRESETS.map(
                (x) => `<button type="button" role="radio" class="gf-seg-btn bf-preset" data-bf-limit="${x.value}"
                    aria-checked="${!st.custom.trim() && x.value === st.limit ? 'true' : 'false'}"><span data-bf-preset-label>${escapeHtml(presetLabel(x, mode))}</span></button>`,
            ).join('')}
        </div>
        <label class="bf-custom">
            <span class="sr-only">${escapeHtml(i18nT('backfill.start.custom_limit_placeholder', 'Custom limit (1–50,000)'))}</span>
            <input type="number" inputmode="numeric" min="1" max="50000" class="tg-input bf-custom-input w-full"
                data-bf-custom value="${escapeHtml(st.custom)}"
                placeholder="${escapeHtml(i18nT('backfill.sheet.custom_placeholder', 'Or type a number of messages (1–50,000)'))}">
        </label>
        <p class="bf-warn ${lim === 0 ? '' : 'hidden'}" data-bf-warn>
            <i class="ri-error-warning-line" aria-hidden="true"></i>
            <span>${escapeHtml(i18nT('backfill.start.warn_all', 'Pulling all history may download tens of thousands of files and take hours.'))}</span>
        </p>
        <details data-bf-more ${more ? 'open' : ''}>
            <summary class="text-sm text-tg-blue cursor-pointer">${escapeHtml(i18nT('backfill.options.more', 'More options'))}</summary>
            <div data-bf-dates class="${mode === FROM_FIRST ? 'hidden' : ''}">
            <div class="bf-label mt-2" id="${p}-dates-label">${escapeHtml(i18nT('backfill.sheet.dates', 'Sent between (optional)'))}</div>
            <div class="grid grid-cols-2 gap-2 mt-2" role="group" aria-labelledby="${p}-dates-label">
                <label>
                    <span class="bf-help">${escapeHtml(i18nT('backfill.sheet.date_from', 'From'))}</span>
                    <input type="date" class="tg-input bf-custom-input w-full" data-bf-from value="${escapeHtml(st.fromDate)}">
                </label>
                <label>
                    <span class="bf-help">${escapeHtml(i18nT('backfill.sheet.date_to', 'To'))}</span>
                    <input type="date" class="tg-input bf-custom-input w-full" data-bf-to value="${escapeHtml(st.toDate)}">
                </label>
            </div>
            </div>
            <label class="block mt-2">
                <span class="bf-label block mb-2">${escapeHtml(i18nT('backfill.options.start', 'Start from message (optional)'))}</span>
                <input type="text" inputmode="url" autocomplete="off" spellcheck="false" class="tg-input bf-custom-input w-full" data-bf-start-from
                    value="${escapeHtml(st.start)}"
                    placeholder="${escapeHtml(i18nT('backfill.options.start_placeholder', 'Message ID or t.me link'))}">
                <span class="bf-help block" data-bf-start-help>${escapeHtml(startHelp(mode))}</span>
            </label>
        </details>`;
}

// Delegated handlers — return true when the caller should re-render.
function onOptionsClick(e, st) {
    const preset = e.target.closest('[data-bf-limit]');
    if (!preset) return false;
    // The caller re-renders the form; keep "More options" as the user left it.
    st.moreOpen = !!e.currentTarget?.querySelector?.('[data-bf-more]')?.open;
    st.limit = parseInt(preset.dataset.bfLimit, 10);
    st.custom = '';
    return true;
}

function onOptionsInput(e, st, host) {
    const t = e.target;
    if (t.matches('[data-bf-mode]')) {
        st.mode = t.value;
        st.modeTouched = true;
        host.querySelectorAll('[data-bf-mode-row]').forEach((row) => {
            const on = row.dataset.bfModeRow === st.mode;
            row.classList.toggle('border-tg-blue', on);
            row.classList.toggle('border-tg-border', !on);
        });
        // from-first takes no date window and counts from the chat's start.
        host.querySelector('[data-bf-dates]')?.classList.toggle('hidden', st.mode === FROM_FIRST);
        const heading = host.querySelector('[data-bf-limit-label]');
        if (heading) heading.textContent = limitHeading(st.mode);
        const help = host.querySelector('[data-bf-start-help]');
        if (help) help.textContent = startHelp(st.mode);
        host.querySelectorAll('[data-bf-limit]').forEach((b) => {
            const x = PRESETS.find((p) => p.value === Number(b.dataset.bfLimit));
            const label = b.querySelector('[data-bf-preset-label]');
            if (x && label) label.textContent = presetLabel(x, st.mode);
        });
    } else if (t.matches('[data-bf-from]')) st.fromDate = t.value;
    else if (t.matches('[data-bf-to]')) st.toDate = t.value;
    else if (t.matches('[data-bf-start-from]')) st.start = t.value;
    else if (t.matches('[data-bf-custom]')) {
        st.custom = t.value;
        host.querySelectorAll('[data-bf-limit]').forEach((b) =>
            b.setAttribute(
                'aria-checked',
                !st.custom.trim() && Number(b.dataset.bfLimit) === st.limit ? 'true' : 'false',
            ),
        );
    } else return;
    host.querySelector('[data-bf-warn]')?.classList.toggle('hidden', optionsLimit(st) !== 0);
}

/** Request fields for POST /api/history, or { error }. */
function optionsBody(st) {
    const limit = optionsLimit(st);
    if (limit === null) return { error: i18nT('backfill.start.warn_limit', 'Enter a valid limit.') };
    // Local-day window → unix seconds: minDate is the start of the first
    // day, offsetDate (Telegram's "sent before") the start of the day
    // after the last one.
    const dayStart = (ymd, plusDays = 0) => {
        const [y, m, d] = ymd.split('-').map(Number);
        return Math.floor(new Date(y, m - 1, d + plusDays).getTime() / 1000);
    };
    const body = { limit, mode: st.mode || 'pull-older' };
    // A date window hidden by from-first is not sent.
    if (st.fromDate && body.mode !== FROM_FIRST) body.minDate = dayStart(st.fromDate);
    if (st.toDate && body.mode !== FROM_FIRST) body.offsetDate = dayStart(st.toDate, 1);
    if (body.minDate && body.offsetDate && body.minDate >= body.offsetDate) {
        return { error: i18nT('backfill.sheet.dates_invalid', 'The start date must not be after the end date.') };
    }
    const start = st.start.trim();
    if (start) {
        if (/^#?\d+$/.test(start) && !(Number(start.replace('#', '')) <= 2147483647)) {
            return { error: i18nT('backfill.options.start_invalid', 'Enter a message ID or a t.me link to a message.') };
        }
        body.startFrom = start;
    }
    return { body, limit };
}

// Unix seconds → local YYYY-MM-DD (for "Run again").
function ymd(sec, minusDays = 0) {
    const d = new Date(sec * 1000);
    d.setDate(d.getDate() - minusDays);
    const pad = (n) => String(n).padStart(2, '0');
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

/**
 * @param {string} groupId
 * @param {{ limit?: number }} [opts]  preselected limit (0 = all history)
 */
export function openBackfillSheet(groupId, opts = {}) {
    const gid = String(groupId);
    const groupName = getGroupName(gid, { fallback: gid });
    const initial = Number.isFinite(Number(opts.limit)) ? Number(opts.limit) : 100;
    const st = newBackfillOptions(initial);
    if (opts.mode) {
        st.mode = opts.mode;
        st.modeTouched = true;
    }
    let jobId = null;
    let job = null; // { processed, downloaded, limit, state, error, startedAt }
    let timer = null;
    const unsubs = [];

    const root = document.createElement('div');
    root.className = 'bf-sheet';
    const handle = openSheet({
        title: i18nT('backfill.sheet.title', 'Backfill older messages'),
        content: root,
        size: 'sm',
        onClose: () => {
            for (const u of unsubs) u();
            if (timer) clearInterval(timer);
        },
    });

    const effective = () => optionsLimit(st);

    const targetLabel = (lim, mode) => limitLabel(lim, mode, 'backfill.sheet.target_all', 'All history');

    function renderForm(message) {
        const lim = effective();
        root.innerHTML = `
            <div class="bf-chat">
                <span class="bf-chat-icon" aria-hidden="true"><i class="ri-chat-history-line"></i></span>
                <div class="min-w-0">
                    <div class="bf-chat-name">${escapeHtml(groupName)}</div>
                    <div class="bf-help">${escapeHtml(i18nT('backfill.sheet.help', 'Download photos, videos and files from messages sent before monitoring started. They go through the download queue.'))}</div>
                </div>
            </div>
            ${backfillOptionsHtml(st, 'bf-sheet')}
            ${message ? `<p class="bf-error" role="alert">${escapeHtml(message)}</p>` : ''}
            <button type="button" class="tg-btn bf-start" data-bf-start ${lim === null ? 'disabled' : ''}>
                <i class="ri-download-2-line" aria-hidden="true"></i>
                <span>${escapeHtml(i18nT('backfill.start.button', 'Start backfill'))}</span>
            </button>
            <a class="bf-link" href="#/backfill" data-bf-page>
                <i class="ri-history-line" aria-hidden="true"></i>
                <span>${escapeHtml(i18nT('backfill.sheet.see_all', 'All backfills and history'))}</span>
                <i class="ri-arrow-right-s-line" aria-hidden="true"></i>
            </a>`;
    }

    // A chat no account can read: say so instead of offering Start (the
    // server refuses it too — CHAT_UNREACHABLE — without a Telegram call).
    function renderRefusal(access) {
        root.innerHTML = `
            <div class="bf-refuse">
                <div class="bf-chat">
                    <span class="bf-chat-icon" aria-hidden="true"><i class="ri-chat-history-line"></i></span>
                    <div class="min-w-0">
                        <div class="bf-chat-name">${escapeHtml(groupName)}</div>
                        ${accessBadgeHtml(access)}
                    </div>
                </div>
                <p class="bf-error" role="alert">${escapeHtml(i18nT('access.backfill.refused', "Backfill can't start — no account can read this chat."))}</p>
                <p class="bf-help">${escapeHtml(accessReason(access))} ${escapeHtml(accessAdvice(access))}</p>
                <div class="bf-actions">
                    <button type="button" class="tg-btn bf-action" data-bf-recheck>
                        <i class="ri-refresh-line" aria-hidden="true"></i><span>${escapeHtml(i18nT('access.action.recheck', 'Check again'))}</span>
                    </button>
                    <button type="button" class="tg-btn-secondary bf-action" data-bf-close>${escapeHtml(i18nT('backfill.sheet.close_running', 'Close'))}</button>
                </div>
            </div>`;
    }

    function renderProgress() {
        const j = job || {};
        const processed = j.processed || 0;
        const downloaded = j.downloaded || 0;
        const pct =
            j.limit && j.limit > 0 ? Math.min(100, Math.round((processed / j.limit) * 100)) : null;
        const st = j.state || 'running';
        const title =
            st === 'done'
                ? i18nT('backfill.sheet.done', 'Backfill finished')
                : st === 'error'
                  ? i18nT('backfill.sheet.failed', 'Backfill failed')
                  : st === 'cancelled'
                    ? i18nT('backfill.sheet.cancelled', 'Backfill cancelled')
                    : i18nT('backfill.sheet.running', 'Backfill running');
        const icon =
            st === 'done'
                ? 'ri-checkbox-circle-fill bf-ok'
                : st === 'error'
                  ? 'ri-error-warning-fill bf-bad'
                  : st === 'cancelled'
                    ? 'ri-stop-circle-fill bf-muted'
                    : 'ri-loader-4-line bf-spin';
        const elapsed = formatElapsed(Date.now() - (j.startedAt || Date.now()));
        root.innerHTML = `
            <div class="bf-status" role="status" aria-live="polite">
                <i class="${icon}" aria-hidden="true"></i>
                <div class="min-w-0">
                    <div class="bf-status-title">${escapeHtml(title)}</div>
                    <div class="bf-help">${escapeHtml(groupName)} · ${escapeHtml(targetLabel(j.limit, j.mode))}${j.mode ? ` · ${escapeHtml(modeLabel(j.mode))}` : ''}</div>
                </div>
            </div>
            <div class="bf-bar" aria-hidden="true"><div class="bf-bar-fill ${pct === null && st === 'running' ? 'is-indeterminate' : ''}" style="width:${pct === null ? (st === 'running' ? 30 : 100) : pct}%"></div></div>
            <div class="bf-stats">
                <span><b>${processed.toLocaleString()}</b> ${escapeHtml(i18nT('backfill.sheet.checked', 'messages checked'))}</span>
                <span><b>${downloaded.toLocaleString()}</b> ${escapeHtml(i18nT('backfill.sheet.queued', 'files downloaded'))}</span>
                <span data-bf-elapsed>${escapeHtml(i18nTf('backfill.row.elapsed', { t: elapsed }, `elapsed ${elapsed}`))}</span>
            </div>
            ${st === 'error' && j.error ? `<p class="bf-error" role="alert">${escapeHtml(j.error)}</p>` : ''}
            <p class="bf-help">${escapeHtml(
                st === 'running'
                    ? i18nT(
                          'backfill.sheet.keeps_running',
                          'You can close this — the backfill keeps running. Follow it on the Backfill page; new files appear in the Queue and in this chat.',
                      )
                    : i18nT(
                          'backfill.sheet.find_files',
                          'New files are in this chat’s gallery. The Backfill page keeps the history.',
                      ),
            )}</p>
            <div class="bf-actions">
                <a class="tg-btn-secondary bf-action" href="#/backfill" data-bf-page>
                    <i class="ri-history-line" aria-hidden="true"></i><span>${escapeHtml(i18nT('backfill.sheet.open_page', 'Backfill page'))}</span>
                </a>
                <a class="tg-btn-secondary bf-action" href="#/queue" data-bf-page>
                    <i class="ri-download-cloud-2-line" aria-hidden="true"></i><span>${escapeHtml(i18nT('backfill.sheet.open_queue', 'Queue'))}</span>
                </a>
            </div>
            <div class="bf-footer">
                ${
                    st === 'running'
                        ? `<button type="button" class="bf-cancel" data-bf-cancel>
                            <i class="ri-stop-circle-line" aria-hidden="true"></i><span>${escapeHtml(i18nT('backfill.sheet.cancel', 'Stop backfill'))}</span>
                        </button>`
                        : '<span></span>'
                }
                <button type="button" class="tg-btn bf-close" data-bf-close>${escapeHtml(i18nT(st === 'running' ? 'backfill.sheet.close_running' : 'common.done', st === 'running' ? 'Close' : 'Done'))}</button>
            </div>`;
    }

    async function start() {
        if (isBlockedAccess(accessFor(gid))) {
            renderRefusal(accessFor(gid));
            return;
        }
        if ((state.allDialogs || []).find((d) => String(d.id) === String(gid))?.dmDisabled) return;
        const built = optionsBody(st);
        if (built.error) {
            renderForm(built.error);
            return;
        }
        const lim = built.limit;
        const body = { groupId: gid, ...built.body };
        const btn = root.querySelector('[data-bf-start]');
        if (btn) {
            btn.disabled = true;
            const span = btn.querySelector('span');
            if (span) span.textContent = i18nT('backfill.start.button_running', 'Starting…');
        }
        try {
            const r = await startHistory(body);
            jobId = r?.jobId || null;
            job = {
                processed: 0,
                downloaded: 0,
                limit: lim === 0 ? null : lim,
                mode: r?.mode || body.mode,
                state: 'running',
                startedAt: Date.now(),
            };
            if (jobId) {
                activeJobs.set(jobId, {
                    id: jobId,
                    group: groupName,
                    groupId: gid,
                    ...job,
                });
            }
            // No toast — the sheet itself switches to the live progress view.
            follow();
        } catch (e) {
            if (e?.status === 409 && e?.data?.code === 'ALREADY_RUNNING') {
                // Follow the job that's already running instead of failing.
                jobId = e.data.jobId || null;
                const known = jobId ? activeJobs.get(jobId) : null;
                job = {
                    processed: known?.processed || 0,
                    downloaded: known?.downloaded || 0,
                    limit: known?.limit ?? null,
                    state: 'running',
                    startedAt: known?.startedAt || Date.now(),
                };
                showToast(
                    i18nT(
                        'backfill.already_running',
                        'A backfill is already running for this group',
                    ),
                    'info',
                );
                follow();
                return;
            }
            if (e?.status === 409 && e?.data?.code === 'CHAT_UNREACHABLE') {
                renderRefusal(e.data.access || accessFor(gid));
                return;
            }
            if (e?.userCancelled) {
                renderForm();
                return;
            }
            renderForm(e?.data?.error || e?.message || i18nT('common.error', 'Error'));
        }
    }

    // Live progress for this job from the same WS events the page uses.
    function follow() {
        renderProgress();
        const mine = (m) => m && jobId && String(m.jobId) === String(jobId);
        unsubs.push(
            ws.on('history_progress', (m) => {
                if (!mine(m)) return;
                job.processed = m.processed ?? job.processed;
                job.downloaded = m.downloaded ?? job.downloaded;
                if (m.limit !== undefined) job.limit = m.limit;
                if (m.startedAt) job.startedAt = m.startedAt;
                renderProgress();
            }),
            ws.on('history_done', (m) => {
                if (!mine(m)) return;
                job.processed = m.processed ?? job.processed;
                job.downloaded = m.downloaded ?? job.downloaded;
                job.state = 'done';
                renderProgress();
            }),
            ws.on('history_error', (m) => {
                if (!mine(m)) return;
                job.state = 'error';
                job.error = m.error || '';
                renderProgress();
            }),
            ws.on('history_cancelled', (m) => {
                if (!mine(m)) return;
                job.state = 'cancelled';
                renderProgress();
            }),
        );
        timer = setInterval(() => {
            if (job?.state !== 'running') return;
            const el = root.querySelector('[data-bf-elapsed]');
            const t = formatElapsed(Date.now() - (job.startedAt || Date.now()));
            if (el) el.textContent = i18nTf('backfill.row.elapsed', { t }, `elapsed ${t}`);
        }, 1000);
    }

    root.addEventListener('click', async (e) => {
        if (onOptionsClick(e, st)) {
            renderForm();
            root.querySelector(`[data-bf-limit="${st.limit}"]`)?.focus();
            return;
        }
        if (e.target.closest('[data-bf-start]')) {
            start();
            return;
        }
        const recheck = e.target.closest('[data-bf-recheck]');
        if (recheck) {
            recheck.disabled = true;
            try {
                const r = await recheckChat(gid, { name: groupName });
                if (r?.state === 'ok') renderForm();
                else renderRefusal(r?.access || accessFor(gid));
            } catch (err) {
                recheck.disabled = false;
                showToast(err?.data?.error || err?.message || 'Failed', 'error');
            }
            return;
        }
        if (e.target.closest('[data-bf-page]')) {
            // Let the link navigate; the sheet steps back over its own
            // history entry first so the route change isn't undone.
            e.preventDefault();
            const href = e.target.closest('[data-bf-page]').getAttribute('href');
            handle.close();
            // Group Settings may sit under the sheet — close it too.
            window.closeGroupSettings?.();
            whenHistoryIdle(() => {
                location.hash = href;
            });
            return;
        }
        if (e.target.closest('[data-bf-close]')) {
            handle.close();
            return;
        }
        if (e.target.closest('[data-bf-cancel]') && jobId) {
            const btn = e.target.closest('[data-bf-cancel]');
            btn.disabled = true;
            try {
                await api.post(`/api/history/${encodeURIComponent(jobId)}/cancel`, {});
                if (job?.state === 'running') job.state = 'cancelling';
                const title = root.querySelector('.bf-status-title');
                if (title) title.textContent = i18nT('backfill.row.cancelling', 'cancelling…');
            } catch (err) {
                btn.disabled = false;
                showToast(
                    i18nTf(
                        'backfill.row.cancel_failed',
                        { msg: err.message },
                        `Cancel failed: ${err.message}`,
                    ),
                    'error',
                );
            }
        }
    });
    const onInput = (e) => {
        onOptionsInput(e, st, root);
        const startBtn = root.querySelector('[data-bf-start]');
        if (startBtn) startBtn.disabled = effective() === null;
    };
    root.addEventListener('input', onInput);
    root.addEventListener('change', onInput);
    root.addEventListener('keydown', (e) => {
        if (e.key === 'Enter' && e.target.matches('[data-bf-custom],[data-bf-start-from]')) {
            e.preventDefault();
            start();
        }
    });

    const access = accessFor(gid);
    if (isBlockedAccess(access)) renderRefusal(access);
    else {
        renderForm();
        // Preselect Settings' default mode unless the user already chose.
        applyDefaultMode(st).then(() => {
            if (jobId || st.modeTouched || !root.querySelector('[data-bf-start]')) return;
            const radio = root.querySelector(`[data-bf-mode][value="${st.mode}"]`);
            if (radio && !radio.checked) {
                radio.checked = true;
                radio.dispatchEvent(new Event('change', { bubbles: true }));
                st.modeTouched = false;
            }
        });
    }
    return handle;
}

// ────────────────────────────────────────────────────────────────────
// Server I/O
// ────────────────────────────────────────────────────────────────────

async function refreshFromServer() {
    try {
        const r = await api.get('/api/history/jobs');
        // Re-seed the in-memory active map from the server (covers
        // browser refreshes / first visits while a job is still running).
        const seen = new Set();
        for (const j of r.active || []) {
            seen.add(j.id);
            const existing = activeJobs.get(j.id) || {};
            activeJobs.set(j.id, { ...existing, ...j, retry: j.retry || null });
        }
        // Drop in-memory entries the server no longer reports active —
        // they finished while we were offline.
        for (const id of Array.from(activeJobs.keys())) {
            if (!seen.has(id)) activeJobs.delete(id);
        }
        recentJobs = (r.recent || r.past || []).slice(0, 30);
    } catch (e) {
        console.error('backfill: refreshFromServer', e);
    }
}

// ────────────────────────────────────────────────────────────────────
// WS handlers — patch state then re-render the affected card only.
// ────────────────────────────────────────────────────────────────────

function onProgress(m) {
    if (!m.jobId) return;
    const existing = activeJobs.get(m.jobId) || {};
    activeJobs.set(m.jobId, {
        ...existing,
        id: m.jobId,
        groupId: m.groupId || existing.groupId,
        group: m.group || existing.group,
        limit: m.limit !== undefined ? m.limit : existing.limit,
        startedAt: m.startedAt || existing.startedAt || Date.now(),
        processed: m.processed ?? existing.processed ?? 0,
        downloaded: m.downloaded ?? existing.downloaded ?? 0,
        // Set while a failed run waits to start again (#134); any other
        // progress means it is running again.
        retry: m.retry || null,
        state: 'running',
    });
    if (state.currentPage === 'backfill') renderActive();
}

function onDone(m) {
    if (!m.jobId) return;
    const existing = activeJobs.get(m.jobId);
    if (existing) {
        activeJobs.set(m.jobId, { ...existing, ...m, state: 'done', _flash: 'done' });
        if (state.currentPage === 'backfill') renderActive();
        // Drop the row after the green flash, then refresh recent.
        setTimeout(() => {
            activeJobs.delete(m.jobId);
            refreshFromServer().then(() => {
                if (state.currentPage === 'backfill') renderAll();
            });
        }, 2000);
    } else {
        // Job we never saw start — just refresh the recent list.
        refreshFromServer().then(() => {
            if (state.currentPage === 'backfill') renderAll();
        });
    }
}

function onError(m) {
    if (!m.jobId) return;
    const existing = activeJobs.get(m.jobId);
    if (existing) {
        activeJobs.set(m.jobId, { ...existing, state: 'error', error: m.error, _flash: 'error' });
        if (state.currentPage === 'backfill') renderActive();
        setTimeout(() => {
            activeJobs.delete(m.jobId);
            refreshFromServer().then(() => {
                if (state.currentPage === 'backfill') renderAll();
            });
        }, 2500);
    }
    showToast(
        i18nTf('backfill.row.failed', { msg: m.error || '' }, `Backfill failed: ${m.error || ''}`),
        'error',
    );
}

function onCancelled(m) {
    if (!m.jobId) return;
    const existing = activeJobs.get(m.jobId);
    if (existing) {
        activeJobs.set(m.jobId, { ...existing, state: 'cancelled', _flash: 'cancel' });
        if (state.currentPage === 'backfill') renderActive();
        setTimeout(() => {
            activeJobs.delete(m.jobId);
            refreshFromServer().then(() => {
                if (state.currentPage === 'backfill') renderAll();
            });
        }, 2000);
    }
    showToast(i18nT('toast.backfill_cancelled', 'Backfill cancelled'), 'info');
}

function onCancelling(m) {
    if (!m.jobId) return;
    const existing = activeJobs.get(m.jobId);
    if (existing) {
        activeJobs.set(m.jobId, { ...existing, state: 'cancelling' });
        if (state.currentPage === 'backfill') renderActive();
    }
}

// ────────────────────────────────────────────────────────────────────
// Card A — Active jobs
// ────────────────────────────────────────────────────────────────────

// Active-jobs render. Patch existing rows in place when possible (counters
// + progress bar + state badge) — full re-render kicks in only when a row
// is added or removed. A single delegated listener on the list root handles
// cancel + open-chat clicks so we don't rebind on every tick.
let _activeListWired = false;
function renderActive() {
    const list = document.getElementById('backfill-active-list');
    const empty = document.getElementById('backfill-active-empty');
    if (!list) return;

    const jobs = Array.from(activeJobs.values()).sort(
        (a, b) => (b.startedAt || 0) - (a.startedAt || 0),
    );

    if (jobs.length === 0) {
        list.innerHTML = '';
        empty?.classList.remove('hidden');
        return;
    }
    empty?.classList.add('hidden');

    // Wire delegation once — survives subsequent renders.
    if (!_activeListWired) {
        _activeListWired = true;
        list.addEventListener('click', (e) => {
            const cancelBtn = e.target.closest('[data-cancel-job]');
            if (cancelBtn) {
                cancelJob(cancelBtn.dataset.cancelJob);
                return;
            }
            const openChat = e.target.closest('[data-open-chat]');
            if (openChat) {
                e.preventDefault();
                location.hash = `#/viewer/${encodeURIComponent(openChat.dataset.openChat)}`;
            }
        });
    }

    // Walk the desired job order. Re-use existing row DOM nodes whose
    // job-id matches; patch the bytes that change (processed counter,
    // downloaded counter, elapsed, progress bar). Add/remove only the
    // rows that need it.
    const have = new Map();
    for (const node of Array.from(list.children)) {
        const id = node.dataset.jobRow;
        if (id) have.set(id, node);
    }
    const want = new Set();
    let prevSibling = null;
    for (const job of jobs) {
        const id = String(job.id);
        want.add(id);
        const existing = have.get(id);
        // Re-render the row when state shifts (running → done flash, etc.) —
        // the action buttons + colour change require a fresh DOM. While
        // simply running, patch in place.
        if (existing && !existing.dataset.flash && !job._flash && job.state === 'running') {
            _patchActiveRow(existing, job);
        } else {
            const fresh = document.createElement('div');
            fresh.innerHTML = renderActiveRow(job).trim();
            const row = fresh.firstElementChild;
            if (existing) existing.replaceWith(row);
            else if (prevSibling) prevSibling.after(row);
            else list.prepend(row);
            prevSibling = row;
            continue;
        }
        prevSibling = existing;
    }
    // Remove rows whose job is gone.
    for (const [id, node] of have) {
        if (!want.has(id)) node.remove();
    }
}

function _patchActiveRow(node, job) {
    const html = retryLine(job);
    const oldRetry = node.querySelector('[data-row-retry]');
    if (oldRetry?.outerHTML !== html) {
        oldRetry?.remove();
        if (html) node.querySelector('.min-w-0.flex-1')?.insertAdjacentHTML('beforeend', html);
    }
    const processed = job.processed || 0;
    const downloaded = job.downloaded || 0;
    const elapsed = formatElapsed(Date.now() - (job.startedAt || Date.now()));
    const procEl = node.querySelector('[data-row-processed]');
    if (procEl)
        procEl.textContent = i18nTf(
            'backfill.row.processed',
            { n: processed },
            `${processed} processed`,
        );
    const dlEl = node.querySelector('[data-row-downloaded]');
    if (dlEl)
        dlEl.textContent = i18nTf(
            'backfill.row.downloaded',
            { n: downloaded },
            `${downloaded} downloaded`,
        );
    const elEl = node.querySelector('[data-elapsed]');
    if (elEl) elEl.dataset.elapsed = job.startedAt || '';
    const elText = node.querySelector('[data-elapsed-text]');
    if (elText)
        elText.textContent = i18nTf('backfill.row.elapsed', { t: elapsed }, `elapsed ${elapsed}`);
    const bar = node.querySelector('[data-row-bar]');
    if (bar && job.limit && job.limit > 0) {
        const pct = Math.min(100, Math.round((processed / job.limit) * 100));
        bar.style.width = pct + '%';
    }
}

function retryLine(job) {
    const r = job.retry;
    if (!r || job._flash) return '';
    const at = new Date(r.at).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
    const text = i18nTf(
        'backfill.row.retrying',
        { at, n: r.attempt, max: r.max },
        `Stopped, starting again at ${at} (retry ${r.attempt} of ${r.max})`,
    );
    return `<div class="text-xs text-tg-warning mt-1 flex items-start gap-1" data-row-retry><i class="ri-restart-line mt-0.5"></i><span class="min-w-0"><span>${escapeHtml(text)}</span><span class="block text-tg-textSecondary truncate" title="${escapeHtml(r.error || '')}">${escapeHtml(r.error || '')}</span></span></div>`;
}

function renderActiveRow(job) {
    const id = String(job.id);
    const groupName = getGroupName(job.groupId, { fallback: job.group || job.groupId });
    const target = limitLabel(job.limit, job.mode);
    const processed = job.processed || 0;
    const downloaded = job.downloaded || 0;
    const elapsed = formatElapsed(Date.now() - (job.startedAt || Date.now()));
    const pct =
        job.limit && job.limit > 0
            ? Math.min(100, Math.round((processed / job.limit) * 100))
            : null;

    let flashClass = '';
    let stateBadge = '';
    if (job._flash === 'done') {
        flashClass = 'border-tg-green/50 bg-tg-green/10';
        stateBadge = `<span class="text-xs text-tg-green font-medium ml-2"><i class="ri-check-line"></i></span>`;
    } else if (job._flash === 'error') {
        flashClass = 'border-red-500/50 bg-red-500/10';
        stateBadge = `<span class="text-xs text-red-400 font-medium ml-2">${escapeHtml(i18nT('backfill.row.failed_short', 'failed'))}</span>`;
    } else if (job._flash === 'cancel') {
        flashClass = 'border-tg-warning/50 bg-tg-warning/10';
        stateBadge = `<span class="text-xs text-tg-warning font-medium ml-2">${escapeHtml(i18nT('backfill.row.cancelled', 'cancelled'))}</span>`;
    } else if (job.state === 'cancelling') {
        stateBadge = `<span class="text-xs text-tg-warning ml-2">${escapeHtml(i18nT('backfill.row.cancelling', 'cancelling…'))}</span>`;
    }

    const showCancel = job.state === 'running' && !job._flash;
    const progressBar =
        pct !== null
            ? `<div class="mt-2 h-1.5 bg-tg-bg/60 rounded-full overflow-hidden">
              <div data-row-bar class="h-full bg-tg-blue transition-all" style="width: ${pct}%"></div>
           </div>`
            : `<div class="mt-2 h-1.5 bg-tg-bg/60 rounded-full overflow-hidden">
              <div data-row-bar class="h-full bg-tg-blue/60 animate-pulse" style="width: 30%"></div>
           </div>`;
    const flashAttr = job._flash ? `data-flash="${escapeHtml(job._flash)}"` : '';

    return `
        <div class="rounded-lg border border-tg-border/40 ${flashClass} p-3 transition-colors" data-job-row="${escapeHtml(id)}" ${flashAttr}>
            <div class="flex items-start gap-2">
                <div class="min-w-0 flex-1">
                    <a href="#/viewer/${encodeURIComponent(String(job.groupId || ''))}"
                       data-open-chat="${escapeHtml(String(job.groupId || ''))}"
                       class="text-sm font-medium text-tg-text truncate block hover:text-tg-blue">
                        ${escapeHtml(groupName)}
                    </a>
                    <div class="text-xs text-tg-textSecondary mt-0.5 flex flex-wrap gap-x-3 gap-y-0.5">
                        <span class="inline-flex items-center gap-1"><i class="ri-focus-3-line"></i> ${escapeHtml(target)}${job.mode ? ` · ${escapeHtml(modeLabel(job.mode))}` : ''}</span>
                        <span class="inline-flex items-center gap-1"><i class="ri-file-list-line"></i> <span data-row-processed>${escapeHtml(i18nTf('backfill.row.processed', { n: processed }, `${processed} processed`))}</span></span>
                        <span class="inline-flex items-center gap-1"><i class="ri-download-line"></i> <span data-row-downloaded>${escapeHtml(i18nTf('backfill.row.downloaded', { n: downloaded }, `${downloaded} downloaded`))}</span></span>
                        <span class="inline-flex items-center gap-1" data-elapsed="${job.startedAt || ''}"><i class="ri-time-line"></i><span data-elapsed-text>${escapeHtml(i18nTf('backfill.row.elapsed', { t: elapsed }, `elapsed ${elapsed}`))}</span></span>
                        ${stateBadge}
                    </div>
                    ${retryLine(job)}
                </div>
                ${
                    showCancel
                        ? `
                    <button type="button" data-cancel-job="${escapeHtml(id)}"
                        class="text-xs px-2.5 py-1 rounded-md border border-tg-border text-tg-textSecondary hover:text-red-400 hover:border-red-400 transition-colors flex-shrink-0 inline-flex items-center gap-1">
                        <i class="ri-stop-circle-line"></i>${escapeHtml(i18nT('backfill.row.cancel', 'Cancel'))}
                    </button>`
                        : ''
                }
            </div>
            ${progressBar}
        </div>`;
}

async function cancelJob(jobId) {
    if (!jobId) return;
    if (
        !(await confirmSheet({
            title: i18nT('backfill.row.cancel_title', 'Cancel backfill?'),
            message: i18nT('backfill.row.cancel_confirm', 'Cancel this backfill?'),
            confirmLabel: i18nT('backfill.row.cancel', 'Cancel backfill'),
            cancelLabel: i18nT('common.close', 'Close'),
            danger: true,
        }))
    )
        return;
    try {
        await api.post(`/api/history/${encodeURIComponent(jobId)}/cancel`, {});
    } catch (e) {
        showToast(
            i18nTf('backfill.row.cancel_failed', { msg: e.message }, `Cancel failed: ${e.message}`),
            'error',
        );
    }
}

// ────────────────────────────────────────────────────────────────────
// Card B — Start a new backfill
// ────────────────────────────────────────────────────────────────────

function setupGroupPicker() {
    const input = document.getElementById('backfill-group-search');
    const results = document.getElementById('backfill-group-results');
    const clear = document.getElementById('backfill-group-clear');
    if (!input || !results) return;

    const renderResults = (q) => {
        const groups = state.groups || [];
        const needle = q.toLowerCase().trim();
        const matched = needle
            ? groups.filter((g) => {
                  const name = getGroupName(g.id, { fallback: g.name }).toLowerCase();
                  return name.includes(needle) || String(g.id).includes(needle);
              })
            : groups;
        if (matched.length === 0) {
            results.innerHTML = `<div class="p-2 text-xs text-tg-textSecondary">${escapeHtml(i18nT('backfill.start.no_results', 'No matching chats. Add one from the Chats page first.'))}</div>`;
            results.classList.remove('hidden');
            return;
        }
        results.innerHTML = matched
            .slice(0, 50)
            .map((g) => {
                const name = getGroupName(g.id, { fallback: g.name });
                return `
                <button type="button" data-pick-group="${escapeHtml(String(g.id))}"
                    class="w-full text-left px-3 py-2 hover:bg-tg-hover text-sm text-tg-text truncate block">
                    ${escapeHtml(name)}
                    <span class="text-xs text-tg-textSecondary ml-1">· ${escapeHtml(String(g.id))}</span>
                </button>`;
            })
            .join('');
        results.classList.remove('hidden');
        results.querySelectorAll('[data-pick-group]').forEach((btn) => {
            btn.addEventListener('click', () => {
                preselectGroup(btn.dataset.pickGroup);
            });
        });
    };

    input.addEventListener('input', (e) => renderResults(e.target.value));
    input.addEventListener('focus', (e) => renderResults(e.target.value));
    document.addEventListener('click', (e) => {
        if (!input.contains(e.target) && !results.contains(e.target)) {
            results.classList.add('hidden');
        }
    });

    clear?.addEventListener('click', () => {
        selectedGroupId = null;
        renderSelectedGroup();
        input.value = '';
        input.focus();
    });
}

function preselectGroup(groupId) {
    selectedGroupId = String(groupId);
    const results = document.getElementById('backfill-group-results');
    if (results) results.classList.add('hidden');
    const input = document.getElementById('backfill-group-search');
    if (input) input.value = '';
    renderSelectedGroup();
}

function renderSelectedGroup() {
    const wrap = document.getElementById('backfill-group-selected');
    const nameEl = document.getElementById('backfill-group-selected-name');
    if (!wrap || !nameEl) return;
    if (!selectedGroupId) {
        wrap.classList.add('hidden');
        return;
    }
    const name = getGroupName(selectedGroupId, { fallback: selectedGroupId });
    nameEl.textContent = name;
    wrap.classList.remove('hidden');
    wrap.classList.add('flex');
}

// The page's "Start a new backfill" card uses the same options renderer as
// the per-chat sheet; the static limit block in index.html is its host.
const pageOpts = newBackfillOptions(100);

function setupPageOptions() {
    const row = document.getElementById('backfill-preset-row');
    const block = row?.parentElement;
    if (!block) return;
    block.id = 'backfill-options';
    block.className = 'bf-sheet';
    // The card's own warning is replaced by the one inside the options.
    document.getElementById('backfill-start-warn')?.remove();
    block.addEventListener('click', (e) => {
        if (onOptionsClick(e, pageOpts)) {
            renderPageOptions();
            block.querySelector(`[data-bf-limit="${pageOpts.limit}"]`)?.focus();
        }
    });
    const onInput = (e) => onOptionsInput(e, pageOpts, block);
    block.addEventListener('input', onInput);
    block.addEventListener('change', onInput);
    block.addEventListener('keydown', (e) => {
        if (e.key === 'Enter' && e.target.matches('[data-bf-custom],[data-bf-start-from]')) {
            e.preventDefault();
            startBackfill();
        }
    });
    renderPageOptions();
}

function renderPageOptions() {
    const block = document.getElementById('backfill-options');
    if (!block) return;
    // Keep focus/caret when re-rendering under the user's fingers.
    const focused = document.activeElement && block.contains(document.activeElement) ? document.activeElement : null;
    const focusSel = focused?.matches('[data-bf-limit]')
        ? `[data-bf-limit="${focused.dataset.bfLimit}"]`
        : null;
    block.innerHTML = backfillOptionsHtml(pageOpts, 'bf-page');
    if (focusSel) block.querySelector(focusSel)?.focus();
}

function setupStartButton() {
    const btn = document.getElementById('backfill-start-btn');
    if (!btn) return;
    btn.addEventListener('click', startBackfill);
}

async function startBackfill() {
    const btn = document.getElementById('backfill-start-btn');
    if (!selectedGroupId) {
        showToast(i18nT('backfill.start.warn_pick', 'Pick a chat first'), 'warning');
        return;
    }
    const built = optionsBody(pageOpts);
    if (built.error) {
        showToast(built.error, 'warning');
        return;
    }
    const lim = built.limit;
    if (isBlockedAccess(accessFor(selectedGroupId)) || (state.allDialogs || []).find((d) => String(d.id) === String(selectedGroupId))?.dmDisabled) {
        showToast(i18nT('access.backfill_off', "This chat can't be reached"), 'warning');
        return;
    }
    const groupName = getGroupName(selectedGroupId, { fallback: selectedGroupId });
    if (lim === 0) {
        if (
            !(await confirmSheet({
                title: i18nT('group.backfill.all', 'All'),
                message: i18nT(
                    'group.backfill.all_confirm',
                    'Backfill ALL history for this chat? This may take hours and download a lot of data.',
                ),
                confirmLabel: i18nT('backfill.start.button', 'Start backfill'),
                danger: true,
            }))
        )
            return;
    }
    // A limited backfill starts straight away — the chat and the limit are
    // right above the button, and a running job can be cancelled.

    if (btn) {
        btn.disabled = true;
        const span = btn.querySelector('span[data-i18n]');
        if (span) span.textContent = i18nT('backfill.start.button_running', 'Starting…');
    }
    try {
        const r = await startHistory({ groupId: selectedGroupId, ...built.body });
        showToast(i18nT('toast.backfill_started', 'Backfill started'), 'success');
        // Optimistically seed the active row so the user sees instant
        // feedback even if the first WS event takes a beat.
        if (r?.jobId) {
            activeJobs.set(r.jobId, {
                id: r.jobId,
                group: groupName,
                groupId: selectedGroupId,
                limit: lim === 0 ? null : lim,
                mode: r.mode || built.body.mode,
                processed: 0,
                downloaded: 0,
                startedAt: Date.now(),
                state: 'running',
            });
            renderActive();
        }
    } catch (e) {
        // The per-group lock returns 409 with code:'ALREADY_RUNNING' when
        // a backfill for the same group is in flight. Surface a clearer
        // toast in that case so the user understands why their click
        // didn't spawn a new job.
        if (e?.status === 409 && e?.data?.code === 'ALREADY_RUNNING') {
            showToast(
                i18nT('backfill.already_running', 'A backfill is already running for this group'),
                'warning',
            );
        } else if (e?.userCancelled) {
            // Left as it was: the chat stays Backup completed.
        } else if (e?.status === 409 && e?.data?.code === 'CHAT_UNREACHABLE') {
            const a = e.data.access || accessFor(selectedGroupId);
            showToast(
                `${i18nT('access.backfill.refused', "Backfill can't start — no account can read this chat.")} ${accessReason(a)}`,
                'warning',
                8000,
            );
        } else {
            const msg = e?.data?.error || e.message;
            showToast(
                i18nTf('group.backfill.failed', { msg }, `History failed: ${msg}`),
                'error',
            );
        }
    } finally {
        if (btn) {
            btn.disabled = false;
            const span = btn.querySelector('span[data-i18n]');
            if (span) span.textContent = i18nT('backfill.start.button', 'Start backfill');
        }
    }
}

// ────────────────────────────────────────────────────────────────────
// Card C — Recent jobs
// ────────────────────────────────────────────────────────────────────

function renderRecent() {
    const list = document.getElementById('backfill-recent-list');
    const empty = document.getElementById('backfill-recent-empty');
    const clearBtn = document.getElementById('backfill-recent-clear');
    if (!list) return;

    if (!recentJobs.length) {
        list.innerHTML = '';
        empty?.classList.remove('hidden');
        clearBtn?.classList.add('hidden');
        return;
    }
    empty?.classList.add('hidden');
    clearBtn?.classList.remove('hidden');

    // Dedupe by (groupId, limit). Same chat backfilled with the same
    // target multiple times → keep the NEWEST row only and surface an
    // "× N attempts" badge so the user can still see they retried.
    // Different limits (Last 100 vs All) stay separate because they're
    // genuinely different actions.
    const grouped = new Map(); // key → { newest, count }
    for (const j of recentJobs) {
        const key = `${String(j.groupId)}|${j.limit ?? 0}`;
        const tsOf = (x) => x.finishedAt || x.startedAt || 0;
        const cur = grouped.get(key);
        if (!cur) {
            grouped.set(key, { newest: j, count: 1 });
        } else {
            cur.count += 1;
            if (tsOf(j) > tsOf(cur.newest)) cur.newest = j;
        }
    }
    const display = [...grouped.values()].sort((a, b) => {
        const ts = (x) => x.newest.finishedAt || x.newest.startedAt || 0;
        return ts(b) - ts(a);
    });
    list.innerHTML = display.map(({ newest, count }) => renderRecentRow(newest, count)).join('');

    list.querySelectorAll('[data-rerun]').forEach((btn) => {
        btn.addEventListener('click', () => rerunFromRecent(btn.dataset.rerun));
    });
    list.querySelectorAll('[data-delete-recent]').forEach((btn) => {
        btn.addEventListener('click', () => deleteRecent(btn.dataset.deleteRecent, btn));
    });
}

function renderRecentRow(job, attempts = 1) {
    const id = String(job.id);
    const name = getGroupName(job.groupId, { fallback: job.group || job.groupId });
    const target = limitLabel(job.limit, job.mode);
    const when = job.finishedAt
        ? new Date(job.finishedAt).toLocaleString()
        : job.startedAt
          ? new Date(job.startedAt).toLocaleString()
          : '—';

    let statePill = '';
    if (job.state === 'done') {
        statePill = `<span class="text-xs px-2 py-0.5 rounded-full bg-tg-green/15 text-tg-green">${escapeHtml(i18nT('backfill.row.done', 'Done'))}</span>`;
    } else if (job.state === 'cancelled') {
        statePill = `<span class="text-xs px-2 py-0.5 rounded-full bg-tg-warning/15 text-tg-warning">${escapeHtml(i18nT('backfill.row.cancelled', 'Cancelled'))}</span>`;
    } else if (job.state === 'error') {
        statePill = `<span class="text-xs px-2 py-0.5 rounded-full bg-red-500/15 text-red-400" title="${escapeHtml(job.error || '')}">${escapeHtml(i18nT('backfill.row.failed', 'Failed'))}</span>`;
    }

    // Surface the dedupe count when the same (group, limit) pair was
    // attempted more than once. Tooltip tells the user this row is the
    // newest attempt; older attempts are folded in.
    const attemptsBadge =
        attempts > 1
            ? `<span class="text-[10px] px-1.5 py-0.5 rounded bg-tg-bg/60 text-tg-textSecondary"
                 title="${escapeHtml(i18nT('backfill.row.attempts_help', 'Newest attempt shown — older attempts collapsed'))}">
              ${escapeHtml(i18nTf('backfill.row.attempts', { n: attempts }, `× ${attempts} attempts`))}
           </span>`
            : '';

    return `
        <div class="rounded-lg border border-tg-border/40 p-3" data-recent-row="${escapeHtml(id)}">
            <div class="flex items-start gap-2">
                <div class="min-w-0 flex-1">
                    <div class="text-sm font-medium text-tg-text truncate flex items-center gap-2">
                        <span class="truncate">${escapeHtml(name)}</span>
                        ${attemptsBadge}
                    </div>
                    <div class="text-xs text-tg-textSecondary mt-0.5 flex flex-wrap gap-x-3 gap-y-0.5">
                        <span><i class="ri-focus-3-line"></i> ${escapeHtml(target)}${job.mode ? ` · ${escapeHtml(modeLabel(job.mode))}` : ''}</span>
                        ${job.requeuedFailed ? `<span><i class="ri-restart-line"></i> ${escapeHtml(i18nTf('backfill.row.requeued_failed', { n: job.requeuedFailed }, `${job.requeuedFailed} failed retried`))}</span>` : ''}
                        <span><i class="ri-file-list-line"></i> ${escapeHtml(i18nTf('backfill.row.processed', { n: job.processed || 0 }, `${job.processed || 0} processed`))}</span>
                        <span><i class="ri-download-line"></i> ${escapeHtml(i18nTf('backfill.row.downloaded', { n: job.downloaded || 0 }, `${job.downloaded || 0} downloaded`))}</span>
                        <span><i class="ri-time-line"></i> ${escapeHtml(when)}</span>
                    </div>
                    ${job.state === 'error' && job.error ? `<div class="text-xs text-red-400 mt-1 truncate">${escapeHtml(job.error)}</div>` : ''}
                </div>
                <div class="flex flex-col items-end gap-1.5 flex-shrink-0">
                    ${statePill}
                    <div class="flex items-center gap-1">
                        <button type="button" data-rerun="${escapeHtml(id)}"
                            class="text-xs px-2.5 py-1 rounded-md border border-tg-border text-tg-textSecondary hover:text-tg-blue hover:border-tg-blue transition-colors">
                            <i class="ri-refresh-line mr-1"></i>${escapeHtml(i18nT('backfill.row.run_again', 'Run again'))}
                        </button>
                        <button type="button" data-delete-recent="${escapeHtml(id)}"
                            class="w-7 h-7 rounded-md border border-tg-border text-tg-textSecondary hover:text-red-400 hover:border-red-400/60 transition-colors flex items-center justify-center"
                            title="${escapeHtml(i18nT('backfill.recent.delete_one', 'Remove from history'))}"
                            aria-label="${escapeHtml(i18nT('backfill.recent.delete_one', 'Remove from history'))}">
                            <i class="ri-close-line"></i>
                        </button>
                    </div>
                </div>
            </div>
        </div>`;
}

async function deleteRecent(jobId, btn) {
    if (!jobId) return;
    if (btn) btn.disabled = true;
    try {
        await api.delete(`/api/history/${encodeURIComponent(jobId)}`);
        // Optimistic removal — also drop any same-key duplicates that the
        // dedupe view collapsed into this row.
        recentJobs = recentJobs.filter((j) => String(j.id) !== String(jobId));
        renderRecent();
    } catch (e) {
        try {
            (await import('./utils.js')).showToast(
                e?.data?.error || e.message || 'Failed',
                'error',
            );
        } catch {}
        if (btn) btn.disabled = false;
    }
}

async function clearAllRecent() {
    // Themed sheet only — no native confirm() fallback. If the sheet
    // module fails to load (very rare; its bundle ships inline) the
    // operator can re-trigger after the next refresh.
    let ok = false;
    try {
        const sheet = await import('./sheet.js');
        ok = await sheet.confirmSheet({
            title: i18nT('backfill.recent.clear_title', 'Clear all recent backfills?'),
            body: i18nT(
                'backfill.recent.clear_body',
                'This removes every entry from the Recent backfills list. Running jobs are preserved. Files already downloaded are not affected.',
            ),
            confirmText: i18nT('backfill.recent.clear_confirm', 'Clear all'),
            destructive: true,
        });
    } catch {
        ok = false;
    }
    if (!ok) return;
    try {
        await api.delete('/api/history');
        recentJobs = recentJobs.filter((j) => j.state === 'running');
        renderRecent();
    } catch (e) {
        try {
            (await import('./utils.js')).showToast(
                e?.data?.error || e.message || 'Failed',
                'error',
            );
        } catch {}
    }
}

async function rerunFromRecent(jobId) {
    const job = recentJobs.find((j) => String(j.id) === String(jobId));
    if (!job) return;
    selectedGroupId = String(job.groupId);
    // Same options as that run: mode, count, date window, start message.
    Object.assign(pageOpts, newBackfillOptions(job.limit === null || job.limit === 0 ? 0 : job.limit || 100));
    if (job.mode) {
        pageOpts.mode = job.mode;
        pageOpts.modeTouched = true;
    }
    if (job.minDate) pageOpts.fromDate = ymd(job.minDate);
    if (job.offsetDate) pageOpts.toDate = ymd(job.offsetDate, 1);
    if (job.startId) pageOpts.start = String(job.startId);
    renderSelectedGroup();
    renderPageOptions();
    await startBackfill();
}

// ────────────────────────────────────────────────────────────────────
// Render entry points + helpers
// ────────────────────────────────────────────────────────────────────

function renderAll() {
    renderActive();
    renderRecent();
    renderSelectedGroup();
    // Job events re-render the page; don't yank a field the user is typing in.
    const opts = document.getElementById('backfill-options');
    if (!opts?.contains(document.activeElement)) renderPageOptions();
    // Re-translate any fresh DOM that we just injected.
    const root = document.getElementById('page-backfill');
    if (root) applyI18n(root);
}

function startElapsedTimer() {
    // Defensive: clear before re-arming so a rapid stop/start (e.g. router
    // double-fires #/backfill on hashchange) can't end up with two intervals.
    if (elapsedTimer) clearInterval(elapsedTimer);
    elapsedTimer = setInterval(() => {
        if (state.currentPage !== 'backfill') return;
        document.querySelectorAll('#backfill-active-list [data-elapsed]').forEach((el) => {
            const startedAt = parseInt(el.dataset.elapsed, 10);
            if (!Number.isFinite(startedAt) || !startedAt) return;
            const t = formatElapsed(Date.now() - startedAt);
            const label = i18nTf('backfill.row.elapsed', { t }, `elapsed ${t}`);
            // Only the text node updates — icon stays in its own <i>.
            const textEl = el.querySelector('[data-elapsed-text]');
            if (textEl) textEl.textContent = label;
        });
    }, 1000);
}

/**
 * Called by the router when navigating away from #/backfill. Stops the
 * 1-second elapsed-time ticker so it doesn't keep DOM-thrashing in the
 * background once nobody's looking. Safe to call when not running.
 */
export function stopBackfillPage() {
    if (elapsedTimer) {
        clearInterval(elapsedTimer);
        elapsedTimer = null;
    }
}

function formatElapsed(ms) {
    if (!Number.isFinite(ms) || ms < 0) ms = 0;
    const s = Math.floor(ms / 1000);
    if (s < 60) return `${s}s`;
    const m = Math.floor(s / 60);
    const sec = s % 60;
    if (m < 60) return `${m}m ${sec}s`;
    const h = Math.floor(m / 60);
    const min = m % 60;
    return `${h}h ${min}m`;
}

function formatLimit(n) {
    if (n === null || n === undefined) return '∞';
    if (n >= 1000) return `${(n / 1000).toFixed(n % 1000 === 0 ? 0 : 1)}k`;
    return String(n);
}

/**
 * POST /api/history. A chat marked Backup completed (#156) is refused with
 * 409 CHAT_COMPLETED: offer to turn that off, then start once more. Declining
 * throws an error with `userCancelled` set.
 */
export async function startHistory(body) {
    try {
        return await api.post('/api/history', body);
    } catch (e) {
        if (e?.status !== 409 || e?.data?.code !== 'CHAT_COMPLETED') throw e;
        const accepted = await confirmSheet({
            title: i18nT('chat.completed.reopen_title', 'Download from this chat again?'),
            message: i18nT(
                'chat.completed.reopen_body',
                'This chat is marked Backup completed. Turn that off to start a backfill? Files you moved away may be downloaded again.',
            ),
            confirmLabel: i18nT('chat.completed.reopen_ok', 'Turn off and continue'),
        });
        if (!accepted) {
            const cancelled = new Error('cancelled');
            cancelled.userCancelled = true;
            throw cancelled;
        }
        const { saveChatConfig } = await import('./add-sheet.js');
        await saveChatConfig(String(body.groupId), { completed: false });
        return api.post('/api/history', body);
    }
}
