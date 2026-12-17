// Maintenance — Realtime log viewer (admin page).
//
// Boots from /api/maintenance/logs/recent (newest 200) then tails the
// `log` WS stream live. DOM is capped at 1000 lines (oldest evicted) so
// a chatty failure mode doesn't blow up memory.
//
// Filters: source (multi-select chip group), level (radio), free-text
// search. Pause + Clear + Download .log + auto-scroll toggle.

import { ws } from './ws.js';
import { api } from './api.js';
import { showToast, escapeHtml } from './utils.js';
import { t as i18nT } from './i18n.js';

const $ = (id) => document.getElementById(id);

// Dynamic source registry. Sources are discovered from the live log
// stream and the initial /api/maintenance/logs/recent batch — anything
// the server emits via `log()` gets its own chip without a frontend
// release. Hue is derived from a stable hash of the source name so the
// eye learns "the indigo lines are ai-faces-spawn" within a session
// and the assignment doesn't shuffle on refresh.
//
// Replaces the previous hardcoded 9-source table that silently dropped
// every `ai-faces-spawn`, `aiPeople`, `monitor`, `rescue`, `console`
// line because the chip key didn't match.
const _HUE_PALETTE = [
    'text-emerald-400',
    'text-indigo-400',
    'text-yellow-400',
    'text-teal-400',
    'text-amber-400',
    'text-lime-400',
    'text-rose-400',
    'text-pink-400',
    'text-cyan-400',
    'text-sky-400',
    'text-fuchsia-400',
    'text-orange-400',
    'text-violet-400',
    'text-green-400',
    'text-red-400',
    'text-blue-400',
];

// FNV-1a 32-bit hash — fast, deterministic, stable across reloads so
// "ai-faces-spawn" picks the same palette slot every time.
function _hashSource(s) {
    let h = 0x811c9dc5;
    for (let i = 0; i < s.length; i++) {
        h ^= s.charCodeAt(i);
        h = Math.imul(h, 0x01000193);
    }
    return h >>> 0;
}

function _sourceHue(source) {
    const idx = _hashSource(String(source || '')) % _HUE_PALETTE.length;
    return _HUE_PALETTE[idx];
}

// Set of every source we've actually seen in the log stream so far.
// Populated by `_recordSource()` on every incoming line; chips
// re-render when a new source appears.
const _knownSources = new Set();
const LEVEL_RANK = { info: 0, warn: 1, error: 2 };
// Per-viewport cap — 500 on mobile (each row carries listeners + DOM
// children so 1 000 rows on an old phone gets jank-y), 1 000 on desktop.
const MAX_LINES =
    typeof window !== 'undefined' && window.innerWidth && window.innerWidth < 640 ? 500 : 1000;

let _wsWired = false;
let _pageWired = false;
let _paused = false;
let _autoscroll = true;
// `sources: null` means "no source filter applied — show everything".
// A Set with entries means "show only these sources". This is cleaner
// than the previous "Set seeded with every known source" approach,
// which silently dropped any new source not in the seed list.
const _filter = {
    sources: null,
    minLevel: 'info',
    search: '',
};
const _lines = []; // ring buffer of {ts,source,level,msg}
let _historyOffset = 0;
let _historyWired = false;
let _historyRefreshTimer = null;
// #147 — filters, selection and retry for the processing history.
const _historyFilter = { outcome: '', q: '', since: '', until: '' };
const _historySelected = new Map(); // "groupId_messageId" → { groupId, messageId }
let _historyRows = new Map(); // same key → row item, for the rows on screen
let _historySearchTimer = null;
let _historyLoadSeq = 0;
const _HISTORY_OUTCOMES = [
    ['', 'maintenance.logs.history.filter.all', 'All'],
    ['failed', 'maintenance.logs.history.status.failed', 'Failed'],
    ['interrupted', 'maintenance.logs.history.filter.interrupted', 'Interrupted'],
    ['downloaded', 'maintenance.logs.history.status.downloaded', 'Downloaded'],
    ['reused', 'maintenance.logs.history.filter.reused', 'Reused'],
    ['duplicate', 'maintenance.logs.history.filter.duplicate', 'Duplicate'],
    ['processing', 'maintenance.logs.history.status.processing', 'Processing'],
];

// Track every unique source we see. If a new one appears, re-render
// the chip group + bump the count badge. Cheap (Set.has is O(1)).
function _recordSource(source) {
    if (!source) return false;
    const s = String(source);
    if (_knownSources.has(s)) return false;
    _knownSources.add(s);
    return true;
}

