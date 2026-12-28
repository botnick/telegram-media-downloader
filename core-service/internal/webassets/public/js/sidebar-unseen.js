// Sidebar badges for new, unseen content (#148).
//
// The server keeps, per chat, how far this dashboard has looked
// (GET /api/chats/unseen, POST /api/chats/{id}/seen, POST
// /api/chats/seen-all). This module only:
//   - fetches the counts and keeps them fresh (WS: download_complete,
//     unseen_changed, deletes), at most one request per ~1.5 s;
//   - renders the row badges (Settings → Dashboard → New content badges:
//     separate / unified / both / none);
//   - the "New only" filter and "Mark all as seen" under the sidebar search;
//   - "Mark as seen" for one chat: right-click / long-press on its row, and
//     a header button (desktop) / ⋮ menu row (phones) inside the chat;
//   - marks a chat seen while it is open, as Settings → Dashboard says: at
//     once, as far as somebody scrolls (conversation.js; the media view once
//     its last new file came into view), or not at all.
// Telegram's own read status is never touched. Admin sessions only (the
// API is admin-only).

import { api } from './api.js';
import { ws } from './ws.js';
import { state, getGroupName } from './store.js';
import { gallerySort } from './gallery-toolbar.js';
import { escapeHtml, showToast } from './utils.js';
import { t as i18nT, tf as i18nTf } from './i18n.js';
import { openSheet, confirmSheet } from './sheet.js';
import { getUnseenBadges, getMarkSeen } from './dashboard-prefs.js';

const FILTER_KEY = 'tgdl.sidebar.unseenOnly';
const MEDIA_KEYS = ['photos', 'videos', 'audio', 'files'];
const TYPES = [
    { key: 'messages', icon: 'ri-chat-3-line', k: 'unseen.type.messages', def: 'messages' },
    { key: 'photos', icon: 'ri-image-line', k: 'unseen.type.photos', def: 'photos' },
    { key: 'videos', icon: 'ri-film-line', k: 'unseen.type.videos', def: 'videos' },
    { key: 'audio', icon: 'ri-music-2-line', k: 'unseen.type.audio', def: 'audio' },
    { key: 'files', icon: 'ri-file-line', k: 'unseen.type.files', def: 'files' },
];

let _enabled = false;
let _rerender = () => {};
let _groups = {}; // gid → {messages, photos, videos, audio, files, total}
let _cursor = null; // {media, messages} end of the library at the last fetch
let _sig = '';
let _filter = false;
let _fetchTimer = null;
let _inflight = null;
let _refetch = false;
let _marking = new Set();
let _kept = ''; // the open chat somebody just marked as new: it stays so until they come back

try {
    _filter = localStorage.getItem(FILTER_KEY) === '1';
} catch {
    _filter = false;
}

const cap = (n) => (n > 99 ? '99+' : String(n));

// ---- Public hooks for app.js renderGroupsList ----------------------------

/** True when the sidebar shows only chats with new content. */
export function unseenFilterActive() {
    return _enabled && _filter;
}

/** How much is new in a chat. */
export function unseenCount(id) {
    return _groups[String(id)]?.total || 0;
}

/** True when the chat has anything new. */
export function hasUnseen(id) {
    return (_groups[String(id)]?.total || 0) > 0;
}

/**
 * Row kept by the "New only" filter: it has something new, or it is the
 * chat open right now (opening it marks it seen; it must not vanish).
 */
export function showInFilter(id) {
    return hasUnseen(id) || _openChat()?.id === String(id);
}

/** Badge HTML for a sidebar row's meta column ('' when nothing to show). */
export function badgeHtml(id) {
    if (!_enabled) return '';
    const c = _groups[String(id)];
    if (!c || !c.total) return '';
    const mode = getUnseenBadges();
    if (mode === 'none') return '';
    const parts = TYPES.filter((t) => c[t.key] > 0).map((t) =>
        i18nTf(`${t.k}_n`, { n: c[t.key] }, `${c[t.key]} new ${t.def}`),
    );
    const label = parts.join(', ');
    let html = '';
    if (mode === 'separate' || mode === 'both') {
        html += TYPES.filter((t) => c[t.key] > 0)
            .map(
                (t) =>
                    `<span class="unseen-chip"><i class="${t.icon}" aria-hidden="true"></i>${escapeHtml(cap(c[t.key]))}</span>`,
            )
            .join('');
    }
    if (mode === 'unified' || mode === 'both') {
        html += `<span class="unread-pill unseen-total">${escapeHtml(cap(c.total))}</span>`;
    }
    return `<span class="unseen-badges" title="${escapeHtml(label)}"><span class="sr-only">${escapeHtml(label)}</span><span class="unseen-badges-inner" aria-hidden="true">${html}</span></span>`;
}

