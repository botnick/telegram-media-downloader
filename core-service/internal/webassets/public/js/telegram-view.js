// A chat's media as it is on Telegram (#/telegram/<chat>): look through it,
// tick what to download, and see what the library already has. Pages come
// from GET /api/telegram/<id>/media as they scroll into view; nothing is
// stored until something is downloaded.

import { api } from './api.js';
import { ws } from './ws.js';
import { escapeHtml, formatBytes, formatCount, formatDuration, showToast } from './utils.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';
import { isUnresolvedName } from './store.js';
import { openSheet } from './sheet.js';

const HIDE_KEY = 'tgdl-telegram-hide-have';
const BATCH = 100; // messages in one download request
const BEST_PAGES = 17; // pages compared for the most liked: about 1,000 posts
const BEST_TICK = 50;
const AUTO_PAGES = 5; // pages loaded in a row while everything on them is hidden
const KINDS = [
    ['visual', 'Photos and videos'],
    ['photos', 'Photos'],
    ['videos', 'Videos'],
    ['files', 'Files'],
    ['music', 'Music'],
    ['voice', 'Voice messages'],
    ['gifs', 'GIFs'],
];
const ICONS = { photos: 'ri-image-line', videos: 'ri-film-line', gifs: 'ri-film-line', audio: 'ri-music-2-line', voice: 'ri-mic-line', stickers: 'ri-emotion-line', files: 'ri-file-line' };
const VIEWER_TYPES = { photo: 'images', video: 'videos', gif: 'gifs', sticker: 'stickers', audio: 'audio' };
const num = (n) => Number(n || 0).toLocaleString();

let cur = null; // { groupId, kind, q, until, items, byId, picked, next, done, total, loading, error, turn, anchor }
let hideHave = false;
let wired = false;
let watcher = null;
let sending = false;

function root() {
    return document.getElementById('page-telegram');
}
const part = (name) => root()?.querySelector(`[data-tv="${name}"]`);
const isOpen = () => !!cur && !!root() && !root().classList.contains('hidden');
const asList = () => cur.kind === 'files' || cur.kind === 'music' || cur.kind === 'voice';
const hasIt = (item) => item.have === 'here' || item.have === 'elsewhere';
const canPlay = (item) => !!item.play && !hasIt(item);
const canPick = (item) => !hasIt(item) && item.have !== 'queued';
function visible() {
    const items = hideHave ? cur.items.filter((i) => !hasIt(i)) : cur.items;
    return cur.best ? [...items].sort((a, b) => (b.reactions || 0) - (a.reactions || 0) || (b.views || 0) - (a.views || 0) || b.messageId - a.messageId) : items;
}
const likedText = (item) =>
    [
        item.reactions ? i18nTf('viewer.reactions', { n: formatCount(item.reactions) }, `${formatCount(item.reactions)} reactions`) : '',
        item.views ? i18nTf('viewer.views', { n: formatCount(item.views) }, `${formatCount(item.views)} views`) : '',
    ].filter(Boolean);

const pictureUrl = (item, large = false) =>
    `/api/telegram/${encodeURIComponent(cur.groupId)}/picture/${item.messageId}?${large ? 'large=1&' : ''}v=${encodeURIComponent(item.picture)}`;

function dayKey(item) {
    if (cur.best) return 'best';
    const d = new Date(item.date * 1000);
    return `${d.getFullYear()}-${d.getMonth() + 1}-${d.getDate()}`;
}
const dayLabel = (item) => new Date(item.date * 1000).toLocaleDateString(undefined, { day: 'numeric', month: 'long', year: 'numeric' });

function haveLabel(item) {
    switch (item.have) {
        case 'here':
            return i18nT('tgview.have.here', 'You have it');
        case 'elsewhere':
            return item.file?.group
                ? i18nTf('tgview.have.elsewhere', { chat: item.file.group }, `You have it, from ${item.file.group}`)
                : i18nT('tgview.have.here', 'You have it');
        case 'missing':
            return i18nT('tgview.have.missing', 'Downloaded before, the file is gone');
        case 'queued':
            return i18nT('tgview.have.queued', 'In the queue');
    }
    return '';
}
const HAVE_ICONS = { here: 'ri-check-double-line', elsewhere: 'ri-check-double-line', missing: 'ri-error-warning-line', queued: 'ri-time-line' };

