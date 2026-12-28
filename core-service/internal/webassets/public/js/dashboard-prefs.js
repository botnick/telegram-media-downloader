// Dashboard preferences (#143), stored server-side in config.json so every
// browser of the instance shares them:
//
//   config.dashboard = {
//       startPage: 'viewer' | 'groups' | 'queue' | 'last',   // empty-hash boot
//       chatView:  'media' | 'conversation',                  // sidebar chat click
//       folders:   [{ id, name, chats: [groupId, …] }],       // custom sidebar folders
//       hideFolderedChats: bool,                              // drop them from type sections
//       unseenBadges: 'separate' | 'unified' | 'both' | 'none', // sidebar new-content badges (#148)
//       openAt:    'unseen' | 'newest' | 'last',              // where a conversation opens (#159)
//       markSeen:  'scroll' | 'open' | 'manual',              // what takes the badges away (#159)
//   }
//   config.newChatDefaults = { filters: {photos: bool, …}, archiveMessages: bool }
//
// A chat's own `defaultView` ('media' | 'conversation', chat details page)
// beats chatView. The server applies newChatDefaults itself when a chat is
// first added without explicit filters / archiveMessages.
//
// This module owns the cached copy, the Settings → Dashboard cards and the
// "last opened page" memory. Writes are admin-only (POST /api/config).

import { api } from './api.js';
import { ws } from './ws.js';
import { state } from './store.js';
import { escapeHtml, showToast } from './utils.js';
import { t as i18nT, tf as i18nTf } from './i18n.js';
import { confirmSheet, promptSheet } from './sheet.js';

export const START_PAGES = ['viewer', 'groups', 'queue', 'last'];
const START_HASH = { viewer: '#/viewer', groups: '#/groups', queue: '#/queue' };
const LAST_ROUTE_KEY = 'tgdl.lastRoute';
// Routes that only make sense as a one-shot action, never as a page to
// come back to.
const TRANSIENT_PREFIXES = ['/account', '/stories', '/import'];

/** Media types a new chat gets when no defaults have been saved yet. */
export const BUILTIN_NEW_CHAT_FILTERS = {
    photos: true,
    videos: true,
    files: false,
    links: false,
    urls: false,
    audio: false,
    voice: false,
    gifs: false,
    stickers: false,
};
const FILTER_KEYS = ['photos', 'videos', 'files', 'links', 'urls', 'audio', 'voice', 'gifs', 'stickers'];

let _dashboard = {};
let _newChatDefaults = null;
let _loaded = false;
let _loading = null;
const _listeners = new Set();

function _apply(config) {
    const d = config?.dashboard;
    _dashboard = d && typeof d === 'object' && !Array.isArray(d) ? d : {};
    const n = config?.newChatDefaults;
    _newChatDefaults = n && typeof n === 'object' && !Array.isArray(n) ? n : null;
    _loaded = true;
    for (const fn of _listeners) {
        try {
            fn();
        } catch (e) {
            console.warn('dashboard prefs listener', e);
        }
    }
}

/** Fetch (or re-fetch with force) the dashboard prefs. Never rejects. */
export function loadDashboardPrefs({ force = false } = {}) {
    if (_loading && !force) return _loading;
    if (_loaded && !force) return Promise.resolve();
    // Who sees chosen chats only may not read the settings: the usual ones.
    const p = (document.body.dataset.person ? Promise.resolve({}) : api.get('/api/config'))
        .then(_apply)
        .catch(() => {
            if (!_loaded) _apply({});
        })
        .finally(() => {
            if (_loading === p) _loading = null;
        });
    _loading = p;
    return p;
}

let _wsWired = false;
export function wireDashboardPrefs() {
    if (_wsWired) return;
    _wsWired = true;
    ws.on('config_updated', () => loadDashboardPrefs({ force: true }));
}

export function onDashboardPrefsChange(fn) {
    _listeners.add(fn);
    return () => _listeners.delete(fn);
}

