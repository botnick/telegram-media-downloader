// The trash: what was deleted stays for some days and can be brought back.
// The page (#/trash), the Undo that follows a deletion, and the words other
// pages use when they ask before deleting.

import { api } from './api.js';
import { ws } from './ws.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';
import { escapeHtml, formatBytes, showToast } from './utils.js';
import { confirmSheet, openSheet } from './sheet.js';

const PAGE = 100;
const KEEP = [7, 30, 90, 365];
const DAY = 864e5;
const num = (n) => Number(n || 0).toLocaleString();
const text = (key, fallback, vars) => escapeHtml(vars ? i18nTf(key, vars, fallback) : i18nT(key, fallback));

let _days = 30;
let _info = null; // the last answer, with every file loaded so far
let _picked = new Set();
let _failed = false;
let _seq = 0;
let _busy = false;
let _refresh = null;
const _announced = new Set();

const root = () => document.getElementById('page-trash');
const isOpen = () => root() && !root().classList.contains('hidden');

export const trashOn = () => _days > 0;

/** What a confirmation says: the trash sentence, or `finalText` while it is off. */
export function deleteNote(n, finalText) {
    if (!trashOn()) return finalText;
    if (n === 1) return i18nTf('trash.note_one', { days: _days }, `The file goes to the trash and can be restored for ${_days} days.`);
    if (!n) return i18nTf('trash.note', { days: _days }, `The files go to the trash and can be restored for ${_days} days.`);
    return i18nTf('trash.note_n', { n: num(n), days: _days }, `${num(n)} files go to the trash and can be restored for ${_days} days.`);
}

// ---------------------------------------------------------------- undo

const filesText = (n) => (n === 1 ? i18nT('trash.file_one', '1 file') : i18nTf('trash.files', { n: num(n) }, `${num(n)} files`));

/** Tell that files went to the trash, once per deletion, with Undo. */
export function showTrashed(batch, count) {
    if (!batch || !count || _announced.has(batch)) return;
    _announced.add(batch);
    showToast(i18nTf('trash.moved', { files: filesText(count) }, `${filesText(count)} moved to the trash`), 'info', 8000, {
        label: i18nT('trash.undo', 'Undo'),
        run: () => restore({ batch }),
    });
}

async function restore(which) {
    let restored = 0;
    let missing = 0;
    let blocked = 0;
    try {
        for (let after = 0, first = true; first || after; first = false) {
            const r = await api.post(`/api/trash/restore?after=${after}`, which);
            restored += r.restored || 0;
            missing += r.missing || 0;
            blocked += r.blocked || 0;
            after = r.next || 0;
        }
    } catch (e) {
        showToast(i18nTf('trash.failed', { msg: e?.data?.error || e.message }, `That did not work: ${e?.data?.error || e.message}`), 'error');
    }
    if (restored) showToast(i18nTf('trash.restored', { files: filesText(restored) }, `${filesText(restored)} restored`), 'success');
    if (missing) showToast(i18nTf('trash.missing', { files: filesText(missing) }, `${filesText(missing)} could not be found on the disk`), 'warning', 6000);
    if (blocked) showToast(i18nTf('trash.blocked', { files: filesText(blocked) }, `${filesText(blocked)} stayed: the library has another file from the same post`), 'warning', 6000);
    return restored;
}

// ---------------------------------------------------------------- page

export async function showTrash() {
    if (!root().dataset.wired) wire();
    _picked = new Set();
    if (!_info) root().innerHTML = '<div class="albums-loading" role="status"><i class="ri-loader-4-line animate-spin" aria-hidden="true"></i></div>';
    await load();
}

async function load(more = false) {
    const seq = ++_seq;
    const shown = _info?.files.length || 0;
    const query = more ? `limit=${PAGE}&offset=${shown}` : `limit=${Math.min(500, Math.max(PAGE, shown))}`;
    try {
        const got = await api.get(`/api/trash?${query}`);
        if (seq !== _seq) return;
        if (more) {
            const have = new Set(_info.files.map((f) => f.id));
            got.files = _info.files.concat(got.files.filter((f) => !have.has(f.id)));
        }
        _info = got;
        _failed = false;
        const ids = new Set(got.files.map((f) => f.id));
        _picked = new Set([..._picked].filter((id) => ids.has(id)));
        setInfo(got);
    } catch {
        if (seq !== _seq) return;
        _failed = !_info;
    }
    if (isOpen()) render();
}