const playLabel = () => i18nT('tgview.play', 'Play from Telegram');

function facts(item) {
    const bits = [];
    if (item.durationMs) bits.push(formatDuration(Math.round(item.durationMs / 1000)));
    if (item.size) bits.push(formatBytes(item.size));
    return bits.join(' · ');
}

function tileHtml(item) {
    const picked = cur.picked.has(item.messageId);
    const have = haveLabel(item);
    const list = asList();
    const label = [list ? item.name : '', item.caption, facts(item), new Date(item.date * 1000).toLocaleString(), have].filter(Boolean).join(', ');
    const pics = `${item.blur ? `<img class="tv-blur" src="data:image/jpeg;base64,${item.blur}" alt="">` : ''}${
        item.picture ? `<img class="tv-img" src="${escapeHtml(pictureUrl(item))}" alt="" loading="lazy" decoding="async">` : ''
    }`;
    const role = canPick(item) ? `role="checkbox" aria-checked="${picked}"` : '';
    const mark = item.have
        ? `<span class="tv-have" data-have="${item.have}" title="${escapeHtml(have)}"><i class="${HAVE_ICONS[item.have]}" aria-hidden="true"></i>${list ? escapeHtml(have) : ''}</span>`
        : '';
    const tick = canPick(item) ? '<span class="tv-tick" aria-hidden="true"><i class="ri-check-line"></i></span>' : '';
    const icon = ICONS[item.type] || ICONS.files;
    if (list) {
        return `<div class="tv-row${hasIt(item) ? ' is-have' : ''}" data-tile="${item.messageId}">
            <button type="button" class="tv-pick" data-pick ${role} aria-label="${escapeHtml(label)}">
                <span class="tv-icon"><i class="${icon}" aria-hidden="true"></i>${pics}</span>
                <span class="tv-lines"><span class="tv-name">${escapeHtml(item.type === 'voice' && item.caption ? item.caption : item.name)}</span>
                <span class="tv-sub">${escapeHtml([facts(item), ...(cur.best ? likedText(item) : [])].filter(Boolean).join(' · '))}</span>${mark}</span>
                ${tick}
            </button>
            ${canPlay(item) ? `<button type="button" class="tv-hear" data-look title="${escapeHtml(playLabel())}" aria-label="${escapeHtml(playLabel())}"><i class="ri-play-fill" aria-hidden="true"></i></button>` : ''}
        </div>`;
    }
    const time = item.durationMs ? formatDuration(Math.round(item.durationMs / 1000)) : '';
    const look = canPlay(item) ? playLabel() : i18nT('tgview.look', 'Look closer');
    const likes = cur.best && item.reactions ? `<span class="tv-likes"><i class="ri-heart-3-fill" aria-hidden="true"></i>${escapeHtml(formatCount(item.reactions))}</span>` : '';
    return `<div class="tv-tile${hasIt(item) ? ' is-have' : ''}" data-tile="${item.messageId}">
        <button type="button" class="tv-pick" data-pick ${role} aria-label="${escapeHtml(label)}">
            <i class="${icon}" aria-hidden="true"></i>${pics}
            ${time ? `<span class="tv-time">${escapeHtml(time)}</span>` : ''}
            ${likes}${mark}${tick}
        </button>
        <button type="button" class="tv-look" data-look title="${escapeHtml(look)}" aria-label="${escapeHtml(look)}"><i class="${canPlay(item) ? 'ri-play-fill' : 'ri-zoom-in-line'}" aria-hidden="true"></i></button>
    </div>`;
}

const bestOnes = (items) => items.filter(canPick).slice(0, BEST_TICK);

function dayTickHtml(items) {
    const open = cur.best ? bestOnes(items) : items.filter(canPick);
    if (!open.length) return '';
    if (cur.best) return `<button type="button" class="tv-day-tick" data-day-tick>${escapeHtml(i18nTf('tgview.tick_best', { n: num(open.length) }, `Tick the first ${num(open.length)}`))}</button>`;
    const all = open.every((i) => cur.picked.has(i.messageId));
    return `<button type="button" class="tv-day-tick" data-day-tick>${escapeHtml(all ? i18nT('tgview.untick_day', 'Untick this day') : i18nT('tgview.tick_day', 'Tick this day'))}</button>`;
}

