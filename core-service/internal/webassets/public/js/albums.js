// Albums: files put together by hand, or a saved search that keeps itself up
// to date. The page (#/albums) also lists the hashtags found in captions,
// and the people with a name, which work like albums nobody had to make. An album or a tag opens in the
// gallery (#/album/<id>, #/tag/<tag>; see _showCollection in app.js).

import { state } from './store.js';
import { api } from './api.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';
import { escapeHtml, showToast } from './utils.js';
import { openSheet, promptSheet, confirmSheet } from './sheet.js';
import { getThumbUrl } from './media-url.js';
import { openActionMenu } from './gallery-tile-menu.js';
import { navigate } from './router.js';

const TAGS_SHOWN = 40;
const num = (n) => Number(n || 0).toLocaleString();
const admin = () => state.role === 'admin';

let _albums = null;
let _tags = null;
let _people = []; // with a name (Maintenance → Faces)
let _gone = null; // files whose post was deleted on Telegram
let _allTags = false;
let _failed = false;
let _seq = 0;
let _wired = false;

export const albumHref = (id) => `#/album/${Number(id)}`;
export const personHref = (name) => `#/person/${encodeURIComponent(name)}`;
export const tagHref = (tag) => `#/tag/${encodeURIComponent(tag)}`;

function _filesText(n) {
    return n === 1 ? i18nT('albums.files_one', '1 file') : i18nTf('albums.files', { n: num(n) }, `${num(n)} files`);
}

const _root = () => document.getElementById('page-albums');

export async function showAlbums() {
    const root = _root();
    if (!root) return;
    if (!_wired) {
        _wired = true;
        root.addEventListener('click', _onClick);
        onLanguageChange(() => _albums && _render());
    }
    if (!_albums) root.innerHTML = `<div class="albums-loading" role="status"><i class="ri-loader-4-line animate-spin" aria-hidden="true"></i></div>`;
    await _load();
}

async function _load() {
    const seq = ++_seq;
    const [albums, tags] = await Promise.allSettled([api.get('/api/albums'), api.get('/api/albums/hashtags?limit=500')]);
    if (seq !== _seq) return;
    _failed = albums.status === 'rejected';
    if (!_failed) {
        _albums = albums.value?.albums || [];
        _gone = albums.value?.gone || null;
        _people = albums.value?.people || [];
    }
    _tags = tags.status === 'fulfilled' ? tags.value : { total: 0, tags: [] };
    _render();
}