/** Shown in place of the list when the filter hides every chat. */
export function emptyFilterHtml() {
    return `<p class="unseen-empty">${escapeHtml(i18nT('unseen.filter_empty', 'No chats with new content.'))}</p>`;
}

// ---- Fetch + live updates ------------------------------------------------

function _scheduleFetch(delay = 1500) {
    if (!_enabled) return;
    if (_fetchTimer) return;
    _fetchTimer = setTimeout(() => {
        _fetchTimer = null;
        void _fetch();
    }, delay);
}

async function _fetch() {
    if (_inflight) {
        _refetch = true;
        return _inflight;
    }
    _inflight = api
        .get('/api/chats/unseen')
        .then((res) => {
            const groups = res?.groups && typeof res.groups === 'object' ? res.groups : {};
            _cursor = res?.cursor || null;
            _groups = groups;
            _autoMark();
            _changed();
            window.dispatchEvent(new CustomEvent('tgdl:unseen'));
        })
        .catch(() => {
            /* keep the last counts */
        })
        .finally(() => {
            _inflight = null;
            if (_refetch) {
                _refetch = false;
                _scheduleFetch(300);
            }
        });
    return _inflight;
}

function _changed() {
    const sig = `${getUnseenBadges()}|${_filter}|${JSON.stringify(_groups)}`;
    _paintToolbar();
    if (sig === _sig) return;
    _sig = sig;
    _rerender();
}

function _zero(id, scope) {
    const c = _groups[String(id)];
    if (!c) return;
    if (scope === 'messages' || scope === 'all') c.messages = 0;
    if (scope === 'media' || scope === 'all') for (const k of MEDIA_KEYS) c[k] = 0;
    c.total = c.messages + MEDIA_KEYS.reduce((s, k) => s + (c[k] || 0), 0);
    if (!c.total) delete _groups[String(id)];
}

/** Mark one chat seen ('media' | 'messages' | 'all'). */
export async function markChatSeen(id, scope = 'all', { quiet = true } = {}) {
    if (!_enabled || id == null) return;
    const gid = String(id);
    const key = `${gid}|${scope}`;
    if (_marking.has(key)) return;
    _marking.add(key);
    _zero(gid, scope);
    _changed();
    try {
        await api.post(`/api/chats/${encodeURIComponent(gid)}/seen`, { scope, upTo: _cursor || {} });
        if (!quiet) showToast(i18nT('unseen.marked_one', 'Marked as seen'), 'success');
    } catch (e) {
        if (!quiet) showToast(e?.data?.error || e?.message || 'Failed', 'error');
        _scheduleFetch(0);
    } finally {
        _marking.delete(key);
    }
}

/**
 * The conversation was read up to a message: it and what was written before
 * it is seen, as far as it was there when the page was loaded (cursor).
 */
export async function markReadTo(id, message, cursor) {
    if (!_enabled || _kept === String(id)) return;
    await api.post(`/api/chats/${encodeURIComponent(id)}/seen`, { message, upTo: cursor || {} });
}

/** True while the open chat keeps its badge although it is on screen. */
export function keptUnseen(id) {
    return _kept === String(id);
}

/** Make a chat new again, from a message on or (0) with its last one. */
export async function markUnseen(id, message = 0) {
    if (!_enabled) return false;
    const gid = String(id);
    if (_openChat()?.id === gid) _kept = gid;
    try {
        await api.post(`/api/chats/${encodeURIComponent(gid)}/unseen`, { message });
        showToast(i18nT('unseen.marked_new', 'Marked as new'), 'success');
        _scheduleFetch(0);
        return true;
    } catch (e) {
        showToast(e?.status === 404 ? i18nT('unseen.nothing', 'There is nothing in this chat yet.') : e?.data?.error || e?.message || 'Failed', 'error');
        return false;
    }
}