function dayHtml(key, items) {
    return `<section class="tv-day" data-day="${key}">
        <h3 class="tv-day-head"><span>${escapeHtml(cur.best ? i18nTf('tgview.best_of', { n: num(cur.items.length) }, `Most liked of the newest ${num(cur.items.length)}`) : dayLabel(items[0]))}</span>${dayTickHtml(items)}</h3>
        <div class="${asList() ? 'tv-list' : 'tv-grid'}">${items.map(tileHtml).join('')}</div>
    </section>`;
}

function byDay(items) {
    const days = new Map();
    for (const item of items) {
        const key = dayKey(item);
        if (!days.has(key)) days.set(key, []);
        days.get(key).push(item);
    }
    return days;
}
const itemsOfDay = (key) => visible().filter((i) => dayKey(i) === key);

/** Add newly loaded items below, joining the day already at the bottom. */
function appendItems(items) {
    const box = part('days');
    if (!box) return;
    for (const [key, list] of byDay(items)) {
        const last = box.lastElementChild;
        if (last?.dataset.day === key) {
            last.lastElementChild.insertAdjacentHTML('beforeend', list.map(tileHtml).join(''));
            refreshDay(key);
        } else {
            box.insertAdjacentHTML('beforeend', dayHtml(key, list));
        }
    }
}

function refreshDay(key) {
    const head = root()?.querySelector(`[data-day="${key}"] .tv-day-head`);
    if (!head) return;
    head.querySelector('[data-day-tick]')?.remove();
    head.insertAdjacentHTML('beforeend', dayTickHtml(itemsOfDay(key)));
}

function repaint(item) {
    const el = root()?.querySelector(`[data-tile="${item.messageId}"]`);
    if (el) el.outerHTML = tileHtml(item);
}

function renderShell() {
    const el = root();
    el.className = 'cv-page tv-page';
    el.innerHTML = `
        <div class="cv-toolbar tv-toolbar">
            <form class="cv-search" data-tv="search" role="search">
                <i class="ri-search-line" aria-hidden="true"></i>
                <input type="search" name="q" enterkeyhint="search" autocomplete="off" maxlength="200" value="${escapeHtml(cur.q)}" placeholder="${escapeHtml(i18nT('tgview.search', 'Search captions and file names'))}" aria-label="${escapeHtml(i18nT('tgview.search', 'Search captions and file names'))}">
                <button type="button" class="cv-icon-btn${cur.q || cur.until ? '' : ' hidden'}" data-tv="clear" title="${escapeHtml(i18nT('tgview.clear', 'Back to the newest'))}" aria-label="${escapeHtml(i18nT('tgview.clear', 'Back to the newest'))}"><i class="ri-close-line" aria-hidden="true"></i></button>
                <label class="cv-icon-btn cv-date" title="${escapeHtml(i18nT('messages.jump.date', 'Jump to date'))}">
                    <i class="ri-calendar-event-line" aria-hidden="true"></i>
                    <input type="date" data-tv="date" value="${escapeHtml(cur.date)}" aria-label="${escapeHtml(i18nT('messages.jump.date', 'Jump to date'))}">
                </label>
            </form>
        </div>
        <div class="tv-filters">
            <div class="tv-kinds" role="radiogroup" aria-label="${escapeHtml(i18nT('tgview.kinds', 'Show'))}">
                ${KINDS.map(([k, name]) => `<button type="button" role="radio" aria-checked="${cur.kind === k}" data-kind="${k}">${escapeHtml(i18nT(`tgview.kind.${k}`, name))}</button>`).join('')}
            </div>
        </div>
        <div class="tv-line">
            <p class="tv-status" data-tv="status" aria-live="polite"></p>
            <div class="tv-options">
                <button type="button" class="tv-hide" data-tv="best" aria-pressed="${!!cur.best}"><i class="${cur.best ? 'ri-heart-3-fill' : 'ri-heart-3-line'}" aria-hidden="true"></i><span>${escapeHtml(i18nT('tgview.best', 'Most liked first'))}</span></button>
                <button type="button" class="tv-hide" data-tv="hide" aria-pressed="${hideHave}"><i class="${hideHave ? 'ri-checkbox-line' : 'ri-checkbox-blank-line'}" aria-hidden="true"></i><span>${escapeHtml(i18nT('tgview.hide', 'Hide what I have'))}</span></button>
            </div>
        </div>
        <div data-tv="days"></div>
        <div class="tv-end" data-tv="end"></div>
        <div class="tv-bar hidden" data-tv="bar"></div>`;
    watcher?.disconnect();
    watcher = new IntersectionObserver((seen) => seen.some((e) => e.isIntersecting) && isOpen() && !cur.error && !cur.best && loadMore(), {
        root: document.getElementById('content-area'),
        rootMargin: '900px',
    });
    watcher.observe(part('end'));
}