function _render() {
    const root = _root();
    if (!root) return;
    if (_failed) {
        root.innerHTML = `<div class="albums-empty"><p>${escapeHtml(i18nT('albums.load_failed', 'The albums could not be loaded.'))}</p>
            <button type="button" class="tg-btn-secondary" data-albums-retry>${escapeHtml(i18nT('albums.retry', 'Try again'))}</button></div>`;
        return;
    }
    const make = admin()
        ? `<button type="button" class="tg-btn albums-new" data-album-new><i class="ri-add-line" aria-hidden="true"></i><span>${escapeHtml(i18nT('albums.new', 'New album'))}</span></button>`
        : '';
    const goneCover = _gone?.cover ? getThumbUrl({ id: _gone.cover }, 320) : null;
    const gone = _gone
        ? `<div class="album-card"><a href="#/deleted" class="album-open">
                <span class="album-cover"><i class="ri-chat-delete-line" aria-hidden="true"></i>${goneCover ? `<img loading="lazy" decoding="async" alt="" src="${escapeHtml(goneCover)}">` : ''}</span>
                <span class="album-name">${escapeHtml(i18nT('gone.title', 'Deleted on Telegram'))}</span>
                <span class="album-count"><i class="ri-chat-delete-line" aria-hidden="true"></i> ${escapeHtml(_filesText(_gone.count))}</span></a></div>`
        : '';
    const cards = gone + _albums
        .map((a) => {
            const cover = a.cover ? getThumbUrl({ id: a.cover }, 320) : null;
            const more = escapeHtml(i18nTf('albums.more', { name: a.name }, `Actions for ${a.name}`));
            return `<div class="album-card">
                <a href="${albumHref(a.id)}" class="album-open">
                    <span class="album-cover"><i class="${a.search ? 'ri-search-line' : 'ri-image-line'}" aria-hidden="true"></i>${cover ? `<img loading="lazy" decoding="async" alt="" src="${escapeHtml(cover)}">` : ''}</span>
                    <span class="album-name">${escapeHtml(a.name)}</span>
                    <span class="album-count">${a.search ? `<i class="ri-search-line" title="${escapeHtml(i18nT('albums.saved_search', 'Saved search'))}" aria-label="${escapeHtml(i18nT('albums.saved_search', 'Saved search'))}"></i> ` : ''}${escapeHtml(_filesText(a.count))}</span>
                </a>
                ${admin() ? `<button type="button" class="album-more" data-album-more="${Number(a.id)}" data-action-menu aria-haspopup="menu" title="${more}" aria-label="${more}"><i class="ri-more-2-fill" aria-hidden="true"></i></button>` : ''}
            </div>`;
        })
        .join('');
    const tags = _tags?.tags || [];
    const shown = _allTags ? tags : tags.slice(0, TAGS_SHOWN);
    root.innerHTML = `
        <div class="albums-head"><h3>${escapeHtml(i18nT('albums.title', 'Albums'))}</h3>${make}</div>
        ${
            cards
                ? `<div class="albums-grid">${cards}</div>`
                : `<div class="albums-empty"><i class="ri-folder-image-line" aria-hidden="true"></i>
                    <p>${escapeHtml(i18nT('albums.empty', 'No albums yet.'))}</p>
                    ${admin() ? `<p class="albums-hint">${escapeHtml(i18nT('albums.empty_hint', 'Select files in the library and press Album, or search for something and save the search as an album.'))}</p>` : ''}
                </div>`
        }
        ${
            _people.length
                ? `<section class="albums-people" aria-labelledby="albums-people-title">
                    <h3 id="albums-people-title">${escapeHtml(i18nT('albums.people', 'People'))}</h3>
                    <div class="albums-people-list">${_people
                        .map(
                            (p) => `<a class="album-person" href="${escapeHtml(personHref(p.name))}">
                                <span class="album-face"><i class="ri-user-line" aria-hidden="true"></i><img loading="lazy" decoding="async" alt="" src="/api/ai/person/${Number(p.id)}/face?w=160"></span>
                                <span class="album-person-name">${escapeHtml(p.name)}</span><span class="album-count">${escapeHtml(_filesText(p.count))}</span></a>`,
                        )
                        .join('')}</div>
                </section>`
                : ''
        }
        ${
            tags.length
                ? `<section class="albums-tags" aria-labelledby="albums-tags-title">
                    <h3 id="albums-tags-title">${escapeHtml(i18nT('albums.tags', 'Hashtags'))}</h3>
                    <p class="albums-hint">${escapeHtml(i18nT('albums.tags_hint', 'Found in the captions of your files.'))}</p>
                    <div class="albums-tag-list">${shown
                        .map((t) => `<a class="album-tag" href="${escapeHtml(tagHref(t.tag))}">#${escapeHtml(t.tag)} <span>${num(t.count)}</span></a>`)
                        .join('')}${
                        tags.length > shown.length
                            ? `<button type="button" class="album-tag is-more" data-albums-all-tags>${escapeHtml(i18nTf('albums.tags_all', { n: num(tags.length) }, `Show all ${num(tags.length)}`))}</button>`
                            : ''
                    }</div>
                </section>`
                : ''
        }`;
    for (const img of root.querySelectorAll('.album-cover img, .album-face img')) img.addEventListener('error', () => img.remove(), { once: true });
}