function _formatTime(ts) {
    const d = new Date(ts);
    const hh = String(d.getHours()).padStart(2, '0');
    const mm = String(d.getMinutes()).padStart(2, '0');
    const ss = String(d.getSeconds()).padStart(2, '0');
    return `${hh}:${mm}:${ss}`;
}

function _matchesFilter(entry) {
    // `sources === null` means no source filter → show all.
    // Otherwise show only entries whose source is in the set.
    if (_filter.sources && !_filter.sources.has(entry.source)) return false;
    const rank = LEVEL_RANK[entry.level] ?? 0;
    if (rank < (LEVEL_RANK[_filter.minLevel] ?? 0)) return false;
    if (_filter.search) {
        const needle = _filter.search.toLowerCase();
        if (
            !String(entry.msg || '')
                .toLowerCase()
                .includes(needle)
        )
            return false;
    }
    return true;
}

function _renderLine(entry) {
    // Terminal-style row: timestamp dimmed (so it doesn't fight the message),
    // source pill in its own hue, level glyph (info=•, warn=▲, error=✖)
    // colour-coded, message in default body colour. Selectable text;
    // copy-paste pulls the raw line.
    const tsCls = 'text-tg-textSecondary/70';
    const srcCls = _sourceHue(entry.source);
    const levelGlyph = entry.level === 'error' ? '✖' : entry.level === 'warn' ? '▲' : '•';
    const levelCls =
        entry.level === 'error'
            ? 'text-red-400'
            : entry.level === 'warn'
              ? 'text-yellow-400'
              : 'text-emerald-400/80';
    const msgCls =
        entry.level === 'error'
            ? 'text-red-300'
            : entry.level === 'warn'
              ? 'text-yellow-200'
              : 'text-tg-text';
    return (
        `<div class="logline" data-level="${escapeHtml(entry.level)}" data-source="${escapeHtml(entry.source)}">` +
        `<span class="${tsCls}">${_formatTime(entry.ts)}</span> ` +
        `<span class="${levelCls}">${levelGlyph}</span> ` +
        `<span class="${srcCls}">${escapeHtml(entry.source.padEnd(10))}</span> ` +
        `<span class="${msgCls}">${escapeHtml(entry.msg)}</span>` +
        `</div>`
    );
}

function _renderAll() {
    const pre = $('logs-stream');
    if (!pre) return;
    const html = _lines.filter(_matchesFilter).map(_renderLine).join('');
    pre.innerHTML = html;
    if (_autoscroll) pre.scrollTop = pre.scrollHeight;
}

// Coalesced redraw of the source-count badges. Called from _appendOne
// on every log entry; we batch into a single rAF so a 200 lines/sec
// burst doesn't trip 200 querySelector loops per second.
let _countsDirty = false;
function _scheduleCountsUpdate() {
    if (_countsDirty) return;
    _countsDirty = true;
    requestAnimationFrame(() => {
        _countsDirty = false;
        _updateSourceCounts();
    });
}

// The WS log channel stays subscribed for the whole session, but the log
// view only needs DOM work while it is on screen. init() re-renders the
// chips + stream from `_lines` (and a fresh backfill) on every visit.
function _logsPageVisible() {
    const page = $('page-maintenance-logs');
    return !!page && !page.classList.contains('hidden');
}

function _appendOne(entry) {
    _lines.push(entry);
    if (_lines.length > MAX_LINES) _lines.shift();
    // Dynamic source discovery — if this source hasn't been seen
    // before, register it and re-render the chip group so the operator
    // can filter on it. Subsequent lines from the same source just
    // bump the count badge.
    const newSrc = _recordSource(entry.source);
    if (!_logsPageVisible()) return;
    if (newSrc) _renderSourceChips();
    _scheduleCountsUpdate();
    if (_paused) return;
    if (!_matchesFilter(entry)) return;
    const pre = $('logs-stream');
    if (!pre) return;
    pre.insertAdjacentHTML('beforeend', _renderLine(entry));
    // Cap rendered lines too — if filters keep most, the DOM can still
    // bloat past MAX_LINES. Drop the oldest visible line.
    while (pre.children.length > MAX_LINES) pre.removeChild(pre.firstChild);
    if (_autoscroll) pre.scrollTop = pre.scrollHeight;
}