function renderStatus() {
    const status = part('status');
    const end = part('end');
    if (!status || !end) return;
    const shown = visible();
    status.textContent = cur.total
        ? i18nTf('tgview.status', { n: num(cur.total), have: num(cur.items.filter(hasIt).length), seen: num(cur.items.length) }, `${num(cur.total)} on Telegram · you have ${num(cur.items.filter(hasIt).length)} of the ${num(cur.items.length)} looked at`)
        : '';
    if (cur.error) {
        end.innerHTML = `<p>${escapeHtml(cur.error)}</p><button type="button" class="cv-btn" data-tv-more>${escapeHtml(i18nT('tgview.retry', 'Try again'))}</button>`;
    } else if (cur.loading) {
        end.innerHTML = `<p class="tv-loading"><i class="ri-loader-4-line" aria-hidden="true"></i>${escapeHtml(i18nT('tgview.loading', 'Reading from Telegram…'))}${cur.best && cur.items.length ? ` ${num(cur.items.length)}` : ''}</p>`;
    } else if (!cur.done) {
        end.innerHTML = `<button type="button" class="cv-btn" data-tv-more>${escapeHtml(cur.best ? i18nT('tgview.further', 'Look further back') : i18nT('tgview.more', 'Load more'))}</button>`;
    } else if (!shown.length) {
        end.innerHTML = `<p>${escapeHtml(
            cur.items.length ? i18nT('tgview.all_have', 'You already have everything here.') : i18nT('tgview.empty', 'Nothing here on Telegram.'),
        )}</p>`;
    } else {
        end.innerHTML = `<p>${escapeHtml(i18nT('tgview.end', 'That is everything.'))}</p>`;
    }
}

function renderBar() {
    const bar = part('bar');
    if (!bar) return;
    const n = cur.picked.size;
    const open = visible().filter(canPick);
    bar.classList.toggle('hidden', !n && !open.length);
    const size = [...cur.picked.values()].reduce((sum, i) => sum + (i.size || 0), 0);
    const all = open.length > 0 && open.every((i) => cur.picked.has(i.messageId));
    bar.innerHTML = `
        <span class="tv-count">${escapeHtml(n ? i18nTf('tgview.picked', { n: num(n), size: formatBytes(size) }, `${num(n)} ticked · ${formatBytes(size)}`) : i18nT('tgview.hint', 'Tap what you want'))}</span>
        ${all || !open.length ? '' : `<button type="button" class="cv-btn" data-tv-all>${escapeHtml(i18nTf('tgview.tick_all', { n: num(open.length) }, `Tick all ${num(open.length)} new`))}</button>`}
        ${n ? `<button type="button" class="cv-btn" data-tv-none>${escapeHtml(i18nT('tgview.untick_all', 'Untick all'))}</button>` : ''}
        <button type="button" class="tv-go" data-tv-go ${n && !sending ? '' : 'disabled'}><i class="ri-download-2-line" aria-hidden="true"></i><span>${escapeHtml(sending ? i18nT('tgview.sending', 'Adding…') : i18nT('tgview.download', 'Download'))}</span></button>`;
}

function renderAll() {
    const box = part('days');
    if (!box) return;
    box.innerHTML = [...byDay(visible())].map(([key, items]) => dayHtml(key, items)).join('');
    renderStatus();
    renderBar();
}

function setPicked(items, on) {
    const days = new Set();
    for (const item of items) {
        if (!canPick(item) || cur.picked.has(item.messageId) === on) continue;
        if (on) cur.picked.set(item.messageId, item);
        else cur.picked.delete(item.messageId);
        root()?.querySelector(`[data-tile="${item.messageId}"] [data-pick]`)?.setAttribute('aria-checked', String(on));
        days.add(dayKey(item));
    }
    days.forEach(refreshDay);
    renderBar();
}

