// Gallery toolbar — the search box and the "Sort & filter" sheet that sit
// above the type tabs (All / Photos / Videos / Files / Audio).
//
// Search: typing (debounced) searches file names, captions and chat names through
// GET /api/downloads/search, scoped to the open chat or to All Media, and
// keeps the active type tab and pinned filter. Results use the normal
// gallery grid, paging and viewer; the loaders in app.js read
// `state.searchQuery` to pick the endpoint.
//
// Sort & filter: one sheet that combines the type (mirrors the tabs), the
// order, the pinned mode and the layout. The order is kept in localStorage
// (tgdl-gallery-sort; absent = newest download first). Pinned mode is stored exactly where the old
// controls kept it, so saved preferences carry over:
//   all   → state.pinnedFilter = false, localStorage tgdl-pinned-first = '0'
//   first → state.pinnedFilter = false, localStorage tgdl-pinned-first = '1'
//   only  → state.pinnedFilter = true  (the old "Pinned" chip; not persisted)

import { state } from './store.js';
import { openSheet } from './sheet.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';
import { escapeHtml } from './utils.js';
import { api } from './api.js';

const SORT_KEY = 'tgdl-gallery-sort';
const PINNED_FIRST_KEY = 'tgdl-pinned-first';
const SEARCH_DEBOUNCE_MS = 300;

let _hooks = {};
let _wired = false;
let _debounce = 0;
let _lastTotal = null;

export function isPinnedFirst() {
    try {
        return localStorage.getItem(PINNED_FIRST_KEY) === '1';
    } catch {
        return false;
    }
}

/** 'all' | 'first' | 'only' */
export function getPinnedMode() {
    if (state.pinnedFilter) return 'only';
    return isPinnedFirst() ? 'first' : 'all';
}

function setPinnedMode(mode) {
    state.pinnedFilter = mode === 'only';
    if (mode !== 'only') {
        try {
            localStorage.setItem(PINNED_FIRST_KEY, mode === 'first' ? '1' : '0');
        } catch {}
    }
}

/** '' (newest download first) | 'posted' | 'posted_asc' | 'liked' | 'size' */
export function gallerySort() {
    try {
        const id = localStorage.getItem(SORT_KEY) || '';
        return SORTS.some((s) => s.id === id) ? id : '';
    } catch {
        return '';
    }
}

function setSort(id) {
    try {
        if (id) localStorage.setItem(SORT_KEY, id);
        else localStorage.removeItem(SORT_KEY);
    } catch {}
}

/** The time a file is listed under: its post's while sorted by that. */
export function galleryTime(file) {
    if ((gallerySort().startsWith('posted') || state.galleryRange) && file.postedAt) return file.postedAt;
    return state.collection?.kind === 'gone' && !gallerySort() && !state.searchQuery && file.goneAt ? file.goneAt : file.modified;
}

/** Query-string suffix for the order and pinned mode, shared by every gallery feed. */
export function orderQs() {
    const mode = getPinnedMode();
    const sort = gallerySort() ? `&sort=${gallerySort()}` : '';
    if (mode === 'only') return `&pinned=1${isPinnedFirst() ? '&pinnedFirst=1' : ''}${sort}`;
    return (mode === 'first' ? '&pinnedFirst=1' : '') + sort;
}

const $ = (id) => document.getElementById(id);

/**
 * Wire the toolbar once. Hooks:
 *   reload()          — refetch page 1 of the current gallery view
 *   setType(type)     — switch the type tab (same path as a tab click)
 *   saveSearch()      — keep what is shown as an album
 */