export function dashboardPrefsLoaded() {
    return _loaded;
}

export function getStartPage() {
    return START_PAGES.includes(_dashboard.startPage) ? _dashboard.startPage : 'viewer';
}

export function getChatView() {
    return _dashboard.chatView === 'conversation' ? 'conversation' : 'media';
}

export function hideFolderedChats() {
    return _dashboard.hideFolderedChats === true;
}

// Sidebar badges for new, unseen content (#148): one count per type,
// one total, both, or none. The seen state itself lives on the server
// (sidebar-unseen.js); this is only how it is shown.
export const UNSEEN_BADGE_MODES = ['separate', 'unified', 'both', 'none'];
export function getUnseenBadges() {
    return UNSEEN_BADGE_MODES.includes(_dashboard.unseenBadges) ? _dashboard.unseenBadges : 'unified';
}

export const OPEN_AT = ['unseen', 'newest', 'last'];
export function getOpenAt() {
    return OPEN_AT.includes(_dashboard.openAt) ? _dashboard.openAt : 'unseen';
}

export const MARK_SEEN = ['scroll', 'open', 'manual'];
export function getMarkSeen() {
    return MARK_SEEN.includes(_dashboard.markSeen) ? _dashboard.markSeen : 'scroll';
}

/** Custom folders, sanitised: [{id, name, chats: [string]}]. */
export function getFolders() {
    const raw = Array.isArray(_dashboard.folders) ? _dashboard.folders : [];
    const out = [];
    const seen = new Set();
    for (const f of raw) {
        if (!f || typeof f !== 'object') continue;
        const id = String(f.id || '').trim();
        if (!id || seen.has(id)) continue;
        seen.add(id);
        const chats = Array.isArray(f.chats) ? [...new Set(f.chats.map((c) => String(c)))] : [];
        out.push({ id, name: String(f.name || '').trim() || id, chats });
    }
    return out;
}

/** {filters, archiveMessages} a newly added chat gets. */
export function getNewChatDefaults() {
    const filters = { ...BUILTIN_NEW_CHAT_FILTERS };
    const f = _newChatDefaults?.filters;
    if (f && typeof f === 'object') {
        for (const k of FILTER_KEYS) if (typeof f[k] === 'boolean') filters[k] = f[k];
    }
    return { filters, archiveMessages: _newChatDefaults?.archiveMessages === true };
}

export function newChatDefaultsSaved() {
    return !!_newChatDefaults;
}

// ---- Start page + last opened page -----------------------------------------

function _isAdmin() {
    return state.role === 'admin';
}

/**
 * The hash to open when the dashboard boots with an empty hash, or null to
 * keep the router's own default (#/viewer).
 */
export function startHash() {
    const page = getStartPage();
    let target = null;
    if (page === 'last') {
        try {
            target = localStorage.getItem(LAST_ROUTE_KEY) || null;
        } catch {
            target = null;
        }
        if (target && !target.startsWith('#/')) target = null;
    } else {
        target = START_HASH[page] || null;
    }
    if (!target) return null;
    // Guests only ever land on the gallery (the router would bounce the
    // admin routes anyway; skip the extra hop).
    if (!_isAdmin()) {
        const path = target.slice(1).split('?')[0];
        if (!(path === '/viewer' || path.startsWith('/viewer/'))) return '#/viewer';
    }
    return target;
}

/** Router hook: remember the page just opened, for startPage 'last'. */
export function rememberRoute(route) {
    const path = route?.path || '';
    if (!path.startsWith('/')) return;
    if (TRANSIENT_PREFIXES.some((p) => path === p || path.startsWith(`${p}/`))) return;
    let hash = window.location.hash || '';
    // A file opened in the viewer: come back to its chat, not the modal.
    const m = /^#\/viewer\/([^/?]+)\/[^?]+(\?.*)?$/.exec(hash);
    if (m) hash = `#/viewer/${m[1]}${m[2] || ''}`;
    if (!hash.startsWith('#/')) return;
    try {
        localStorage.setItem(LAST_ROUTE_KEY, hash);
    } catch {
        /* storage full / disabled */
    }
}