function start(changes = {}) {
    Object.assign(cur, changes, { items: [], byId: new Map(), picked: new Map(), next: 0, done: false, total: 0, loading: false, error: '', turn: cur.turn + 1, anchor: 0 });
    renderShell();
    renderAll();
    loadMore();
}

async function loadMore() {
    if (!cur || cur.loading || cur.done) return;
    const mine = cur;
    const turn = mine.turn;
    const stale = () => cur !== mine || mine.turn !== turn;
    mine.loading = true;
    mine.error = '';
    renderStatus();
    try {
        for (let i = 0; i < (mine.best ? BEST_PAGES : AUTO_PAGES) && !mine.done; i++) {
            const params = new URLSearchParams({ kind: mine.kind });
            if (mine.next) params.set('before', mine.next);
            if (mine.until) params.set('until', mine.until);
            if (mine.q) params.set('q', mine.q);
            const page = await api.get(`/api/telegram/${encodeURIComponent(mine.groupId)}/media?${params}`);
            if (stale()) return;
            const fresh = (page.items || []).filter((x) => !mine.byId.has(x.messageId));
            for (const item of fresh) mine.byId.set(item.messageId, item);
            mine.items.push(...fresh);
            mine.next = page.next || mine.next;
            mine.done = !!page.done;
            mine.total = page.total || mine.total;
            mine.fileGroup = page.groupId;
            if (page.name && !isUnresolvedName(page.name, mine.groupId)) mine.onName?.(page.name);
            if (mine.best) {
                renderStatus(); // shown when all of them can be compared
                continue;
            }
            const shown = fresh.filter((x) => !hideHave || !hasIt(x));
            appendItems(shown);
            renderStatus();
            renderBar();
            if (shown.length) break;
        }
    } catch (e) {
        if (stale()) return;
        const wait = Number(e?.data?.wait || 0);
        mine.error = wait
            ? i18nTf('tgview.flood', { n: num(wait) }, `Telegram asks to wait ${num(wait)} seconds.`)
            : e?.data?.code === 'SLOW'
              ? i18nT('tgview.slow', 'Telegram did not answer in time. Try again in a minute.')
              : e?.data?.code === 'UNREADABLE' || !e?.data?.error
                ? i18nT('tgview.failed', 'Could not read this chat on Telegram. Check that a connected account can open it.')
                : e.data.error;
    } finally {
        if (!stale()) {
            mine.loading = false;
            if (mine.best && isOpen()) renderAll();
            else renderStatus();
            // Tall screens: the end can still be in view after a page.
            const end = part('end');
            if (!mine.error && !mine.done && !mine.best && end && isOpen()) {
                watcher?.unobserve(end);
                watcher?.observe(end);
            }
        }
    }
}

async function download() {
    if (sending || !cur?.picked.size) return;
    const mine = cur;
    const all = [...mine.picked.values()];
    let queued = 0;
    let gone = 0;
    let present = 0;
    sending = true;
    renderBar();
    try {
        for (let i = 0; i < all.length; i += BATCH) {
            const batch = all.slice(i, i + BATCH);
            const r = await api.post(`/api/telegram/${encodeURIComponent(mine.groupId)}/download`, { messageIds: batch.map((x) => x.messageId) }, { timeoutMs: 150000 });
            const inQueue = new Set(r.queued || []);
            const missing = new Set(r.gone || []);
            for (const item of batch) {
                mine.picked.delete(item.messageId);
                // A small file can finish before this answer arrives.
                if (inQueue.has(item.messageId) && item.have !== 'here') item.have = 'queued';
                if (missing.has(item.messageId)) mine.items = mine.items.filter((x) => x !== item);
            }
            queued += inQueue.size;
            gone += missing.size;
            present += (r.present || []).length;
            if (cur === mine && isOpen()) renderBar();
        }
        const text = [
            queued ? i18nTf('tgview.queued', { n: num(queued) }, `${num(queued)} added to the queue`) : '',
            present ? i18nTf('tgview.present', { n: num(present) }, `${num(present)} already here`) : '',
            gone ? i18nTf('tgview.gone', { n: num(gone) }, `${num(gone)} no longer on Telegram`) : '',
        ].filter(Boolean);
        showToast(text.join(' · '), queued ? 'success' : 'info');
    } catch (e) {
        showToast(e?.data?.error || e?.message || i18nT('media_actions.failed', 'Could not queue the download'), 'error');
    } finally {
        sending = false;
        if (cur === mine && isOpen()) renderAll();
    }
}