// Render the chip group's HTML. Re-runs whenever a new source is
// discovered (~3-15 times per session — initial backfill + each new
// subsystem that emits its first line). Sorts alphabetically so chip
// order is predictable across sessions.
function _renderSourceChips() {
    const wrap = $('logs-filter-sources');
    if (!wrap) return;
    const sources = [..._knownSources].sort();
    // Each chip: dot in the source's stable hue + name + match count.
    // `aria-pressed` reflects current filter state — `null` filter (no
    // active filter) means every chip reads as pressed. A `Set` filter
    // makes only the included sources pressed.
    const isPressed = (s) => _filter.sources === null || _filter.sources.has(s);
    const sourceChips = sources
        .map((s) => {
            const dotCls = _sourceHue(s);
            const pressed = isPressed(s);
            return `
                <button type="button" class="log-src-chip" data-source="${escapeHtml(s)}"
                        aria-pressed="${pressed ? 'true' : 'false'}"
                        title="${escapeHtml(s)} — click to toggle, shift-click to isolate">
                    <span class="log-src-chip__dot ${dotCls}">●</span>
                    <span class="log-src-chip__label">${escapeHtml(s)}</span>
                    <span class="log-src-chip__count" data-source-count="${escapeHtml(s)}">0</span>
                </button>`;
        })
        .join('');
    wrap.innerHTML = `
        <div class="log-src-quick">
            <button type="button" class="log-src-quick__btn" data-action="all"
                data-i18n="maintenance.logs.filter.all">All</button>
            <button type="button" class="log-src-quick__btn" data-action="none"
                data-i18n="maintenance.logs.filter.none">None</button>
        </div>
        ${sourceChips}
    `;
    _updateSourceCounts();
}

function _updateSourceCounts() {
    const wrap = $('logs-filter-sources');
    if (!wrap) return;
    const counts = Object.create(null);
    for (const e of _lines) {
        counts[e.source] = (counts[e.source] || 0) + 1;
    }
    for (const s of _knownSources) {
        const badge = wrap.querySelector(`[data-source-count="${CSS.escape(s)}"]`);
        if (badge) {
            const n = counts[s] || 0;
            badge.textContent = n > 999 ? '999+' : String(n);
        }
    }
}

function _wireFilters() {
    const sourceWrap = $('logs-filter-sources');
    if (sourceWrap) {
        _renderSourceChips();
        // Single delegated listener. Three interaction modes:
        //   1. Quick action "All"  → clear filter (`sources = null`)
        //   2. Quick action "None" → empty filter (`sources = new Set()`)
        //   3. Plain click  → toggle just that source
        //   4. Shift-click  → SOLO that source (filter shows only it)
        // Mirrors the source-isolation pattern from Chrome DevTools'
        // network panel + iTerm's color tags.
        sourceWrap.addEventListener('click', (e) => {
            const quick = e.target.closest('.log-src-quick__btn');
            if (quick) {
                const action = quick.dataset.action;
                if (action === 'all') {
                    _filter.sources = null; // no filter → everything visible
                } else if (action === 'none') {
                    _filter.sources = new Set(); // empty set → nothing visible
                }
                _renderSourceChips();
                _renderAll();
                return;
            }
            const chip = e.target.closest('.log-src-chip');
            if (!chip) return;
            const src = chip.dataset.source;
            if (e.shiftKey) {
                // Solo mode — show only this source, hide all others.
                _filter.sources = new Set([src]);
            } else {
                // Plain click — toggle this source. Start from current
                // visible set (null → expand to "all known", then
                // remove this one).
                if (_filter.sources === null) {
                    _filter.sources = new Set(_knownSources);
                }
                if (_filter.sources.has(src)) {
                    _filter.sources.delete(src);
                } else {
                    _filter.sources.add(src);
                }
                // If the user just re-included every known source, fold
                // back to `null` so newly-discovered sources auto-show.
                if (_filter.sources.size === _knownSources.size) {
                    _filter.sources = null;
                }
            }
            _renderSourceChips();
            _renderAll();
        });
    }
    const levelWrap = $('logs-filter-level');
    if (levelWrap) {
        levelWrap.querySelectorAll('input[name="logs-level"]').forEach((rb) => {
            rb.addEventListener('change', () => {
                if (rb.checked) _filter.minLevel = rb.value;
                _renderAll();
            });
        });
    }
    const searchInput = $('logs-search');
    if (searchInput) {
        // Debounce — at 1 000 buffered lines a full re-render on every
        // keystroke turned a 12-character query into 12 sluggish renders
        // on mid-tier mobile.
        let searchTimer = null;
        searchInput.addEventListener('input', () => {
            if (searchTimer) clearTimeout(searchTimer);
            searchTimer = setTimeout(() => {
                _filter.search = String(searchInput.value || '');
                _renderAll();
            }, 150);
        });
    }
    const autoCb = $('logs-autoscroll');
    if (autoCb) {
        autoCb.addEventListener('change', () => {
            _autoscroll = autoCb.checked;
        });
    }
    const pauseBtn = $('logs-pause-btn');
    if (pauseBtn) {
        pauseBtn.addEventListener('click', () => {
            _paused = !_paused;
            pauseBtn.textContent = _paused
                ? i18nT('maintenance.logs.resume', 'Resume')
                : i18nT('maintenance.logs.pause', 'Pause');
            pauseBtn.dataset.paused = _paused ? '1' : '0';
            if (!_paused) _renderAll();
        });
    }
    const clearBtn = $('logs-clear-btn');
    if (clearBtn) {
        clearBtn.addEventListener('click', () => {
            _lines.length = 0;
            const pre = $('logs-stream');
            if (pre) pre.innerHTML = '';
            showToast(
                i18nT(
                    'maintenance.logs.cleared',
                    'Cleared (visual only — server buffer untouched).',
                ),
                'info',
            );
        });
    }
    const dlBtn = $('logs-download-btn');
    if (dlBtn) {
        dlBtn.addEventListener('click', () => {
            const filtered = _lines.filter(_matchesFilter);
            const text = filtered
                .map((e) => {
                    const ts = new Date(e.ts).toISOString();
                    return `[${ts}] [${e.source}] [${e.level}] ${e.msg}`;
                })
                .join('\n');
            const blob = new Blob([text], { type: 'text/plain' });
            const url = URL.createObjectURL(blob);
            const a = document.createElement('a');
            a.href = url;
            a.download = `tgdl-logs-${new Date().toISOString().replace(/[:.]/g, '-')}.log`;
            document.body.appendChild(a);
            a.click();
            setTimeout(() => {
                document.body.removeChild(a);
                URL.revokeObjectURL(url);
            }, 0);
        });
    }
}