async function _markAllSeen() {
    if (!Object.keys(_groups).length) return;
    const ok = await confirmSheet({
        title: i18nT('unseen.mark_all_title', 'Mark everything as seen?'),
        message: i18nT(
            'unseen.mark_all_body',
            'Clears the new-content badges of every chat. Telegram read status is not changed.',
        ),
        confirmLabel: i18nT('unseen.mark_all', 'Mark all as seen'),
    });
    if (!ok) return;
    const prev = _groups;
    _groups = {};
    _changed();
    try {
        await api.post('/api/chats/seen-all', { scope: 'all', upTo: _cursor || {} });
        showToast(i18nT('unseen.marked_all', 'All chats marked as seen'), 'success');
    } catch (e) {
        _groups = prev;
        _changed();
        showToast(e?.data?.error || e?.message || 'Failed', 'error');
    }
}

// ---- The chat that is open marks itself seen -----------------------------

function _openChat() {
    const page = state.currentPage;
    const params = state.currentRouteParams || {};
    if (page === 'viewer') {
        if (params.allMedia || state.currentGroupId == null || state.viewerPeerScope) return null;
        return { id: String(state.currentGroupId), scope: 'media' };
    }
    if (page === 'messages' && params.groupId != null) return { id: String(params.groupId), scope: 'messages' };
    return null;
}

function _autoMark() {
    if (!_enabled || document.visibilityState === 'hidden') return;
    const open = _openChat();
    if (!open) return;
    const c = _groups[open.id];
    if (!c) return;
    if (_kept === open.id) return;
    const how = getMarkSeen();
    // The conversation page does it itself, once it knows where new begins.
    if (how === 'manual' || open.scope === 'messages') return;
    const n = MEDIA_KEYS.reduce((s, k) => s + (c[k] || 0), 0);
    if (n > 0 && (how === 'open' || _tilesSeen(n))) void markChatSeen(open.id, open.scope);
}

// The media page shows the newest files first: all new ones were on screen
// when tile number n was. With another order or a filter nobody can tell.
function _tilesSeen(n) {
    if ((state.currentFilter || 'all') !== 'all' || state.searchQuery || state.galleryRange || gallerySort()) return false;
    const tiles = document.querySelectorAll('#media-grid .media-item[data-path]');
    const area = document.getElementById('content-area');
    if (!tiles.length || !area || (tiles.length < n && state.hasMore)) return false;
    return tiles[Math.min(n, tiles.length) - 1].getBoundingClientRect().top < area.getBoundingClientRect().bottom;
}

// ---- Sidebar toolbar: "New only" + "Mark all as seen" --------------------

function _injectStyle() {
    if (document.getElementById('sidebar-unseen-style')) return;
    const st = document.createElement('style');
    st.id = 'sidebar-unseen-style';
    st.textContent = `
.unseen-badges{display:inline-flex;align-items:center}
.unseen-badges-inner{display:inline-flex;flex-wrap:wrap;justify-content:flex-end;align-items:center;gap:4px;max-width:120px}
.unseen-chip{display:inline-flex;align-items:center;gap:1px;color:var(--tg-blue,#2aabee);font-weight:600;font-size:10px;line-height:1;white-space:nowrap;font-variant-numeric:tabular-nums}
.unseen-chip i{font-size:11px}
.unseen-toolbar{display:flex;align-items:center;gap:6px;margin-top:6px}
.unseen-toolbar button{display:inline-flex;align-items:center;gap:4px;min-height:32px;padding:0 10px;border-radius:9999px;font-size:12px;color:var(--tg-textSecondary,#8b9baa);border:1px solid rgba(139,155,170,.3);background:transparent}
.unseen-toolbar button:hover{background:rgba(139,155,170,.12)}
.unseen-toolbar button[aria-pressed="true"]{color:#fff;background:var(--tg-blue,#2aabee);border-color:var(--tg-blue,#2aabee)}
.unseen-toolbar button:disabled{opacity:.4;cursor:default}
.unseen-toolbar .unseen-count{font-variant-numeric:tabular-nums}
.unseen-empty{padding:16px 12px;text-align:center;font-size:12px;color:var(--tg-textSecondary,#8b9baa)}
.unseen-sheet-btn{display:flex;align-items:center;gap:10px;width:100%;min-height:44px;padding:0 12px;border-radius:12px;text-align:left}
.unseen-sheet-btn:hover{background:rgba(139,155,170,.12)}`;
    document.head.appendChild(st);
}