export function setupGalleryToolbar(hooks = {}) {
    _hooks = hooks;
    if (_wired) return;
    const input = $('gallery-search-input');
    const clear = $('gallery-search-clear');
    const filterBtn = $('gallery-filter-btn');
    if (!input) return;
    _wired = true;

    input.addEventListener('input', () => {
        _syncClear();
        clearTimeout(_debounce);
        _debounce = setTimeout(() => _apply(input.value), SEARCH_DEBOUNCE_MS);
    });
    input.addEventListener('keydown', (e) => {
        if (e.key === 'Enter') {
            e.preventDefault();
            clearTimeout(_debounce);
            _apply(input.value);
            // Phones: hide the keyboard so the results are visible.
            if (window.matchMedia?.('(pointer: coarse)').matches) input.blur();
        } else if (e.key === 'Escape') {
            e.preventDefault();
            if (input.value) {
                input.value = '';
                clearTimeout(_debounce);
                _apply('');
            } else {
                input.blur();
            }
        }
    });
    // A native search input's own ✕ (WebKit) fires `search` with an empty value.
    input.addEventListener('search', () => {
        if (!input.value) {
            clearTimeout(_debounce);
            _apply('');
        }
    });
    clear?.addEventListener('click', () => {
        input.value = '';
        clearTimeout(_debounce);
        _apply('');
        input.focus();
    });
    filterBtn?.addEventListener('click', openFilterSheet);
    $('gallery-search-save')?.addEventListener('click', () => _hooks.saveSearch?.());
    onLanguageChange(() => syncGalleryToolbar());
    syncGalleryToolbar();
}

function _apply(raw) {
    const q = String(raw || '').trim();
    if (q === (state.searchQuery || '')) {
        _syncClear();
        return;
    }
    state.searchQuery = q;
    _lastTotal = null;
    syncGalleryToolbar();
    _hooks.reload?.();
}

function _syncClear() {
    const input = $('gallery-search-input');
    $('gallery-search-clear')?.classList.toggle('hidden', !input?.value);
    // Offered for a search, and for a hashtag as it is. Not for one inside a
    // hand-made album: a saved search cannot stand for that.
    const c = state.collection;
    $('gallery-share')?.classList.toggle('hidden', !(state.role === 'admin' && c?.kind === 'album' && c.name));
    const savable = c?.kind === 'album' ? c.search && state.searchQuery : state.searchQuery || c?.kind === 'tag' || c?.kind === 'person';
    $('gallery-search-save')?.classList.toggle('hidden', !(state.role === 'admin' && savable && !state.viewerPeerScope));
}

/** Drop the query without reloading (the caller is about to load a new view). */
export function resetGallerySearch() {
    clearTimeout(_debounce);
    state.searchQuery = '';
    _lastTotal = null;
    const input = $('gallery-search-input');
    if (input) input.value = '';
    syncGalleryToolbar();
}

/** Clear the query and reload the current view. */
export function clearGallerySearch() {
    const had = !!state.searchQuery;
    resetGallerySearch();
    if (had) _hooks.reload?.();
}

/** "1 result" / "12 results" (localised, grouped digits). */
export function formatResultCount(total) {
    const n = Number(total) || 0;
    return n === 1
        ? i18nT('gallery.search.results_one', '1 result')
        : i18nTf(
              'gallery.search.results',
              { count: n.toLocaleString() },
              `${n.toLocaleString()} results`,
          );
}

/** Called by the loaders once page 1 of a search lands. */
export function setSearchResultCount(total) {
    _lastTotal = Number.isFinite(total) ? total : null;
    _syncCount();
}

function _syncCount() {
    const el = $('gallery-search-count');
    if (!el) return;
    // 0 → the empty state below says it in full.
    if (state.searchQuery && _lastTotal) {
        el.textContent = formatResultCount(_lastTotal);
        el.classList.remove('hidden');
    } else {
        el.textContent = '';
        el.classList.add('hidden');
    }
}

export function focusGallerySearch() {
    const input = $('gallery-search-input');
    if (!input || input.offsetParent === null) return false;
    input.focus();
    input.select?.();
    return true;
}