async function _loadBackfill() {
    try {
        const r = await api.get('/api/maintenance/logs/recent?limit=200');
        const logs = Array.isArray(r.logs) ? r.logs : [];
        _lines.length = 0;
        for (const e of logs) {
            _lines.push(e);
            // Seed the known-source set from the backfill batch so the
            // chip group renders the full source roster on first paint,
            // not just whichever sources happen to emit a line within
            // the first second of WS subscription.
            _recordSource(e.source);
        }
        _renderSourceChips();
        _renderAll();
    } catch (e) {
        showToast(e?.data?.error || e.message || 'Failed to load logs', 'error');
    }
}

function _wireWs() {
    if (_wsWired) return;
    _wsWired = true;
    ws.on('log', (m) => {
        // m has shape { type:'log', ts, source, level, msg } per server.js
        _appendOne({
            ts: m.ts || Date.now(),
            source: m.source || 'app',
            level: m.level || 'info',
            msg: m.msg || '',
        });
    });
}

const _historyKey = (item) => `${item.groupId}_${item.messageId}`;
// Story rows carry a synthetic key, not a Telegram message ID.
const _isMessageId = (id) => Number.isInteger(Number(id)) && Number(id) >= 1 && Number(id) <= 2147483647;

// Toolbar (chips, search, dates, Retry selected) and the extra table
// columns are added here so the static page markup stays as it was.
function _ensureHistoryToolbar() {
    const table = $('processing-history-rows')?.closest('table');
    const scroller = table?.parentElement;
    if (!table || !scroller || $('processing-history-toolbar')) return;
    const bar = document.createElement('div');
    bar.id = 'processing-history-toolbar';
    bar.className = 'flex flex-col gap-2 mb-3';
    bar.innerHTML = `
        <div class="flex flex-wrap gap-1" role="group" aria-label="${escapeHtml(i18nT('maintenance.logs.history.filter.label', 'Filter by result'))}">
            ${_HISTORY_OUTCOMES.map(([value, key, fallback]) => `<button type="button" data-history-outcome="${value}" aria-pressed="${value === _historyFilter.outcome}"
                class="text-xs px-3 py-1 rounded-full border transition-colors">${escapeHtml(i18nT(key, fallback))}</button>`).join('')}
        </div>
        <div class="flex flex-wrap items-center gap-2">
            <input id="processing-history-search" type="search" autocomplete="off" class="tg-input text-sm flex-1 min-w-0"
                placeholder="${escapeHtml(i18nT('maintenance.logs.history.search', 'Search file, chat or message ID'))}"
                aria-label="${escapeHtml(i18nT('maintenance.logs.history.search', 'Search file, chat or message ID'))}">
            <label class="text-xs text-tg-textSecondary inline-flex items-center gap-1"><span>${escapeHtml(i18nT('maintenance.logs.history.since', 'From'))}</span>
                <input id="processing-history-since" type="date" class="tg-input text-sm py-1"></label>
            <label class="text-xs text-tg-textSecondary inline-flex items-center gap-1"><span>${escapeHtml(i18nT('maintenance.logs.history.until', 'To'))}</span>
                <input id="processing-history-until" type="date" class="tg-input text-sm py-1"></label>
        </div>
        <div class="flex flex-wrap items-center gap-2">
            <button id="processing-history-retry-selected" type="button" class="tg-btn text-xs px-3 py-1.5 inline-flex items-center gap-1" disabled>
                <i class="ri-restart-line" aria-hidden="true"></i><span></span>
            </button>
            <button id="processing-history-clear-selection" type="button" class="tg-btn-secondary text-xs px-3 py-1.5 hidden">${escapeHtml(i18nT('maintenance.logs.history.clear_selection', 'Clear selection'))}</button>
        </div>`;
    scroller.parentElement.insertBefore(bar, scroller);
    const headRow = table.querySelector('thead tr');
    if (headRow) {
        headRow.insertAdjacentHTML('afterbegin', `<th class="py-2 pr-2 w-8"><input type="checkbox" id="processing-history-select-all" class="accent-tg-blue"
            aria-label="${escapeHtml(i18nT('maintenance.logs.history.select_all', 'Select all shown'))}"></th>`);
        headRow.insertAdjacentHTML('beforeend', `<th class="py-2 pl-3"><span class="sr-only">${escapeHtml(i18nT('maintenance.logs.history.actions', 'Actions'))}</span></th>`);
    }
    _renderOutcomeChips();
    _renderSelectionBar();
}