async function _onClick(e) {
    if (e.target.closest('[data-albums-retry]')) return _load();
    if (e.target.closest('[data-albums-all-tags]')) {
        _allTags = true;
        return _render();
    }
    if (e.target.closest('[data-album-new]')) {
        const made = await createAlbum({});
        if (made) _load();
        return;
    }
    const more = e.target.closest('[data-album-more]');
    const album = more && _albums.find((a) => a.id === Number(more.dataset.albumMore));
    if (!album) return;
    openActionMenu(
        [
            { icon: 'ri-share-line', label: i18nT('gallery.context.share', 'Share link'), run: () => shareAlbum(album) },
            { icon: 'ri-edit-line', label: i18nT('albums.rename', 'Rename'), run: async () => (await renameAlbum(album)) && _load() },
            { icon: 'ri-delete-bin-line', label: i18nT('albums.delete', 'Delete album'), run: async () => (await deleteAlbum(album)) && _load() },
        ],
        { anchor: more, label: album.name },
    );
}

function _fail(e) {
    const taken = e?.data?.code === 'ALBUM_EXISTS';
    showToast(
        taken ? i18nT('albums.exists', 'There is an album with this name already.') : i18nT('albums.failed', 'That did not work. Try again.'),
        'error',
    );
}

/** Ask for a name and make an album of `ids`, or of a `search`. */
export async function createAlbum({ ids = null, search = null, name = '' }) {
    const value = await promptSheet({
        title: search ? i18nT('albums.save_search', 'Save search as album') : i18nT('albums.new', 'New album'),
        message: search ? i18nT('albums.save_search_hint', 'The album always shows what the search finds, new files too.') : '',
        placeholder: i18nT('albums.name', 'Name'),
        confirmLabel: i18nT('albums.create', 'Create'),
        defaultValue: name,
    });
    if (value == null || !value.trim()) return null;
    try {
        const body = { name: value.trim().slice(0, 100) };
        if (search) body.search = search;
        const parts = ids?.length ? _parts(ids) : [];
        if (parts.length) body.ids = parts.shift();
        const made = await api.post('/api/albums', body);
        for (const part of parts) await api.post(`/api/albums/${made.id}/files`, { ids: part });
        showToast(
            ids?.length
                ? i18nTf('albums.added', { n: num(ids.length), name: made.name }, `Added ${num(ids.length)} to ${made.name}`)
                : i18nTf('albums.created', { name: made.name }, `${made.name} was created`),
            'success',
        );
        return made;
    } catch (e) {
        _fail(e);
        return null;
    }
}

export async function renameAlbum(album) {
    const value = await promptSheet({
        title: i18nT('albums.rename', 'Rename'),
        placeholder: i18nT('albums.name', 'Name'),
        confirmLabel: i18nT('albums.save', 'Save'),
        defaultValue: album.name,
    });
    if (value == null || !value.trim() || value.trim() === album.name) return null;
    try {
        return await api.patch(`/api/albums/${album.id}`, { name: value.trim().slice(0, 100) });
    } catch (e) {
        _fail(e);
        return null;
    }
}

export async function shareAlbum(album) {
    const { openShareSheet } = await import('./share.js');
    await openShareSheet({ albumId: album.id, name: album.name, search: !!album.search });
}

export async function deleteAlbum(album) {
    const yes = await confirmSheet({
        title: i18nTf('albums.delete_title', { name: album.name }, `Delete ${album.name}?`),
        message: i18nT('albums.delete_body', 'Only the album goes. Its files stay in the library.'),
        confirmLabel: i18nT('albums.delete', 'Delete album'),
        danger: true,
    });
    if (!yes) return false;
    try {
        await api.delete(`/api/albums/${album.id}`);
        return true;
    } catch (e) {
        _fail(e);
        return false;
    }
}

function _parts(ids) {
    const out = [];
    for (let i = 0; i < ids.length; i += 5000) out.push(ids.slice(i, i + 5000));
    return out;
}

export async function removeFromAlbum(album, ids) {
    try {
        for (const part of _parts(ids)) await api.post(`/api/albums/${album.id}/files`, { ids: part, remove: true });
        showToast(i18nTf('albums.removed', { n: num(ids.length), name: album.name }, `Took ${num(ids.length)} out of ${album.name}`), 'success');
        return true;
    } catch (e) {
        _fail(e);
        return false;
    }
}

