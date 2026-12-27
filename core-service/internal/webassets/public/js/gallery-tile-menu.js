// Gallery tile action menu (#144). Right-click a tile (desktop), its ⋮
// button (touch, where long-press already starts multi-select) or the
// ContextMenu key / Shift+F10 on a focused tile. Every action reuses what
// the tile or the viewer already does; the Telegram actions (#147) come
// from media-actions.js. openActionMenu() is the same menu for other
// surfaces (viewer, conversation).

import { state } from './store.js';
import { t as i18nT } from './i18n.js';
import { escapeHtml } from './utils.js';
import { getDownloadUrl, isPeerRow } from './media-url.js';
import { navigate } from './router.js';
import { canFindLike, findLike } from './like.js';
import { telegramTarget, telegramMenuItems } from './media-actions.js';

let _menu = null; // open menu element
let _returnFocus = null;
let _lastTouch = 0;
let _openedAt = 0;

function _fileFor(tile) {
    const idx = parseInt(tile?.dataset.index, 10);
    const file = Number.isFinite(idx) ? state.files?.[idx] : null;
    // The grid only renders state.files; a mismatch means it is stale.
    return file && file.fullPath === tile.dataset.path ? file : null;
}

// "Show in conversation": same rules as the viewer button. Per-chat
// gallery rows carry no groupId (the open chat is the group).
function _conversationItem(file) {
    if (state.role !== 'admin' || isPeerRow(file)) return null;
    const mid = Number(file.messageId) || 0;
    const gid = String(file.groupId || file.group_id || state.currentGroupId || '');
    const label = i18nT('viewer.show_in_conversation', 'Show in conversation');
    if (mid > 0 && gid) {
        return {
            icon: 'ri-chat-quote-line',
            label,
            run: () => navigate(`#/messages/${encodeURIComponent(gid)}?msg=${encodeURIComponent(mid)}`),
        };
    }
    if (file.messageLink === 'unlinked') {
        return { icon: 'ri-chat-quote-line', label, reason: i18nT('viewer.not_linked', 'Not linked to a Telegram message') };
    }
    return null;
}

function _items(tile, file) {
    const admin = state.role === 'admin';
    const local = file.id != null && !isPeerRow(file);
    const items = [{ icon: 'ri-eye-line', label: i18nT('gallery.context.open', 'Open'), run: () => tile.click() }];
    const conv = _conversationItem(file);
    if (conv) items.push(conv);
    if (canFindLike(file)) items.push({ icon: 'ri-search-eye-line', label: i18nT('psearch.like', 'More like this'), run: () => findLike(file.id) });
    const pinChip = tile.querySelector('[data-tile-pin]');
    if (pinChip && local && admin) {
        items.push({
            icon: file.pinned ? 'ri-pushpin-2-fill' : 'ri-pushpin-2-line',
            label: file.pinned ? i18nT('gallery.context.unpin', 'Unpin') : i18nT('gallery.context.pin', 'Pin'),
            // The tile's own pin chip does the request + tile update.
            run: () => pinChip.click(),
        });
    }
    if (local && admin) {
        items.push({
            icon: 'ri-folder-add-line',
            label: i18nT('albums.add', 'Add to album'),
            run: async () => (await import('./albums.js')).openAlbumPicker([file.id]),
        });
    }
    const href = getDownloadUrl(file);
    if (href && file.storage !== 'offline') {
        items.push({
            icon: 'ri-download-2-line',
            label: i18nT('gallery.context.download', 'Download original'),
            run: () => {
                const a = document.createElement('a');
                a.href = href;
                a.download = file.name || '';
                document.body.appendChild(a);
                a.click();
                a.remove();
            },
        });
    }
    // Telegram: download / redownload / verify / open / copy link (#147).
    items.push(...telegramMenuItems(telegramTarget(file)));
    if (admin && local) {
        items.push({
            icon: 'ri-share-line',
            label: i18nT('gallery.context.share', 'Share link'),
            run: async () => {
                const m = await import('./share.js');
                await m.openShareSheet({ downloadId: file.id, name: file.name });
            },
        });
    }
    return items;
}