async function openLibrary(item) {
    // Files that finished while the page was open have no library entry yet.
    const bare = cur.items.filter((i) => hasIt(i) && !i.file).slice(0, BATCH - 1);
    if (!item.file) {
        try {
            const ids = [...new Set([item, ...bare].map((i) => i.messageId))];
            const r = await api.post(`/api/telegram/${encodeURIComponent(cur.groupId)}/have`, { messageIds: ids });
            for (const i of [item, ...bare]) i.file = r.files?.[i.messageId] || null;
        } catch (e) {
            showToast(e?.data?.error || e.message, 'error');
            return;
        }
    }
    const files = cur.items
        .filter((x) => hasIt(x) && x.file?.path)
        .map((x) => ({ id: x.file.id, name: x.file.name, fullPath: x.file.path, type: VIEWER_TYPES[x.file.type] || 'documents', size: x.file.size, sizeFormatted: formatBytes(x.file.size), modified: x.date * 1000, peer_id: 'self', messageId: x.messageId, groupId: cur.groupId, telegramLink: x.link || '', messageLink: 'linked' }));
    const index = files.findIndex((f) => f.id === item.file?.id);
    if (index < 0) return;
    (await import('./viewer.js')).openMediaViewerList(files, index);
}

/** Why a file did not play: what the server says, or the format. */
async function playError(url) {
    try {
        const r = await fetch(url, { headers: { Range: 'bytes=0-0' } });
        if (!r.ok) {
            const said = await r.json().catch(() => ({}));
            return said.wait
                ? i18nTf('tgview.flood', { n: num(said.wait) }, `Telegram asks to wait ${num(said.wait)} seconds.`)
                : r.status === 404
                  ? i18nT('tgview.play_gone', 'This post is no longer on Telegram.')
                  : i18nT('tgview.slow', 'Telegram did not answer in time. Try again in a minute.');
        }
        await r.body?.cancel();
    } catch {
        return i18nT('tgview.slow', 'Telegram did not answer in time. Try again in a minute.');
    }
    return i18nT('tgview.play_format', 'This browser cannot play this format. Download it to open it in another app.');
}

/**
 * One item large, with its text and details; arrows go to the next. Videos
 * and recordings play straight from Telegram, `play` starts at once.
 */