function iconOf(kind) {
    if (/video|gif/.test(kind)) return 'ri-film-line';
    if (/audio|voice|music/.test(kind)) return 'ri-music-2-line';
    if (/photo|image|sticker/.test(kind)) return 'ri-image-line';
    return 'ri-file-line';
}

function leftText(f) {
    if (!_info.days) return '';
    const left = Math.ceil((f.deletedAt + _info.days * DAY - Date.now()) / DAY);
    if (left <= 1) return i18nT('trash.left_one', 'Less than a day left');
    return i18nTf('trash.left', { n: num(left) }, `${num(left)} days left`);
}

function keepOptions() {
    const list = [...new Set([...KEEP, _info.days].filter(Boolean))].sort((a, b) => a - b);
    return (
        list
            .map((d) => `<option value="${d}"${d === _info.days ? ' selected' : ''}>${text('trash.keep_days', `${num(d)} days`, { n: num(d) })}</option>`)
            .join('') + `<option value="0"${_info.days ? '' : ' selected'}>${text('trash.keep_off', 'Off, delete at once')}</option>`
    );
}

function tile(f) {
    const picked = _picked.has(f.id);
    const where = [f.groupName, formatBytes(f.size)].filter(Boolean).join(' · ');
    return `<li class="trash-item${picked ? ' is-picked' : ''}" data-id="${Number(f.id)}">
        <button type="button" class="trash-open" data-open title="${escapeHtml([f.name, where].filter(Boolean).join('\n'))}">
            <span class="album-cover"><i class="${iconOf(f.type)}" aria-hidden="true"></i><img loading="lazy" decoding="async" alt="" src="/api/trash/${Number(f.id)}/thumb"></span>
            <span class="trash-name">${escapeHtml(f.name || i18nT('trash.unnamed', 'Unnamed file'))}</span>
            <span class="album-count">${escapeHtml(leftText(f))}</span>
        </button>
        <button type="button" class="trash-pick" data-pick role="checkbox" aria-checked="${picked}" aria-label="${text('trash.pick', `Select ${f.name}`, { name: f.name })}"><i class="${picked ? 'ri-checkbox-circle-fill' : 'ri-checkbox-blank-circle-line'}" aria-hidden="true"></i></button>
    </li>`;
}

function render() {
    const el = root();
    if (_failed) {
        el.innerHTML = `<div class="albums-empty"><p>${text('trash.load_failed', 'The trash could not be loaded.')}</p>
            <button type="button" class="tg-btn-secondary" data-act="retry">${text('albums.retry', 'Try again')}</button></div>`;
        return;
    }
    if (!_info) return;
    const { files, count } = _info;
    const focus = document.activeElement?.closest?.('.trash-item')?.dataset.id;
    const onPick = document.activeElement?.hasAttribute?.('data-pick');
    el.innerHTML = `
        <div class="trash-head">
            <p class="trash-total">${count ? `${escapeHtml(filesText(count))} · ${formatBytes(_info.bytes)}` : ''}</p>
            <label class="trash-keep"><span>${text('trash.keep', 'Keep deleted files for')}</span>
                <select class="tg-input" data-act="days">${keepOptions()}</select></label>
            ${count ? `<button type="button" class="tg-btn-secondary trash-empty" data-act="empty">${text('trash.empty', 'Empty trash')}</button>` : ''}
        </div>
        ${
            count
                ? `<ul class="trash-grid">${files.map(tile).join('')}</ul>
                    ${files.length < count ? `<div class="trash-more"><button type="button" class="tg-btn-secondary" data-act="more">${text('trash.more', 'Show more')}</button></div>` : ''}`
                : `<div class="albums-empty"><i class="ri-delete-bin-line" aria-hidden="true"></i>
                    <p>${text('trash.is_empty', 'The trash is empty.')}</p>
                    <p class="albums-hint">${
                        _info.days
                            ? text('trash.is_empty_hint', 'Files you delete wait here and can be restored. When the disk runs short, the oldest go first.')
                            : text('trash.off_hint', 'The trash is off: deleted files are gone at once.')
                    }</p></div>`
        }
        <div class="trash-bar${_picked.size ? '' : ' hidden'}" role="toolbar">${bar()}</div>`;
    if (focus) el.querySelector(`.trash-item[data-id="${focus}"] ${onPick ? '[data-pick]' : '[data-open]'}`)?.focus({ preventScroll: true });
}