function _renderOutcomeChips() {
    document.querySelectorAll('[data-history-outcome]').forEach((btn) => {
        const on = btn.dataset.historyOutcome === _historyFilter.outcome;
        btn.setAttribute('aria-pressed', String(on));
        btn.classList.toggle('bg-tg-blue', on);
        btn.classList.toggle('text-white', on);
        btn.classList.toggle('border-tg-blue', on);
        btn.classList.toggle('border-tg-border', !on);
        btn.classList.toggle('text-tg-textSecondary', !on);
    });
}

function _renderSelectionBar() {
    const n = _historySelected.size;
    const btn = $('processing-history-retry-selected');
    if (btn) {
        btn.disabled = n === 0;
        const label = btn.querySelector('span');
        if (label) label.textContent = n
            ? i18nT('maintenance.logs.history.retry_selected_n', 'Retry selected ({n})').replace('{n}', n.toLocaleString())
            : i18nT('maintenance.logs.history.retry_selected', 'Retry selected');
    }
    $('processing-history-clear-selection')?.classList.toggle('hidden', n === 0);
    const all = $('processing-history-select-all');
    if (all) {
        const shown = [..._historyRows.keys()];
        const picked = shown.filter((k) => _historySelected.has(k)).length;
        all.checked = shown.length > 0 && picked === shown.length;
        all.indeterminate = picked > 0 && picked < shown.length;
    }
}

function _localDayMs(ymd, plusDays = 0) {
    const [y, m, d] = ymd.split('-').map(Number);
    return new Date(y, m - 1, d + plusDays).getTime();
}