function look(item, play = false) {
    const box = document.createElement('div');
    box.className = 'tv-large';
    box.innerHTML = `
        <div class="tv-stage"></div>
        <div class="tv-info" aria-live="polite"></div>
        <div class="tv-large-row">
            <button type="button" class="cv-icon-btn" data-step="-1" title="${escapeHtml(i18nT('tgview.newer', 'Newer'))}" aria-label="${escapeHtml(i18nT('tgview.newer', 'Newer'))}"><i class="ri-arrow-left-s-line" aria-hidden="true"></i></button>
            <button type="button" class="tv-choose"></button>
            <button type="button" class="cv-icon-btn" data-step="1" title="${escapeHtml(i18nT('tgview.older', 'Older'))}" aria-label="${escapeHtml(i18nT('tgview.older', 'Older'))}"><i class="ri-arrow-right-s-line" aria-hidden="true"></i></button>
        </div>`;
    const [stage, info] = box.children;
    const choose = box.querySelector('.tv-choose');
    const paintChoice = () => {
        const on = cur.picked.has(item.messageId);
        choose.disabled = item.have === 'queued';
        choose.setAttribute('aria-pressed', String(on));
        choose.innerHTML = hasIt(item)
            ? `<i class="ri-folder-open-line" aria-hidden="true"></i><span>${escapeHtml(i18nT('tgview.open', 'Open my copy'))}</span>`
            : item.have === 'queued'
              ? `<i class="ri-time-line" aria-hidden="true"></i><span>${escapeHtml(haveLabel(item))}</span>`
              : `<i class="${on ? 'ri-checkbox-line' : 'ri-checkbox-blank-line'}" aria-hidden="true"></i><span>${escapeHtml(on ? i18nT('tgview.ticked', 'Ticked') : i18nT('tgview.tick', 'Tick to download'))}</span>`;
    };
    let playing = null;
    const quiet = () => {
        if (!playing) return;
        // Without an address the browser stops asking for more of the file.
        playing.pause();
        playing.removeAttribute('src');
        playing.load();
        playing.remove();
        playing = null;
    };
    const start = () => {
        quiet();
        stage.querySelector('.tv-start')?.remove();
        stage.querySelector('.tv-problem')?.remove();
        document.getElementById('modal-audio')?.pause();
        const sound = item.type === 'audio' || item.type === 'voice';
        const el = document.createElement(sound ? 'audio' : 'video');
        const url = `/api/telegram/${encodeURIComponent(cur.groupId)}/play/${item.messageId}`;
        Object.assign(el, { controls: true, playsInline: true, preload: 'auto', loop: item.type === 'gifs', src: url });
        el.setAttribute('aria-label', item.name);
        el.addEventListener('error', async () => {
            if (playing !== el) return;
            const why = await playError(url);
            if (playing !== el) return;
            quiet();
            stage.insertAdjacentHTML('beforeend', `<div class="tv-problem" role="alert"><p>${escapeHtml(why)}</p><button type="button" class="cv-btn" data-again>${escapeHtml(i18nT('tgview.retry', 'Try again'))}</button></div>`);
        });
        playing = el;
        stage.append(el);
        el.play().catch(() => {}); // the browser wants a tap first
    };
    stage.addEventListener('click', (e) => e.target.closest('.tv-start, [data-again]') && start());
    const show = () => {
        quiet();
        stage.innerHTML = item.picture || item.blur ? '<img class="tv-blur" alt=""><img class="tv-img" alt="">' : `<i class="${ICONS[item.type] || ICONS.files}" aria-hidden="true"></i>`;
        if (item.blur) stage.querySelector('.tv-blur').src = `data:image/jpeg;base64,${item.blur}`;
        else stage.querySelector('.tv-blur')?.remove();
        if (item.picture) stage.querySelector('.tv-img').src = pictureUrl(item, true);
        else stage.querySelector('.tv-img')?.remove();
        if (canPlay(item)) stage.insertAdjacentHTML('beforeend', `<button type="button" class="tv-start" title="${escapeHtml(playLabel())}" aria-label="${escapeHtml(playLabel())}"><i class="ri-play-fill" aria-hidden="true"></i></button>`);
        const size = item.width && item.height ? `${item.width}×${item.height}` : '';
        info.innerHTML = `<b>${escapeHtml([size, facts(item), ...likedText(item)].filter(Boolean).join(' · '))}</b>
            <span>${escapeHtml(new Date(item.date * 1000).toLocaleString())}${item.link ? ` · <a href="${escapeHtml(item.link)}" target="_blank" rel="noopener noreferrer">${escapeHtml(i18nT('tgview.open_telegram', 'Open in Telegram'))}</a>` : ''}</span>
            ${item.have && item.have !== 'queued' ? `<span>${escapeHtml(haveLabel(item))}</span>` : ''}
            ${item.caption ? `<p dir="auto">${escapeHtml(item.caption)}</p>` : ''}`;
        paintChoice();
    };
    const step = (by) => {
        const list = visible();
        const next = list[list.indexOf(item) + by];
        if (!cur.best && list.length - list.indexOf(item) < 12) loadMore();
        if (!next) return;
        item = next;
        show();
    };
    box.addEventListener('error', (e) => e.target.tagName === 'IMG' && e.target.remove(), true);
    box.querySelectorAll('[data-step]').forEach((b) => b.addEventListener('click', () => step(Number(b.dataset.step))));
    const onKey = (e) => {
        const by = { ArrowLeft: -1, ArrowRight: 1 }[e.key];
        if (!by || e.target === playing) return; // there they move in the video
        e.preventDefault();
        step(by);
    };
    document.addEventListener('keydown', onKey);
    const sheet = openSheet({ title: i18nT('tgview.title', 'On Telegram'), content: box, size: 'lg', onClose: () => {
            document.removeEventListener('keydown', onKey);
            quiet();
        } });
    choose.addEventListener('click', () => {
        if (hasIt(item)) {
            sheet.close();
            openLibrary(item);
            return;
        }
        setPicked([item], !cur.picked.has(item.messageId));
        paintChoice();
    });
    show();
    if (play && canPlay(item)) start();
}