function bar() {
    return `<button type="button" class="trash-bar-icon" data-act="clear" aria-label="${text('trash.clear', 'Clear selection')}" title="${text('trash.clear', 'Clear selection')}"><i class="ri-close-line" aria-hidden="true"></i></button>
        <span class="trash-bar-count" aria-live="polite">${num(_picked.size)}</span>
        <button type="button" class="tg-btn-secondary" data-act="all">${text('trash.select_all', 'Select all')}</button>
        <button type="button" class="tg-btn-secondary trash-danger" data-act="delete">${text('trash.delete', 'Delete for good')}</button>
        <button type="button" class="tg-btn" data-act="restore">${text('trash.restore', 'Restore')}</button>`;
}

// Selecting repaints the touched tiles only, so pictures do not blink.
function paintPicked() {
    for (const li of root().querySelectorAll('.trash-item')) {
        const on = _picked.has(Number(li.dataset.id));
        if (li.classList.contains('is-picked') === on) continue;
        li.classList.toggle('is-picked', on);
        const pick = li.querySelector('[data-pick]');
        pick.setAttribute('aria-checked', on);
        pick.firstElementChild.className = on ? 'ri-checkbox-circle-fill' : 'ri-checkbox-blank-circle-line';
    }
    const el = root().querySelector('.trash-bar');
    el.classList.toggle('hidden', !_picked.size);
    const count = el.querySelector('.trash-bar-count');
    if (count) count.textContent = num(_picked.size);
}

function toggle(id) {
    if (!_picked.delete(id)) _picked.add(id);
    paintPicked();
}

async function guarded(run) {
    if (_busy) return;
    _busy = true;
    root().classList.add('is-busy');
    try {
        await run();
    } finally {
        _busy = false;
        root().classList.remove('is-busy');
        await load();
    }
}

async function remove(which, count) {
    const ok = await confirmSheet({
        title: which.all ? i18nT('trash.empty_title', 'Empty the trash?') : i18nT('trash.delete_title', 'Delete for good?'),
        message: i18nTf('trash.delete_body', { files: filesText(count) }, `${filesText(count)} will be gone from the disk. This cannot be undone.`),
        confirmLabel: which.all ? i18nT('trash.empty', 'Empty trash') : i18nT('trash.delete', 'Delete for good'),
        danger: true,
    });
    if (!ok) return false;
    await guarded(async () => {
        try {
            let next = 1;
            while (next) next = (await api.post('/api/trash/delete', which)).next;
            _picked.clear();
        } catch (e) {
            showToast(i18nTf('trash.failed', { msg: e?.data?.error || e.message }, `That did not work: ${e?.data?.error || e.message}`), 'error');
        }
    });
    return true;
}

async function setDays(select) {
    const days = Number(select.value);
    const undo = () => (select.value = String(_info.days));
    if (days && _info.oldest && _info.oldest < Date.now() - days * DAY) {
        const ok = await confirmSheet({
            title: i18nT('trash.shorter_title', 'Keep files for less time?'),
            message: i18nTf('trash.shorter_body', { n: num(days) }, `Files deleted more than ${num(days)} days ago are gone for good then.`),
            confirmLabel: i18nT('trash.shorter_ok', 'Change'),
            danger: true,
        });
        if (!ok) return undo();
    }
    try {
        await api.post('/api/config', { trash: { days } });
        showToast(i18nT('trash.saved', 'Saved'), 'success');
    } catch (e) {
        undo();
        showToast(i18nTf('trash.failed', { msg: e?.data?.error || e.message }, `That did not work: ${e?.data?.error || e.message}`), 'error');
        return;
    }
    await load();
}