function _injectToolbar() {
    if (document.getElementById('sidebar-unseen-toolbar')) return;
    const search = document.getElementById('sidebar-groups-search');
    const host = search?.parentElement;
    if (!host) return;
    host.insertAdjacentHTML(
        'afterend',
        `<div id="sidebar-unseen-toolbar" class="unseen-toolbar">
            <button type="button" id="sidebar-unseen-filter" aria-pressed="false">
                <i class="ri-notification-badge-line" aria-hidden="true"></i>
                <span data-i18n="unseen.filter">New only</span>
                <span class="unseen-count"></span>
            </button>
            <button type="button" id="sidebar-unseen-all">
                <i class="ri-check-double-line" aria-hidden="true"></i>
                <span data-i18n="unseen.mark_all">Mark all as seen</span>
            </button>
        </div>`,
    );
    const filterBtn = document.getElementById('sidebar-unseen-filter');
    filterBtn.querySelector('[data-i18n]').textContent = i18nT('unseen.filter', 'New only');
    document.querySelector('#sidebar-unseen-all [data-i18n]').textContent = i18nT('unseen.mark_all', 'Mark all as seen');
    filterBtn.addEventListener('click', () => {
        _filter = !_filter;
        try {
            localStorage.setItem(FILTER_KEY, _filter ? '1' : '');
        } catch {
            /* private mode */
        }
        _changed();
    });
    document.getElementById('sidebar-unseen-all').addEventListener('click', () => void _markAllSeen());
}

function _paintToolbar() {
    const f = document.getElementById('sidebar-unseen-filter');
    if (!f) return;
    const chats = Object.values(_groups).filter((c) => c.total > 0).length;
    f.setAttribute('aria-pressed', _filter ? 'true' : 'false');
    const cnt = f.querySelector('.unseen-count');
    if (cnt) cnt.textContent = chats ? `(${chats > 99 ? '99+' : chats})` : '';
    const label = i18nTf('unseen.filter_label', { n: chats }, `Show only chats with new content (${chats})`);
    f.setAttribute('aria-label', label);
    f.title = label;
    const all = document.getElementById('sidebar-unseen-all');
    if (all) all.disabled = chats === 0;
}

// ---- One chat: row context menu + header button / ⋮ row ------------------

function _openRowMenu(id) {
    const name = getGroupName(id, { fallback: id });
    const seen = hasUnseen(id);
    const sheet = openSheet({
        title: name,
        size: 'sm',
        content: `<button type="button" class="unseen-sheet-btn text-tg-text" data-unseen-mark>
                <i class="${seen ? 'ri-check-double-line' : 'ri-notification-badge-line'} text-lg text-tg-blue" aria-hidden="true"></i>
                <span>${escapeHtml(seen ? i18nT('unseen.mark_one', 'Mark as seen') : i18nT('unseen.mark_new', 'Mark as new'))}</span>
            </button>
            <button type="button" class="unseen-sheet-btn text-tg-text" data-archive-chat>
                <i class="ri-archive-line text-lg text-tg-blue" aria-hidden="true"></i>
                <span>${escapeHtml(i18nT('ar.chat', 'Archive the files of this chat'))}</span>
            </button>`,
    });
    sheet.body.querySelector('[data-archive-chat]')?.addEventListener('click', () => {
        sheet.close();
        void import('./archive-locations.js').then((m) => m.openMoveToArchive({ groupId: String(id) }));
    });
    const btn = sheet.body.querySelector('[data-unseen-mark]');
    btn?.focus();
    btn?.addEventListener('click', () => {
        void (seen ? markChatSeen(id, 'all', { quiet: false }) : markUnseen(id));
        sheet.close();
    });
}

function _wireRowMenu() {
    const list = document.getElementById('groups-list');
    if (!list || list.dataset.unseenMenu === '1') return;
    list.dataset.unseenMenu = '1';
    list.addEventListener('contextmenu', (e) => {
        const row = e.target.closest?.('.chat-row[data-id]');
        if (!row || row.dataset.peerId) return;
        e.preventDefault();
        _openRowMenu(row.dataset.id);
    });
    // Keyboard: Shift+F10 / the context-menu key on a focused row.
    list.addEventListener('keydown', (e) => {
        if (!(e.key === 'ContextMenu' || (e.shiftKey && e.key === 'F10'))) return;
        const row = e.target.closest?.('.chat-row[data-id]');
        if (!row || e.target !== row || row.dataset.peerId) return;
        e.preventDefault();
        _openRowMenu(row.dataset.id);
    });
}