function onClick(e) {
    if (!cur) return;
    const t = e.target;
    const date = t.closest('.cv-date');
    if (date && !t.matches('input')) {
        try {
            date.querySelector('input').showPicker();
        } catch {
            /* the label still focuses the input */
        }
        return;
    }
    const b = t.closest('button');
    if (!b) return;
    if (b.dataset.kind) return void (b.dataset.kind !== cur.kind && start({ kind: b.dataset.kind }));
    if (b.dataset.tv === 'clear') return void start({ q: '', until: 0, date: '' });
    if (b.dataset.tv === 'best') {
        // Pages on their way belong to the other order.
        Object.assign(cur, { best: !cur.best, loading: false, error: '', turn: cur.turn + 1 });
        renderShell();
        renderAll();
        if (!cur.best || cur.items.length < BEST_PAGES * 60) loadMore();
        return;
    }
    if (b.dataset.tv === 'hide') {
        hideHave = !hideHave;
        try {
            localStorage.setItem(HIDE_KEY, hideHave ? '1' : '');
        } catch {}
        b.setAttribute('aria-pressed', String(hideHave));
        b.firstElementChild.className = hideHave ? 'ri-checkbox-line' : 'ri-checkbox-blank-line';
        return void renderAll();
    }
    if (b.hasAttribute('data-tv-more')) return void loadMore();
    if (b.hasAttribute('data-tv-go')) return void download();
    if (b.hasAttribute('data-tv-all')) return void setPicked(visible(), true);
    if (b.hasAttribute('data-tv-none')) return void setPicked([...cur.picked.values()], false);
    if (b.hasAttribute('data-day-tick')) {
        const items = itemsOfDay(b.closest('[data-day]').dataset.day);
        if (cur.best) return void setPicked(bestOnes(items), true);
        return void setPicked(items, !items.filter(canPick).every((i) => cur.picked.has(i.messageId)));
    }
    const item = cur.byId.get(Number(b.closest('[data-tile]')?.dataset.tile));
    if (!item) return;
    if (b.hasAttribute('data-look')) return void look(item, true);
    if (hasIt(item)) return void openLibrary(item);
    if (!canPick(item)) return;
    const on = !cur.picked.has(item.messageId);
    // Shift: everything between the last one and this one.
    const list = visible();
    const from = e.shiftKey ? list.findIndex((i) => i.messageId === cur.anchor) : -1;
    const at = list.indexOf(item);
    setPicked(from < 0 ? [item] : list.slice(Math.min(from, at), Math.max(from, at) + 1), on);
    cur.anchor = item.messageId;
}

function wire() {
    wired = true;
    try {
        hideHave = localStorage.getItem(HIDE_KEY) === '1';
    } catch {}
    const el = root();
    el.addEventListener('click', onClick);
    el.addEventListener('submit', (e) => {
        e.preventDefault();
        const q = e.target.elements.q.value.trim();
        if (q !== cur.q) start({ q });
    });
    el.addEventListener('change', (e) => {
        if (e.target.dataset.tv !== 'date') return;
        const [y, m, d] = e.target.value.split('-').map(Number);
        // Up to the end of that day, in this browser's time zone.
        start(y ? { date: e.target.value, until: Math.floor(new Date(y, m - 1, d + 1).getTime() / 1000) } : { date: '', until: 0 });
    });
    // Without a picture the blur or the icon behind it shows.
    el.addEventListener('error', (e) => e.target.tagName === 'IMG' && e.target.remove(), true);
    ws.on('download_complete', (event) => {
        const m = event?.payload || event;
        const item = cur && String(m?.groupId) === cur.fileGroup ? cur.byId.get(Number(m.messageId)) : null;
        if (!item || item.have === 'here') return;
        item.have = 'here';
        item.file = null;
        cur.picked.delete(item.messageId);
        if (!isOpen()) return;
        repaint(item);
        refreshDay(dayKey(item));
        renderStatus();
        renderBar();
    });
    onLanguageChange(() => {
        if (!isOpen()) return;
        renderShell();
        renderAll();
    });
}

export function showTelegramView({ groupId, onName }) {
    if (!wired) wire();
    if (cur?.groupId === String(groupId) && cur.items.length) {
        // Back again: what was downloaded meanwhile shows.
        cur.onName = onName;
        renderAll();
        return;
    }
    cur = { groupId: String(groupId), fileGroup: '', onName, kind: 'visual', q: '', until: 0, date: '', turn: 0 };
    start();
}