/**
 * True when the chat can be read as a conversation: an admin, and a chat
 * of this install whose messages are saved (archiveMessages). The header's
 * Media / Conversation switch offers Conversation only then (#144).
 */
export function chatHasConversation(groupId) {
    if (!_isAdmin()) return false;
    const g = (state.groups || []).find((cg) => String(cg.id) === String(groupId) && !cg.peerId);
    return !!g && g.archiveMessages === true;
}

/** True when an admin can look through the chat on Telegram from here. */
export function chatOnTelegram(groupId) {
    if (!_isAdmin() || !/^-?\d+$/.test(String(groupId))) return false;
    const same = (state.groups || []).filter((g) => String(g.id) === String(groupId));
    return !same.length || same.some((g) => !g.peerId);
}

/**
 * Where a click on a chat (sidebar row) goes: 'conversation' only for an
 * admin, for a chat whose messages are saved, when its own setting or the
 * global one asks for it. Everything else opens the media gallery.
 */
export function chatOpenView(groupId) {
    if (!chatHasConversation(groupId)) return 'media';
    const g = (state.groups || []).find((cg) => String(cg.id) === String(groupId) && !cg.peerId);
    const own = g.defaultView;
    const view = own === 'media' || own === 'conversation' ? own : getChatView();
    return view === 'conversation' ? 'conversation' : 'media';
}

// ---- Writes ----------------------------------------------------------------

/**
 * Re-read config, let `mutate(dashboard)` change a fresh copy of the
 * dashboard block, and save the whole block back. Re-reading first keeps
 * an edit made in another tab from being overwritten.
 */
export async function updateDashboard(mutate) {
    const config = await api.get('/api/config');
    const cur = config?.dashboard && typeof config.dashboard === 'object' ? config.dashboard : {};
    const next = JSON.parse(JSON.stringify(cur));
    mutate(next);
    await api.post('/api/config', { dashboard: next });
    _apply({ ...config, dashboard: next });
    return next;
}

export async function setNewChatDefaults(defaults) {
    await api.post('/api/config', { newChatDefaults: defaults });
    _newChatDefaults = defaults;
    for (const fn of _listeners) {
        try {
            fn();
        } catch {}
    }
}

function _newFolderId(existing) {
    let id;
    do {
        id = Math.random().toString(36).slice(2, 8);
    } while (existing.some((f) => f.id === id));
    return id;
}

function _folderList(d) {
    if (!Array.isArray(d.folders)) d.folders = [];
    return d.folders;
}

/** Put `groupId` in exactly the folders listed in `folderIds`. */
export function setChatFolders(groupId, folderIds) {
    const gid = String(groupId);
    const want = new Set(folderIds.map(String));
    return updateDashboard((d) => {
        for (const f of _folderList(d)) {
            const chats = Array.isArray(f.chats) ? f.chats.map(String) : [];
            const has = chats.includes(gid);
            if (want.has(String(f.id))) {
                if (!has) chats.push(gid);
                f.chats = chats;
            } else if (has) {
                f.chats = chats.filter((c) => c !== gid);
            }
        }
    });
}

// ---- Settings → Dashboard cards ---------------------------------------------

function _saveFailed(e) {
    showToast(
        i18nTf(
            'toast.settings_save_failed',
            { msg: e?.data?.error || e?.message || '' },
            `Failed to save settings: ${e?.data?.error || e?.message || ''}`,
        ),
        'error',
    );
}

function _saved() {
    showToast(i18nT('toast.settings_saved', 'Settings saved!'), 'success');
}