/** Placeholder, clear button, result count and the filter button state. */
export function syncGalleryToolbar() {
    const input = $('gallery-search-input');
    if (input) {
        const inGroup = !!state.currentGroupId;
        input.placeholder = state.collection
            ? i18nT('gallery.search.placeholder_album', 'Search in here')
            : inGroup
            ? i18nT('gallery.search.placeholder_group', 'Search this chat')
            : i18nT('gallery.search.placeholder', 'Search files and captions');
        if ((input.value || '').trim() !== (state.searchQuery || '')) {
            // Only overwrite while the user isn't mid-typing a new query.
            if (document.activeElement !== input) input.value = state.searchQuery || '';
        }
    }
    _syncClear();
    _syncCount();
    _syncFilterButton();
}

function _syncFilterButton() {
    const btn = $('gallery-filter-btn');
    if (!btn) return;
    const mode = getPinnedMode();
    const label = $('gallery-filter-label');
    const dot = $('gallery-filter-dot');
    const sort = SORTS.find((s) => s.id === gallerySort());
    const text =
        mode === 'only'
            ? i18nT('gallery.filter.state_only', 'Pinned only')
            : mode === 'first'
              ? i18nT('gallery.filter.state_first', 'Pinned first')
              : sort.id
                ? i18nT(sort.k, sort.def)
                : i18nT('gallery.filter.button', 'Filter');
    const plain = mode === 'all' && !sort.id;
    if (label) label.textContent = text;
    btn.classList.toggle('is-active', !plain);
    dot?.classList.toggle('hidden', plain);
    const title = i18nT('gallery.filter.title', 'Sort & filter');
    btn.setAttribute('aria-label', plain ? title : `${title}: ${text}`);
}

// ─── Sort & filter sheet ────────────────────────────────────────────

const TYPES = [
    { id: 'all', icon: 'ri-apps-2-line', k: 'viewer.tab.all', def: 'All' },
    { id: 'images', icon: 'ri-image-line', k: 'viewer.tab.images', def: 'Photos' },
    { id: 'videos', icon: 'ri-film-line', k: 'viewer.tab.videos', def: 'Videos' },
    { id: 'documents', icon: 'ri-file-text-line', k: 'viewer.tab.documents', def: 'Files' },
    { id: 'audio', icon: 'ri-music-2-line', k: 'viewer.tab.audio', def: 'Audio' },
];
const SORTS = [
    { id: '', icon: 'ri-download-2-line', k: 'gallery.sort.downloaded', def: 'Latest download' },
    { id: 'posted', icon: 'ri-calendar-line', k: 'gallery.sort.posted', def: 'Newest post' },
    { id: 'posted_asc', icon: 'ri-history-line', k: 'gallery.sort.posted_asc', def: 'Oldest post' },
    { id: 'liked', icon: 'ri-heart-3-line', k: 'gallery.sort.liked', def: 'Most liked' },
    { id: 'size', icon: 'ri-hard-drive-2-line', k: 'gallery.sort.size', def: 'Largest file' },
];
const PINNED = [
    { id: 'all', icon: 'ri-stack-line', k: 'gallery.filter.pinned_all', def: 'With the rest' },
    { id: 'first', icon: 'ri-pushpin-2-line', k: 'gallery.filter.pinned_first', def: 'First' },
    { id: 'only', icon: 'ri-pushpin-2-fill', k: 'gallery.filter.pinned_only', def: 'Only these' },
];
const LAYOUTS = [
    { id: 'grid', icon: 'ri-layout-grid-line', k: 'header.view_mode.grid', def: 'Grid' },
    { id: 'compact', icon: 'ri-grid-line', k: 'header.view_mode.compact', def: 'Compact' },
    { id: 'list', icon: 'ri-list-check-2', k: 'header.view_mode.list', def: 'List' },
];