function _markOpenChat() {
    const open = _openChat();
    if (open) void markChatSeen(open.id, 'all', { quiet: false });
}

function _injectHeaderActions() {
    const label = i18nT('unseen.mark_one', 'Mark as seen');
    const bf = document.getElementById('backfill-chat-btn');
    if (bf && !document.getElementById('chat-mark-seen-btn')) {
        bf.insertAdjacentHTML(
            'beforebegin',
            `<button id="chat-mark-seen-btn" type="button" data-admin-only data-chat-only
                class="hidden sm:flex w-10 h-10 min-w-[44px] min-h-[44px] rounded-full hover:bg-tg-hover items-center justify-center"
                aria-label="${escapeHtml(label)}" title="${escapeHtml(label)}">
                <i class="ri-check-double-line text-xl text-tg-textSecondary" aria-hidden="true"></i>
            </button>`,
        );
        document.getElementById('chat-mark-seen-btn')?.addEventListener('click', _markOpenChat);
    }
    const menu = document.getElementById('header-overflow-menu');
    const anchor = menu?.querySelector('[data-overflow="backfill-chat"]');
    if (anchor && !menu.querySelector('[data-overflow="chat-mark-seen"]')) {
        anchor.insertAdjacentHTML(
            'afterend',
            `<button type="button" data-overflow="chat-mark-seen" data-admin-only data-chat-only role="menuitem">
                <i class="ri-check-double-line"></i>
                <span class="vm-label">${escapeHtml(label)}</span>
            </button>`,
        );
        anchor.insertAdjacentHTML(
            'afterend',
            `<button type="button" data-overflow="chat-archive" data-admin-only data-chat-only role="menuitem">
                <i class="ri-archive-line"></i>
                <span class="vm-label">${escapeHtml(i18nT('ar.chat', 'Archive the files of this chat'))}</span>
            </button>`,
        );
        menu.querySelector('[data-overflow="chat-archive"]').addEventListener('click', (e) => {
            e.stopPropagation();
            menu.classList.remove('open');
            document.getElementById('header-overflow-btn')?.setAttribute('aria-expanded', 'false');
            const open = _openChat();
            if (open) void import('./archive-locations.js').then((m) => m.openMoveToArchive({ groupId: open.id }));
        });
        menu.querySelector('[data-overflow="chat-mark-seen"]')?.addEventListener('click', (e) => {
            e.stopPropagation();
            menu.classList.remove('open');
            document.getElementById('header-overflow-btn')?.setAttribute('aria-expanded', 'false');
            _markOpenChat();
        });
    }
}

// ---- Init ----------------------------------------------------------------

/**
 * Wire once, after the session role is known. `rerender` repaints the
 * sidebar list (renderGroupsList).
 */
export function initSidebarUnseen({ rerender } = {}) {
    if (_enabled || state.role !== 'admin') return;
    _enabled = true;
    if (typeof rerender === 'function') _rerender = rerender;
    _injectStyle();
    _injectToolbar();
    _wireRowMenu();
    _injectHeaderActions();
    _paintToolbar();
    for (const type of [
        'unseen_changed',
        'download_complete',
        'download_deleted',
        'file_deleted',
        'bulk_delete',
        'history_deleted',
    ]) {
        ws.on(type, () => _scheduleFetch());
    }
    // A route change opens (or leaves) a chat; let the router settle first.
    window.addEventListener('hashchange', () => {
        _kept = '';
        setTimeout(_autoMark, 300);
    });
    let looking = 0;
    document.getElementById('content-area')?.addEventListener(
        'scroll',
        () => {
            clearTimeout(looking);
            looking = setTimeout(_autoMark, 250);
        },
        { passive: true },
    );
    document.addEventListener('visibilitychange', () => {
        if (document.visibilityState === 'visible') _scheduleFetch(200);
    });
    void _fetch().then(() => setTimeout(_autoMark, 300));
}

/** Display preference changed: repaint the badges. */
export function refreshUnseenBadges() {
    _changed();
}