async function _loadProcessingHistory(append = false) {
    _ensureHistoryToolbar();
    const groupId = $('processing-history-group')?.value || '';
    // A refresh reloads everything already on screen (up to the server's
    // 500-row page) so "Load more" and the selection survive it.
    const size = append ? 100 : Math.min(500, Math.max(100, _historyOffset));
    const query = new URLSearchParams({ limit: String(size), offset: String(append ? _historyOffset : 0) });
    if (groupId) query.set('groupId', groupId);
    if (_historyFilter.outcome) query.set('outcome', _historyFilter.outcome);
    if (_historyFilter.q.trim()) query.set('q', _historyFilter.q.trim());
    if (_historyFilter.since) query.set('since', String(_localDayMs(_historyFilter.since)));
    if (_historyFilter.until) query.set('until', String(_localDayMs(_historyFilter.until, 1)));
    const seq = ++_historyLoadSeq;
    try {
        const data = await api.get(`/api/maintenance/processing-history?${query}`);
        if (seq !== _historyLoadSeq) return; // a newer filter won
        const stats = data.stats || {};
        for (const [key, id] of Object.entries({
            attempts: 'history-stat-attempts', downloaded: 'history-stat-downloaded', reused: 'history-stat-reused',
            duplicates: 'history-stat-duplicates', uniqueFiles: 'history-stat-unique',
            failed: 'history-stat-failed', forwarded: 'history-stat-forwarded', forwardFailed: 'history-stat-forward-failed',
            deleted: 'history-stat-deleted', deleteFailed: 'history-stat-delete-failed',
        })) {
            const el = $(id);
            if (el) el.textContent = Number(stats[key] || 0).toLocaleString();
        }
        const select = $('processing-history-group');
        if (select) {
            const selected = select.value;
            const options = [`<option value="">${escapeHtml(i18nT('maintenance.logs.history.all_groups', 'All groups'))}</option>`, ...(data.groups || []).map((g) =>
                `<option value="${escapeHtml(g.id)}">${escapeHtml(g.name || g.id)}</option>`,
            )];
            select.innerHTML = options.join('');
            select.value = selected;
        }
        const body = $('processing-history-rows');
        if (!append) {
            if (body) body.innerHTML = '';
            _historyRows = new Map();
        }
        const rows = (data.items || []).map((item) => {
            const key = _historyKey(item);
            _historyRows.set(key, item);
            const time = new Date(item.createdAt).toLocaleString();
            const outcome = ({
                downloaded: i18nT('maintenance.logs.history.status.downloaded', 'Downloaded'),
                reused: i18nT('maintenance.logs.history.status.reused', 'Reused existing media'),
                duplicate_skipped: i18nT('maintenance.logs.history.status.duplicate', 'Skipped duplicate'),
                failed: i18nT('maintenance.logs.history.status.failed', 'Failed'),
                interrupted: i18nT('maintenance.logs.history.status.interrupted', 'Interrupted by restart'),
                processing: i18nT('maintenance.logs.history.status.processing', 'Processing'),
            })[item.outcome] || item.outcome;
            const reason = ({
                telegram_media_match: i18nT('maintenance.logs.history.reason.telegram', 'same Telegram media'),
                sha256_match: i18nT('maintenance.logs.history.reason.sha256', 'same file contents'),
            })[item.reason] || item.reason;
            const result = reason ? `${outcome}: ${reason}` : outcome;
            const forward = ({
                not_applicable: '—', pending: i18nT('maintenance.logs.history.status.pending', 'Pending'),
                forwarded: i18nT('maintenance.logs.history.status.forwarded', 'Forwarded'),
                processing: i18nT('maintenance.logs.history.status.forward_processing', 'Forwarding'),
                failed: i18nT('maintenance.logs.history.status.failed', 'Failed'),
                interrupted: i18nT('maintenance.logs.history.status.interrupted', 'Interrupted by restart'),
            })[item.forwardStatus] || item.forwardStatus;
            const deleteStatus = ({
                not_requested: i18nT('maintenance.logs.history.status.retained', 'Retained'),
                deleted: i18nT('maintenance.logs.history.status.deleted', 'Deleted after forward'),
                failed: i18nT('maintenance.logs.history.status.delete_failed', 'Delete failed'),
                already_absent: i18nT('maintenance.logs.history.status.absent', 'Already absent'),
                pending: i18nT('maintenance.logs.history.status.pending', 'Pending'),
                not_performed: i18nT('maintenance.logs.history.status.not_performed', 'Not performed'),
            })[item.deleteStatus] || item.deleteStatus;
            const gid = encodeURIComponent(String(item.groupId));
            const isMsg = _isMessageId(item.messageId);
            const chatName = escapeHtml(item.groupName || item.groupId);
            const retryLabel = i18nT('maintenance.logs.history.retry', 'Retry');
            const msgLabel = i18nT('maintenance.logs.history.open_message', 'Show message in conversation');
            return `<tr class="border-t border-tg-border/40" data-history-row="${escapeHtml(key)}">
                <td class="py-2 pr-2 align-top"><input type="checkbox" class="accent-tg-blue" data-history-pick="${escapeHtml(key)}" ${_historySelected.has(key) ? 'checked' : ''}
                    aria-label="${escapeHtml(i18nT('maintenance.logs.history.select_row', 'Select'))} ${escapeHtml(item.fileName || '')} #${escapeHtml(item.messageId)}"></td>
                <td class="py-2 pr-3 whitespace-nowrap">${escapeHtml(time)}</td>
                <td class="py-2 pr-3"><a href="#/viewer/${gid}" class="text-tg-text hover:text-tg-blue hover:underline" title="${escapeHtml(i18nT('maintenance.logs.history.open_chat', 'Open chat'))}">${chatName}</a>
                    <div class="text-tg-textSecondary">${isMsg ? `<a href="#/messages/${gid}?msg=${encodeURIComponent(item.messageId)}" class="hover:text-tg-blue hover:underline" title="${escapeHtml(msgLabel)}">#${escapeHtml(item.messageId)}</a>` : `#${escapeHtml(item.messageId)}`}</div></td>
                <td class="py-2 pr-3">${escapeHtml(item.fileName || '—')}</td>
                <td class="py-2 pr-3" title="${escapeHtml(result)}">${escapeHtml(result)}</td>
                <td class="py-2 pr-3">${escapeHtml(forward)}${item.forwardReason ? `<div class="text-tg-textSecondary max-w-56 truncate" title="${escapeHtml(item.forwardReason)}">${escapeHtml(item.forwardReason)}</div>` : ''}</td>
                <td class="py-2" title="${escapeHtml(item.deleteReason || '')}">${escapeHtml(deleteStatus || (item.localDeleted ? i18nT('maintenance.logs.history.status.deleted', 'Deleted after forward') : i18nT('maintenance.logs.history.status.retained', 'Retained')))}</td>
                <td class="py-2 pl-3 whitespace-nowrap">
                    ${item.outcome === 'processing' ? '' : `<button type="button" class="text-xs px-2 py-1 rounded-md border border-tg-border text-tg-textSecondary hover:text-tg-blue hover:border-tg-blue inline-flex items-center gap-1"
                        data-history-retry="${escapeHtml(key)}" title="${escapeHtml(i18nT('maintenance.logs.history.retry_help', 'Download this message again'))}"><i class="ri-restart-line" aria-hidden="true"></i>${escapeHtml(retryLabel)}</button>`}
                    ${isMsg ? `<a href="#/messages/${gid}?msg=${encodeURIComponent(item.messageId)}" class="text-tg-textSecondary hover:text-tg-blue ml-1" aria-label="${escapeHtml(msgLabel)}" title="${escapeHtml(msgLabel)}"><i class="ri-chat-quote-line" aria-hidden="true"></i></a>` : ''}
                </td></tr>`;
        });
        if (body) body.insertAdjacentHTML('beforeend', rows.join(''));
        _historyOffset = Number(data.offset || 0) + (data.items || []).length;
        const count = $('processing-history-count');
        if (count) count.textContent = `${_historyOffset.toLocaleString()} ${i18nT('maintenance.logs.history.of', 'of')} ${Number(data.total || 0).toLocaleString()} ${i18nT('maintenance.logs.history.attempts', 'attempts')}`;
        const more = $('processing-history-more');
        if (more) more.classList.toggle('hidden', _historyOffset >= Number(data.total || 0));
        _renderSelectionBar();
    } catch (e) {
        showToast(e?.data?.error || e.message || 'Failed to load processing history', 'error');
    }
}

async function _retryHistory(items, button) {
    if (!items.length) return;
    if (button) button.disabled = true;
    try {
        const r = await api.post('/api/maintenance/processing-history/retry', { items });
        const results = r?.results || [];
        const failed = results.filter((x) => !x.ok);
        for (const x of results) if (x.ok) _historySelected.delete(`${x.groupId}_${x.messageId}`);
        const queued = Number(r?.queued || 0);
        if (failed.length) {
            const first = failed[0]?.error || '';
            showToast(
                i18nT('maintenance.logs.history.retry_partial', '{ok} queued, {bad} could not be retried: {msg}')
                    .replace('{ok}', queued.toLocaleString()).replace('{bad}', failed.length.toLocaleString()).replace('{msg}', first),
                queued ? 'warning' : 'error', 8000,
            );
        } else {
            showToast(
                queued
                    ? i18nT('maintenance.logs.history.retry_done', '{n} queued for download').replace('{n}', queued.toLocaleString())
                    : i18nT('maintenance.logs.history.retry_already', 'Already waiting in the queue'),
                'success',
            );
        }
        _renderSelectionBar();
    } catch (e) {
        showToast(e?.data?.error || e.message || 'Retry failed', 'error');
    } finally {
        if (button) button.disabled = button.id === 'processing-history-retry-selected' ? _historySelected.size === 0 : false;
    }
}

function _wireProcessingHistory() {
    if (_historyWired) return;
    _historyWired = true;
    _ensureHistoryToolbar();
    const section = $('processing-history-rows')?.closest('section');
    $('processing-history-group')?.addEventListener('change', () => {
        _historyOffset = 0;
        _loadProcessingHistory();
    });
    $('processing-history-more')?.addEventListener('click', () => _loadProcessingHistory(true));
    section?.addEventListener('click', (e) => {
        const chip = e.target.closest('[data-history-outcome]');
        if (chip) {
            _historyFilter.outcome = chip.dataset.historyOutcome;
            _renderOutcomeChips();
            _historyOffset = 0;
            _loadProcessingHistory();
            return;
        }
        const retry = e.target.closest('[data-history-retry]');
        if (retry) {
            const item = _historyRows.get(retry.dataset.historyRetry);
            if (item) _retryHistory([{ groupId: item.groupId, messageId: item.messageId }], retry);
            return;
        }
        if (e.target.closest('#processing-history-retry-selected')) {
            _retryHistory([..._historySelected.values()].slice(0, 500), e.target.closest('button'));
            return;
        }
        if (e.target.closest('#processing-history-clear-selection')) {
            _historySelected.clear();
            section.querySelectorAll('[data-history-pick]').forEach((box) => { box.checked = false; });
            _renderSelectionBar();
        }
    });
    section?.addEventListener('change', (e) => {
        const pick = e.target.closest('[data-history-pick]');
        if (pick) {
            const item = _historyRows.get(pick.dataset.historyPick);
            if (pick.checked && item && _historySelected.size < 500) {
                _historySelected.set(pick.dataset.historyPick, { groupId: item.groupId, messageId: item.messageId });
            } else {
                pick.checked = false;
                _historySelected.delete(pick.dataset.historyPick);
            }
            _renderSelectionBar();
            return;
        }
        if (e.target.id === 'processing-history-select-all') {
            const on = e.target.checked;
            for (const [key, item] of _historyRows) {
                if (on && _historySelected.size < 500) _historySelected.set(key, { groupId: item.groupId, messageId: item.messageId });
                else if (!on) _historySelected.delete(key);
            }
            section.querySelectorAll('[data-history-pick]').forEach((box) => { box.checked = _historySelected.has(box.dataset.historyPick); });
            _renderSelectionBar();
            return;
        }
        if (e.target.id === 'processing-history-since' || e.target.id === 'processing-history-until') {
            _historyFilter.since = $('processing-history-since')?.value || '';
            _historyFilter.until = $('processing-history-until')?.value || '';
            _historyOffset = 0;
            _loadProcessingHistory();
        }
    });
    $('processing-history-search')?.addEventListener('input', (e) => {
        _historyFilter.q = e.target.value;
        clearTimeout(_historySearchTimer);
        _historySearchTimer = setTimeout(() => {
            _historyOffset = 0;
            _loadProcessingHistory();
        }, 300);
    });
    for (const event of [
        'download_complete', 'forward_error', 'file_deleted', 'processing_history_changed',
        'group_purged', 'group_files_deleted', 'purge_all',
    ]) {
        // Throttled, and only while the Logs page is on screen: each refresh
        // counts the whole history table, and downloads fire these events
        // continuously. Selection lives in _historySelected, so a refresh
        // re-checks the same rows.
        ws.on(event, () => {
            if (_historyRefreshTimer) return;
            _historyRefreshTimer = setTimeout(() => {
                _historyRefreshTimer = null;
                const panel = $('processing-history-more')?.closest('section');
                if (document.hidden || !panel || panel.offsetParent === null) return;
                // Don't pull a focused checkbox or button out from under a
                // keyboard user; the next event refreshes.
                if ($('processing-history-rows')?.contains(document.activeElement)) return;
                _loadProcessingHistory();
            }, 3000);
        });
    }
}

export function init() {
    _wireWs();
    if (!_pageWired) {
        _pageWired = true;
        _wireFilters();
    }
    // Lines that arrived while the page was hidden were only buffered —
    // paint them now, before the backfill round-trip.
    _renderSourceChips();
    _renderAll();
    _wireProcessingHistory();
    _loadProcessingHistory();
    // Refresh backfill every time the user opens the page so they're not
    // staring at a stale tail from a previous visit.
    _loadBackfill();
}
