// Where a video or a long recording was left. An admin's place is kept on the
// server, so every browser continues from it; guests (one shared password)
// and other dashboards' files keep the per-browser one only.
// Also draws the Continue watching row above All Media.

import { state } from './store.js';
import { api } from './api.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';
import { escapeHtml, showToast } from './utils.js';
import { getThumbUrl, isPeerRow } from './media-url.js';

const SAVE_EVERY_MS = 15000;
const MIN_POSITION = 10; // a glance is not a start
const MIN_VIDEO = 60;
const MIN_AUDIO = 600; // songs start over, long recordings continue

const _sending = new Map(); // file id → last save on its way

export function resumeAllowed() {
    return localStorage.getItem('viewer-no-resume') !== '1';
}

/** Only the end credits are left; the server uses the same rule. */
export function isFinished(position, duration) {
    return duration > 0 && duration - position <= Math.min(duration / 20, 180);
}

function _onServer(file) {
    return state.role === 'admin' && Number(file?.id) > 0 && !isPeerRow(file) && resumeAllowed();
}

function _put(id, position, duration) {
    const p = fetch(`/api/watch/${id}`, {
        method: 'PUT',
        credentials: 'same-origin',
        keepalive: true, // survives closing the tab
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ position, duration }),
    })
        .catch(() => {})
        .finally(() => {
            if (_sending.get(id) === p) _sending.delete(id);
        });
    _sending.set(id, p);
    return p;
}

/**
 * Follow `el` (a <video> or <audio>) while it plays `file`. Returns
 *   place()  the server's { position, done }, or null when it knows nothing
 *   stop()   save and let go; call it before the source is taken away
 */
export function followPlayback(el, file) {
    if (!_onServer(file)) return { place: async () => null, stop() {} };
    const id = Number(file.id);
    const min = el.tagName === 'AUDIO' ? MIN_AUDIO : MIN_VIDEO;
    let sent = null;
    let last = Date.now();
    let stopped = false;

    const save = () => {
        const duration = el.duration;
        const position = el.ended ? duration : el.currentTime;
        if (!Number.isFinite(duration) || duration < min || !(position >= MIN_POSITION)) return;
        if (sent !== null && Math.abs(sent - position) < 1) return;
        sent = position;
        last = Date.now();
        _put(id, Math.min(position, duration), duration);
        const done = isFinished(position, duration);
        file.watched = done ? 1 : position / duration;
        _paintTile(file);
    };
    const onTime = () => {
        if (!el.paused && Date.now() - last >= SAVE_EVERY_MS) save();
    };
    const onHide = () => {
        if (document.visibilityState === 'hidden') save();
    };
    const events = [
        [el, 'timeupdate', onTime],
        [el, 'pause', save],
        [el, 'ended', save],
        [document, 'visibilitychange', onHide],
        [window, 'pagehide', save],
    ];
    for (const [on, name, fn] of events) on.addEventListener(name, fn);

    return {
        async place() {
            try {
                await _sending.get(id);
                const r = await fetch(`/api/watch/${id}`, { credentials: 'same-origin' });
                const body = r.ok ? await r.json() : null;
                if (!body?.known) return null;
                if (sent === null) sent = body.done ? null : body.position;
                return body;
            } catch {
                return null;
            }
        },
        stop() {
            if (stopped) return;
            stopped = true;
            save();
            for (const [on, name, fn] of events) on.removeEventListener(name, fn);
            Promise.resolve(_sending.get(id)).then(() => refreshContinueRow());
        },
    };
}

// ─── Progress on the tiles ──────────────────────────────────────────

export function watchedBarHtml(file) {
    const part = Number(file.watched) || 0;
    if (!part) return '';
    return `<span class="watch-bar"><i style="width:${Math.max(3, Math.round(part * 100))}%"></i></span>`;
}

function _paintTile(file) {
    for (const tile of document.querySelectorAll(`#media-grid .media-item[data-id="${Number(file.id)}"]`)) {
        if (tile.classList.contains('is-peer-tile')) continue;
        const thumb = tile.querySelector('.tile-thumb');
        thumb?.querySelector('.watch-bar')?.remove();
        thumb?.insertAdjacentHTML('beforeend', watchedBarHtml(file));
    }
    // The grid may draw this tile again from its own copy of the file.
    for (const f of _galleryFiles()) if (f.id === file.id && !isPeerRow(f)) f.watched = file.watched;
}