// The element whose menu is open (its ⋮ / action button), or null.
export function actionMenuOwner() {
    return _menu ? _returnFocus : null;
}

export function closeTileMenu({ restoreFocus = false } = {}) {
    if (!_menu) return;
    _menu.remove();
    _menu = null;
    document.removeEventListener('pointerdown', _onOutside, true);
    document.removeEventListener('scroll', _onScroll, true);
    window.removeEventListener('resize', _onClose);
    window.removeEventListener('hashchange', _onClose);
    window.removeEventListener('blur', _onClose);
    const back = _returnFocus;
    _returnFocus = null;
    if (back?.matches?.('[data-tile-menu], [data-action-menu]')) back.setAttribute('aria-expanded', 'false');
    if (restoreFocus && back?.isConnected) back.focus({ preventScroll: true });
}

function _onOutside(ev) {
    if (!_menu || _menu.contains(ev.target)) return;
    // A press on the ⋮ that opened it: its click toggles the menu shut.
    if (_returnFocus?.matches?.('[data-tile-menu], [data-action-menu]') && _returnFocus.contains(ev.target)) return;
    closeTileMenu();
}
function _onScroll(ev) {
    // Scroll events are delivered a frame late: one from the scroll that
    // brought the tile into view must not close the menu it just opened.
    if (_menu && !_menu.contains(ev.target) && Date.now() - _openedAt > 150) closeTileMenu();
}
function _onClose() {
    closeTileMenu();
}

function _focusables() {
    return [..._menu.querySelectorAll('[role="menuitem"]')];
}

function _onKey(ev) {
    const list = _focusables();
    const at = list.indexOf(document.activeElement);
    let to = -1;
    switch (ev.key) {
        case 'Escape':
            ev.preventDefault();
            ev.stopPropagation();
            closeTileMenu({ restoreFocus: true });
            return;
        case 'Tab':
            closeTileMenu({ restoreFocus: true });
            ev.preventDefault();
            return;
        case 'ArrowDown':
            to = (at + 1) % list.length;
            break;
        case 'ArrowUp':
            to = (at - 1 + list.length) % list.length;
            break;
        case 'Home':
            to = 0;
            break;
        case 'End':
            to = list.length - 1;
            break;
        default:
            return;
    }
    ev.preventDefault();
    ev.stopPropagation();
    list[to]?.focus();
}

// Opens the menu for `tile` at a point (right-click) or under an anchor
// element (the ⋮ button, a keyboard-focused tile).
export function openTileMenu(tile, { x, y, anchor } = {}) {
    closeTileMenu();
    const file = _fileFor(tile);
    if (!file) return;
    openActionMenu(_items(tile, file), { x, y, anchor, label: file.name || '', returnFocus: anchor || tile });
}