/** Sheet with every album: tap one to put the files in, tap again to take them out. */
export async function openAlbumPicker(ids) {
    if (!ids?.length) return;
    let albums;
    let counts = {};
    try {
        const [list, has] = await Promise.all([
            api.get('/api/albums'),
            ids.length <= 5000 ? api.post('/api/albums/containing', { ids }) : { counts: {} },
        ]);
        albums = (list?.albums || []).filter((a) => !a.search);
        counts = has?.counts || {};
    } catch (e) {
        _fail(e);
        return;
    }
    if (!albums.length) {
        await createAlbum({ ids });
        return;
    }
    const wrap = document.createElement('div');
    const mark = (a) => {
        const n = counts[a.id] || 0;
        return n >= ids.length ? 'true' : n ? 'mixed' : 'false';
    };
    const paint = () => {
        const at = wrap.querySelector('.album-pick')?.scrollTop || 0;
        const focus = document.activeElement?.dataset?.albumPick;
        wrap.innerHTML = `<div class="album-pick">
            <button type="button" class="album-pick-row is-new" data-album-pick="new"><i class="ri-add-line" aria-hidden="true"></i><span>${escapeHtml(i18nT('albums.new', 'New album'))}</span></button>
            ${albums
                .map(
                    (a) => `<button type="button" role="checkbox" aria-checked="${mark(a)}" class="album-pick-row" data-album-pick="${Number(a.id)}">
                <i class="${{ true: 'ri-checkbox-fill', mixed: 'ri-checkbox-indeterminate-line', false: 'ri-checkbox-blank-line' }[mark(a)]}" aria-hidden="true"></i>
                <span>${escapeHtml(a.name)}</span><small>${num(a.count)}</small></button>`,
                )
                .join('')}
        </div>
        <div class="album-pick-foot"><button type="button" class="tg-btn" data-album-done>${escapeHtml(i18nT('common.done', 'Done'))}</button></div>`;
        wrap.querySelector('.album-pick').scrollTop = at;
        if (focus) wrap.querySelector(`[data-album-pick="${focus}"]`)?.focus();
    };
    paint();
    const sheet = openSheet({
        title: i18nTf('albums.pick', { n: num(ids.length) }, `Albums for ${num(ids.length)} selected`),
        content: wrap,
        size: 'sm',
    });
    let busy = false;
    wrap.addEventListener('click', async (e) => {
        if (e.target.closest('[data-album-done]')) return sheet.close();
        const row = e.target.closest('[data-album-pick]');
        if (!row || busy) return;
        if (row.dataset.albumPick === 'new') {
            sheet.close();
            await createAlbum({ ids });
            return;
        }
        const album = albums.find((a) => a.id === Number(row.dataset.albumPick));
        const remove = mark(album) === 'true';
        busy = true;
        try {
            let changed = 0;
            for (const part of _parts(ids)) changed += (await api.post(`/api/albums/${album.id}/files`, { ids: part, remove })).changed || 0;
            album.count += remove ? -changed : changed;
            counts[album.id] = remove ? 0 : ids.length;
            paint();
            window.dispatchEvent(new CustomEvent('tgdl:album-changed', { detail: { id: album.id } }));
        } catch (err) {
            _fail(err);
        } finally {
            busy = false;
        }
    });
}

/** The caption with its hashtags as links; `el` is emptied first. */
export function captionInto(el, text, onOpen) {
    el.textContent = '';
    let at = 0;
    // Same rule as the server's: not inside links, not only digits.
    for (const m of text.matchAll(/(^|[^\p{L}\p{M}\p{N}_/&#=?])#([\p{L}\p{M}\p{N}_]+)/gu)) {
        if (!/\p{L}/u.test(m[2])) continue;
        const start = m.index + m[1].length;
        el.append(text.slice(at, start));
        const a = document.createElement('a');
        a.href = tagHref(m[2]);
        a.className = 'caption-tag';
        a.textContent = `#${m[2]}`;
        a.addEventListener('click', (e) => {
            if (e.ctrlKey || e.metaKey || e.shiftKey) return e.stopPropagation();
            e.preventDefault();
            e.stopPropagation();
            onOpen?.();
            navigate(tagHref(m[2]));
        });
        a.addEventListener('keydown', (e) => e.stopPropagation());
        el.append(a);
        at = start + m[2].length + 1;
    }
    el.append(text.slice(at));
}