function _paintFolderList() {
    const list = document.getElementById('dash-folders-list');
    if (!list) return;
    const folders = getFolders();
    if (!folders.length) {
        list.innerHTML = `<p class="text-xs text-tg-textSecondary py-2">${escapeHtml(
            i18nT('settings.dashboard.folders_empty', 'No folders yet.'),
        )}</p>`;
        return;
    }
    list.innerHTML = folders
        .map((f, i) => {
            const count = i18nTf('settings.dashboard.folder_count', { n: f.chats.length }, `${f.chats.length} chats`);
            const btn = (act, icon, label, disabled = false) =>
                `<button type="button" class="p-1.5 rounded-lg hover:bg-tg-hover text-tg-textSecondary disabled:opacity-30" data-folder-act="${act}" data-folder-id="${escapeHtml(f.id)}" title="${escapeHtml(label)}" aria-label="${escapeHtml(label)}"${disabled ? ' disabled' : ''}><i class="${icon}" aria-hidden="true"></i></button>`;
            return `<div class="flex items-center gap-2 p-2 bg-tg-bg/40 rounded-lg" data-folder-row="${escapeHtml(f.id)}">
                <i class="ri-folder-3-line text-tg-textSecondary" aria-hidden="true"></i>
                <span class="flex-1 min-w-0 truncate text-sm text-tg-text" data-folder-name>${escapeHtml(f.name)}</span>
                <span class="text-xs text-tg-textSecondary tabular-nums">${escapeHtml(count)}</span>
                ${btn('up', 'ri-arrow-up-line', i18nT('settings.dashboard.folder_up', 'Move up'), i === 0)}
                ${btn('down', 'ri-arrow-down-line', i18nT('settings.dashboard.folder_down', 'Move down'), i === folders.length - 1)}
                ${btn('rename', 'ri-edit-line', i18nT('settings.dashboard.folder_rename', 'Rename'))}
                ${btn('delete', 'ri-delete-bin-line', i18nT('settings.dashboard.folder_delete', 'Delete'))}
            </div>`;
        })
        .join('');
}

function _paintDashboardSettings() {
    const sp = document.getElementById('dash-start-page');
    if (sp) sp.value = getStartPage();
    const cv = document.getElementById('dash-chat-view');
    if (cv) cv.value = getChatView();
    const hide = document.getElementById('dash-hide-foldered');
    if (hide) hide.checked = hideFolderedChats();
    const ub = document.getElementById('dash-unseen-badges');
    if (ub) ub.value = getUnseenBadges();
    const oa = document.getElementById('dash-open-at');
    if (oa) oa.value = getOpenAt();
    const ms = document.getElementById('dash-mark-seen');
    if (ms) ms.value = getMarkSeen();
    const nd = getNewChatDefaults();
    for (const el of document.querySelectorAll('[data-new-chat-filter]')) {
        el.checked = nd.filters[el.dataset.newChatFilter] === true;
    }
    const arch = document.getElementById('dash-new-archive');
    if (arch) arch.checked = nd.archiveMessages;
    _paintFolderList();
}

async function _onFolderAction(act, id) {
    const folders = getFolders();
    const f = folders.find((x) => x.id === id);
    if (!f) return;
    try {
        if (act === 'rename') {
            const name = await promptSheet({
                title: i18nT('settings.dashboard.folder_rename', 'Rename'),
                defaultValue: f.name,
                confirmLabel: i18nT('common.save', 'Save'),
            });
            if (name == null || !name.trim() || name.trim() === f.name) return;
            await updateDashboard((d) => {
                const t = _folderList(d).find((x) => String(x.id) === id);
                if (t) t.name = name.trim().slice(0, 64);
            });
        } else if (act === 'delete') {
            const ok = await confirmSheet({
                title: i18nT('settings.dashboard.folder_delete_title', 'Delete folder?'),
                message: i18nTf(
                    'settings.dashboard.folder_delete_body',
                    { name: f.name },
                    `"${f.name}" is removed from the sidebar. The chats in it are not touched.`,
                ),
                confirmLabel: i18nT('settings.dashboard.folder_delete', 'Delete'),
                danger: true,
            });
            if (!ok) return;
            await updateDashboard((d) => {
                d.folders = _folderList(d).filter((x) => String(x.id) !== id);
            });
        } else if (act === 'up' || act === 'down') {
            await updateDashboard((d) => {
                const list = _folderList(d);
                const i = list.findIndex((x) => String(x.id) === id);
                const j = act === 'up' ? i - 1 : i + 1;
                if (i < 0 || j < 0 || j >= list.length) return;
                [list[i], list[j]] = [list[j], list[i]];
            });
        }
        _paintFolderList();
    } catch (e) {
        _saveFailed(e);
    }
}