function _segment(name, items, current, labelKey, labelDef) {
    const label = i18nT(labelKey, labelDef);
    return `
        <div class="gf-seg" role="radiogroup" aria-label="${escapeHtml(label)}" data-gf-group="${name}">
            ${items
                .map(
                    (it) => `
                <button type="button" role="radio" class="gf-seg-btn" data-gf-${name}="${it.id}"
                    aria-checked="${it.id === current ? 'true' : 'false'}">
                    <i class="${it.icon}" aria-hidden="true"></i>
                    <span>${escapeHtml(i18nT(it.k, it.def))}</span>
                </button>`,
                )
                .join('')}
        </div>`;
}

function _sheetHtml() {
    const pinned = getPinnedMode();
    const layout = state.viewMode || 'grid';
    return `
        <div class="gf-sheet">
            <section class="gf-section">
                <h4 class="gf-heading">${escapeHtml(i18nT('gallery.filter.type', 'Show'))}</h4>
                ${_segment('type', TYPES, state.currentFilter || 'all', 'gallery.filter.type', 'Show')}
            </section>
            <section class="gf-section">
                <h4 class="gf-heading">${escapeHtml(i18nT('gallery.filter.order', 'Order'))}</h4>
                <div class="gf-list" role="radiogroup" aria-label="${escapeHtml(i18nT('gallery.filter.order', 'Order'))}">
                    ${SORTS.map(
                        (s) => `
                        <button type="button" role="radio" class="gf-option" data-gf-sort="${s.id}"
                            aria-checked="${s.id === gallerySort() ? 'true' : 'false'}">
                            <i class="${s.icon} gf-option-icon" aria-hidden="true"></i>
                            <span class="gf-option-label">${escapeHtml(i18nT(s.k, s.def))}</span>
                            <i class="ri-check-line gf-option-check" aria-hidden="true"></i>
                        </button>`,
                    ).join('')}
                </div>
                <p class="gf-note hidden" data-gf-undated aria-live="polite"></p>
            </section>
            <section class="gf-section">
                <h4 class="gf-heading">${escapeHtml(i18nT('gallery.filter.pinned', 'Pinned files'))}</h4>
                ${_segment('pinned', PINNED, pinned, 'gallery.filter.pinned', 'Pinned files')}
            </section>
            <section class="gf-section">
                <h4 class="gf-heading">${escapeHtml(i18nT('gallery.filter.layout', 'Layout'))}</h4>
                ${_segment('layout', LAYOUTS, layout, 'gallery.filter.layout', 'Layout')}
            </section>
            <div class="gf-footer">
                <button type="button" class="gf-reset" data-gf-reset>
                    <i class="ri-restart-line" aria-hidden="true"></i>
                    <span>${escapeHtml(i18nT('gallery.filter.reset', 'Reset'))}</span>
                </button>
                <button type="button" class="tg-btn gf-done" data-gf-done>${escapeHtml(i18nT('common.done', 'Done'))}</button>
            </div>
        </div>`;
}

function _paint(root) {
    const pinned = getPinnedMode();
    const type = state.currentFilter || 'all';
    const layout = state.viewMode || 'grid';
    root.querySelectorAll('[data-gf-type]').forEach((b) =>
        b.setAttribute('aria-checked', b.dataset.gfType === type ? 'true' : 'false'),
    );
    root.querySelectorAll('[data-gf-pinned]').forEach((b) =>
        b.setAttribute('aria-checked', b.dataset.gfPinned === pinned ? 'true' : 'false'),
    );
    root.querySelectorAll('[data-gf-sort]').forEach((b) =>
        b.setAttribute('aria-checked', b.dataset.gfSort === gallerySort() ? 'true' : 'false'),
    );
    _paintUndated(root);
    root.querySelectorAll('[data-gf-layout]').forEach((b) =>
        b.setAttribute('aria-checked', b.dataset.gfLayout === layout ? 'true' : 'false'),
    );
    const reset = root.querySelector('[data-gf-reset]');
    if (reset) reset.disabled = type === 'all' && pinned === 'all' && !gallerySort();
}