// ─── Continue watching ──────────────────────────────────────────────

let _galleryFiles = () => [];
let _open = null;
let _files = [];
let _wanted = false;
let _seq = 0;

/** `open(files, index)` shows the viewer; `galleryFiles()` is the grid's list. */
export function setupContinueRow({ open, galleryFiles }) {
    _open = open;
    _galleryFiles = galleryFiles;
    const row = document.getElementById('continue-row');
    row?.addEventListener('click', (e) => {
        const card = e.target.closest('[data-watch]');
        const file = card && _files.find((f) => f.id === Number(card.dataset.watch));
        if (!file) return;
        if (e.target.closest('[data-watch-remove]')) _remove(file);
        else _open?.(_files.slice(), _files.indexOf(file));
    });
    onLanguageChange(() => _render());
    document.addEventListener('visibilitychange', () => {
        if (document.visibilityState === 'visible') refreshContinueRow();
    });
}

/** Show the row with this view of the library, or hide it. */
export function showContinueRow(wanted) {
    _wanted = wanted && state.role === 'admin' && resumeAllowed();
    if (_wanted) refreshContinueRow();
    else _render();
}

export async function refreshContinueRow() {
    if (!_wanted) return;
    const seq = ++_seq;
    try {
        const res = await api.get('/api/watch?limit=20');
        if (seq !== _seq) return;
        _files = res?.files || [];
    } catch {
        return;
    }
    _render();
}

async function _remove(file) {
    _seq++;
    _files = _files.filter((f) => f !== file);
    _render();
    try {
        await api.delete(`/api/watch/${file.id}`);
    } catch {
        showToast(i18nT('watch.remove_failed', 'Could not remove it. Try again.'), 'error');
        refreshContinueRow();
    }
}

function _left(seconds) {
    const min = Math.max(1, Math.round((Number(seconds) || 0) / 60));
    return min < 60
        ? i18nTf('watch.left_min', { n: min }, `${min} min left`)
        : i18nTf('watch.left_hour', { h: Math.floor(min / 60), m: min % 60 }, `${Math.floor(min / 60)} h ${min % 60} min left`);
}

function _render() {
    const row = document.getElementById('continue-row');
    if (!row) return;
    const show = _wanted && _files.length > 0;
    row.classList.toggle('hidden', !show);
    if (!show) {
        row.innerHTML = '';
        return;
    }
    const at = row.querySelector('.continue-list')?.scrollLeft || 0;
    const remove = escapeHtml(i18nT('watch.remove', 'Remove from Continue watching'));
    row.innerHTML = `<h4 class="continue-title">${escapeHtml(i18nT('watch.title', 'Continue watching'))}</h4>
        <div class="continue-list">${_files
            .map((f) => {
                const thumb = getThumbUrl(f, 320);
                const name = f.name || '';
                const left = _left(f.watchLeft);
                return `<div class="continue-card" data-watch="${Number(f.id)}">
                <button type="button" class="continue-open" title="${escapeHtml(name)}" aria-label="${escapeHtml(`${name}, ${left}`)}">
                    <span class="continue-thumb">${
                        f.type === 'audio'
                            ? '<i class="ri-music-2-line" aria-hidden="true"></i>'
                            : thumb
                              ? `<img loading="lazy" decoding="async" alt="" src="${escapeHtml(thumb)}">`
                              : ''
                    }${watchedBarHtml(f)}</span>
                    <span class="continue-name">${escapeHtml((f.caption || '').replace(/\s+/g, ' ').trim().slice(0, 120) || name)}</span>
                    <span class="continue-left">${escapeHtml(left)}</span>
                </button>
                <button type="button" class="continue-remove" data-watch-remove title="${remove}" aria-label="${remove}"><i class="ri-close-line" aria-hidden="true"></i></button>
            </div>`;
            })
            .join('')}</div>`;
    const list = row.querySelector('.continue-list');
    list.scrollLeft = at;
    for (const img of list.querySelectorAll('img')) img.addEventListener('error', () => img.remove(), { once: true });
}