async function _addFolder() {
    const name = await promptSheet({
        title: i18nT('settings.dashboard.folder_add', 'New folder'),
        placeholder: i18nT('settings.dashboard.folder_name', 'Folder name'),
        confirmLabel: i18nT('settings.dashboard.folder_create', 'Create'),
    });
    if (name == null || !name.trim()) return;
    try {
        await updateDashboard((d) => {
            const list = _folderList(d);
            list.push({ id: _newFolderId(list), name: name.trim().slice(0, 64), chats: [] });
        });
        _paintFolderList();
    } catch (e) {
        _saveFailed(e);
    }
}

let _settingsWired = false;
function _wireDashboardSettings() {
    if (_settingsWired) return;
    const card = document.getElementById('settings-dashboard');
    if (!card) return;
    _settingsWired = true;
    onDashboardPrefsChange(_paintDashboardSettings);
    card.addEventListener('change', async (e) => {
        const t = e.target;
        try {
            if (t.id === 'dash-start-page') {
                const v = START_PAGES.includes(t.value) ? t.value : 'viewer';
                await updateDashboard((d) => {
                    d.startPage = v;
                });
                _saved();
            } else if (t.id === 'dash-chat-view') {
                const v = t.value === 'conversation' ? 'conversation' : 'media';
                await updateDashboard((d) => {
                    d.chatView = v;
                });
                _saved();
            } else if (t.id === 'dash-unseen-badges') {
                const v = UNSEEN_BADGE_MODES.includes(t.value) ? t.value : 'unified';
                await updateDashboard((d) => {
                    d.unseenBadges = v;
                });
                _saved();
            } else if (t.id === 'dash-open-at' || t.id === 'dash-mark-seen') {
                const v = t.value;
                await updateDashboard((d) => {
                    d[t.id === 'dash-open-at' ? 'openAt' : 'markSeen'] = v;
                });
                _saved();
            } else if (t.id === 'dash-hide-foldered') {
                const v = t.checked;
                await updateDashboard((d) => {
                    d.hideFolderedChats = v;
                });
                _saved();
            } else if (t.matches('[data-new-chat-filter]') || t.id === 'dash-new-archive') {
                const filters = {};
                for (const el of card.querySelectorAll('[data-new-chat-filter]')) {
                    filters[el.dataset.newChatFilter] = el.checked;
                }
                const archiveMessages = document.getElementById('dash-new-archive')?.checked === true;
                await setNewChatDefaults({ filters, archiveMessages });
                _saved();
            }
        } catch (err) {
            _saveFailed(err);
            _paintDashboardSettings();
        }
    });
    card.addEventListener('click', (e) => {
        if (e.target.closest('#dash-folder-add')) {
            void _addFolder();
            return;
        }
        const b = e.target.closest('[data-folder-act]');
        if (b && !b.disabled) void _onFolderAction(b.dataset.folderAct, b.dataset.folderId);
    });
}

/** Settings page opened: wire once, then paint from a fresh config read. */
export async function renderDashboardSettings() {
    if (!_isAdmin()) return;
    _wireDashboardSettings();
    _paintDashboardSettings();
    await loadDashboardPrefs({ force: true });
    _paintDashboardSettings();
}