// Files from before 3.33 get their post date from Telegram bit by bit; until
// then they are sorted by when they were downloaded.
let _undated = null;
function _paintUndated(root) {
    const note = root.querySelector('[data-gf-undated]');
    if (!note) return;
    const liked = gallerySort() === 'liked';
    const left = (liked ? _undated?.uncounted : _undated?.left) || 0;
    const show = (liked || gallerySort().startsWith('posted')) && left > 0;
    note.classList.toggle('hidden', !show);
    if (!show) return;
    const count = left.toLocaleString();
    if (liked) {
        note.textContent = i18nTf('gallery.sort.uncounted', { count }, `The reactions to ${count} files are not known yet. They are read from Telegram little by little while an account is connected.`);
        return;
    }
    note.textContent = _undated.reading
        ? i18nTf('gallery.sort.undated', { count }, `Post dates of ${count} older files are still being read from Telegram. Until then they are sorted by download date.`)
        : i18nTf('gallery.sort.undated_offline', { count }, `${count} older files have no post date yet and are sorted by download date. The dates are read while an account is connected.`);
}

export function openFilterSheet() {
    const wrap = document.createElement('div');
    wrap.innerHTML = _sheetHtml();
    const handle = openSheet({
        title: i18nT('gallery.filter.title', 'Sort & filter'),
        content: wrap,
        size: 'sm',
        onClose: () => $('gallery-filter-btn')?.focus?.(),
    });
    _paint(wrap);
    api.get('/api/downloads/undated')
        .then((r) => {
            _undated = r;
            _paintUndated(wrap);
        })
        .catch(() => {});
    wrap.addEventListener('click', (e) => {
        const sortBtn = e.target.closest('[data-gf-sort]');
        if (sortBtn) {
            if (sortBtn.dataset.gfSort !== gallerySort()) {
                setSort(sortBtn.dataset.gfSort);
                _syncFilterButton();
                _hooks.reload?.();
            }
            _paint(wrap);
            return;
        }
        const typeBtn = e.target.closest('[data-gf-type]');
        if (typeBtn) {
            if (typeBtn.dataset.gfType !== (state.currentFilter || 'all')) {
                _hooks.setType?.(typeBtn.dataset.gfType);
            }
            _paint(wrap);
            return;
        }
        const pinBtn = e.target.closest('[data-gf-pinned]');
        if (pinBtn) {
            if (pinBtn.dataset.gfPinned !== getPinnedMode()) {
                setPinnedMode(pinBtn.dataset.gfPinned);
                _syncFilterButton();
                _hooks.reload?.();
            }
            _paint(wrap);
            return;
        }
        const layoutBtn = e.target.closest('[data-gf-layout]');
        if (layoutBtn) {
            document
                .querySelector(`#view-mode-menu [data-vm="${layoutBtn.dataset.gfLayout}"]`)
                ?.click();
            _paint(wrap);
            return;
        }
        if (e.target.closest('[data-gf-reset]')) {
            const typeChanged = (state.currentFilter || 'all') !== 'all';
            const pinChanged = getPinnedMode() !== 'all' || !!gallerySort();
            setPinnedMode('all');
            setSort('');
            _syncFilterButton();
            // setType reloads; only reload separately when it won't run.
            if (typeChanged) _hooks.setType?.('all');
            else if (pinChanged) _hooks.reload?.();
            _paint(wrap);
            return;
        }
        if (e.target.closest('[data-gf-done]')) handle.close();
    });
    // Arrow keys move within a radio group, like native radios.
    wrap.addEventListener('keydown', (e) => {
        if (!['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown'].includes(e.key)) return;
        const btn = e.target.closest('[role="radio"]');
        const group = btn?.parentElement;
        if (!group) return;
        const radios = [...group.querySelectorAll('[role="radio"]')];
        const i = radios.indexOf(btn);
        const step = e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 1;
        const next = radios[(i + step + radios.length) % radios.length];
        e.preventDefault();
        next.focus();
        next.click();
    });
    return handle;
}