function preview(f) {
    const src = `/api/trash/${Number(f.id)}/file`;
    const icon = iconOf(f.type);
    const show =
        icon === 'ri-film-line'
            ? `<video controls playsinline preload="metadata" poster="/api/trash/${Number(f.id)}/thumb" src="${src}"></video>`
            : icon === 'ri-music-2-line'
              ? `<audio controls preload="metadata" src="${src}"></audio>`
              : icon === 'ri-image-line'
                ? `<img alt="" src="${src}">`
                : `<i class="${icon}" aria-hidden="true"></i>`;
    const wrap = document.createElement('div');
    wrap.innerHTML = `<div class="trash-preview">${show}</div>
        <p class="albums-hint">${escapeHtml([f.groupName, formatBytes(f.size), leftText(f)].filter(Boolean).join(' · '))}</p>
        <div class="trash-preview-foot"><button type="button" class="tg-btn-secondary trash-danger" data-p="delete">${text('trash.delete', 'Delete for good')}</button>
            <button type="button" class="tg-btn" data-p="restore">${text('trash.restore', 'Restore')}</button></div>`;
    // A picture the browser cannot show: its small one.
    wrap.querySelector('.trash-preview img')?.addEventListener('error', (e) => (e.target.src = `/api/trash/${Number(f.id)}/thumb`), { once: true });
    const sheet = openSheet({ title: f.name || i18nT('trash.unnamed', 'Unnamed file'), content: wrap, size: 'md' });
    wrap.addEventListener('click', async (e) => {
        const what = e.target.closest('[data-p]')?.dataset.p;
        if (what === 'restore') {
            sheet.close();
            guarded(() => restore({ ids: [f.id] }));
        } else if (what === 'delete' && (await remove({ ids: [f.id] }, 1))) sheet.close();
    });
}

function onClick(e) {
    const act = e.target.closest('[data-act]')?.dataset.act;
    if (act === 'retry') return load();
    if (act === 'more') return load(true);
    if (act === 'empty') return remove({ all: true }, _info.count);
    if (act === 'clear') {
        _picked.clear();
        return paintPicked();
    }
    if (act === 'all') {
        _info.files.forEach((f) => _picked.add(f.id));
        return paintPicked();
    }
    if (act === 'delete') return remove({ ids: [..._picked] }, _picked.size);
    if (act === 'restore') {
        const ids = [..._picked];
        return guarded(() => restore({ ids }));
    }
    const id = Number(e.target.closest('.trash-item')?.dataset.id);
    if (!id) return;
    if (_picked.size || e.target.closest('[data-pick]')) return toggle(id);
    preview(_info.files.find((f) => f.id === id));
}

function wire() {
    const el = root();
    el.dataset.wired = '1';
    el.addEventListener('click', onClick);
    el.addEventListener('change', (e) => e.target.dataset.act === 'days' && setDays(e.target));
    // Without a picture the icon behind it shows.
    el.addEventListener('error', (e) => e.target.matches?.('.album-cover img') && e.target.remove(), true);
}

// ---------------------------------------------------------------- everywhere

// The way in shows while there is something in the trash.
function setInfo(info) {
    _days = info.days;
    for (const el of document.querySelectorAll('[data-trash-link]')) el.classList.toggle('hidden', !info.count);
    const sub = document.getElementById('sidebar-trash-count');
    if (sub) sub.textContent = filesText(info.count);
}

export function initTrash() {
    const read = () => api.get('/api/trash?limit=1').then((info) => {
        setInfo(info);
        // The page keeps its list; its next opening reads it again.
        if (!isOpen()) _info = null;
    });
    const soon = () => {
        clearTimeout(_refresh);
        _refresh = setTimeout(() => (isOpen() ? _busy || load() : read().catch(() => {})), 400);
    };
    read().catch(() => {});
    ws.on('trash_changed', soon);
    ws.on('config_updated', soon);
    ws.on('__ws_open', soon);
    ws.on('dedup_delete_done', (m) => showTrashed(m?.trash, m?.dbDeleted ?? m?.removed));
    ws.on('nsfw_bulk_done', (m) => showTrashed(m?.trash, m?.deleted));
    onLanguageChange(() => {
        read().catch(() => {});
        if (isOpen() && _info) render();
    });
}