// Opens the tile menu's popup with any list of { icon, label, run, reason }
// entries, at a point or under an anchor. Used by the viewer and the
// conversation view for their media actions.
export function openActionMenu(items, { x = 0, y = 0, anchor = null, label = '', returnFocus = null } = {}) {
    closeTileMenu();
    if (!items?.length) return;
    const menu = document.createElement('div');
    menu.className = 'tile-menu';
    menu.setAttribute('role', 'menu');
    menu.setAttribute('aria-label', label);
    menu.innerHTML = items
        .map(
            (it, i) =>
                `<button type="button" role="menuitem" data-i="${i}" tabindex="-1"${it.reason ? ' aria-disabled="true"' : ''}>
                    <i class="${it.icon}" aria-hidden="true"></i>
                    <span class="tile-menu-text"><span>${escapeHtml(it.label)}</span>${it.reason ? `<small>${escapeHtml(it.reason)}</small>` : ''}</span>
                </button>`,
        )
        .join('');
    menu.addEventListener('click', (ev) => {
        const btn = ev.target.closest('[role="menuitem"]');
        if (!btn) return;
        ev.stopPropagation();
        const it = items[Number(btn.dataset.i)];
        if (!it || it.reason) return;
        closeTileMenu();
        Promise.resolve()
            .then(() => it.run())
            .catch((e) => console.error('tile menu:', e));
    });
    menu.addEventListener('keydown', _onKey);
    menu.addEventListener('contextmenu', (ev) => ev.preventDefault());
    document.body.appendChild(menu);
    _menu = menu;
    _openedAt = Date.now();
    _returnFocus = returnFocus || anchor;
    if (anchor?.matches('[data-tile-menu], [data-action-menu]')) anchor.setAttribute('aria-expanded', 'true');

    // Place it, then keep it inside the viewport (flip up / left).
    const pad = 8;
    const w = menu.offsetWidth;
    const h = menu.offsetHeight;
    let left;
    let top;
    if (anchor) {
        const r = anchor.getBoundingClientRect();
        left = r.right - w;
        top = r.bottom + 4;
        if (top + h > innerHeight - pad) top = r.top - h - 4;
    } else {
        left = x;
        top = y;
        if (left + w > innerWidth - pad) left = x - w;
        if (top + h > innerHeight - pad) top = y - h;
    }
    left = Math.max(pad, Math.min(left, innerWidth - w - pad));
    top = Math.max(pad, Math.min(top, innerHeight - h - pad));
    menu.style.left = `${Math.round(left)}px`;
    menu.style.top = `${Math.round(top)}px`;

    document.addEventListener('pointerdown', _onOutside, true);
    document.addEventListener('scroll', _onScroll, true);
    window.addEventListener('resize', _onClose);
    window.addEventListener('hashchange', _onClose);
    window.addEventListener('blur', _onClose);
    menu.querySelector('[role="menuitem"]:not([aria-disabled])')?.focus({ preventScroll: true });
}

let _wired = false;
export function initGalleryTileMenu(grid) {
    if (_wired || !grid) return;
    _wired = true;
    // Touch long-press stays multi-select: Android fires contextmenu on a
    // long-press too, so ignore it when a finger was just down.
    grid.addEventListener(
        'pointerdown',
        (ev) => {
            if (ev.pointerType === 'touch') _lastTouch = Date.now();
        },
        { passive: true, capture: true },
    );
    grid.addEventListener('contextmenu', (ev) => {
        const tile = ev.target.closest('.media-item[data-index]');
        if (!tile || state.selectMode) return;
        if (ev.pointerType === 'touch' || Date.now() - _lastTouch < 1500) return;
        if (!_fileFor(tile)) return;
        ev.preventDefault();
        openTileMenu(tile, { x: ev.clientX, y: ev.clientY });
    });
    // The ⋮ button. Capture phase: runs before the tile's own click
    // handler (open viewer) and stops it.
    grid.addEventListener(
        'click',
        (ev) => {
            const btn = ev.target.closest('[data-tile-menu]');
            if (!btn) return;
            ev.preventDefault();
            ev.stopPropagation();
            const tile = btn.closest('.media-item[data-index]');
            if (_menu && _returnFocus === btn) closeTileMenu();
            else if (tile) openTileMenu(tile, { anchor: btn });
        },
        true,
    );
    // Keyboard: the ContextMenu key or Shift+F10 on a focused tile.
    grid.addEventListener('keydown', (ev) => {
        if (ev.key !== 'ContextMenu' && !(ev.key === 'F10' && ev.shiftKey)) return;
        const tile = ev.target.closest?.('.media-item[data-index]');
        if (!tile) return;
        ev.preventDefault();
        openTileMenu(tile, { anchor: tile.querySelector('[data-tile-menu]') || tile });
    });
}
