// The music player: one <audio> (#modal-audio, shown by the viewer too) with
// a queue. It goes on when the viewer closes or the page changes, in a bar
// under the page; the bar opens the full player with the queue. Buttons on
// the lock screen and on headphones work through the Media Session API.
//
// The viewer calls show() for an audio file; the Audio tab calls playAll().

import { api } from './api.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';
import { getMediaUrl, getThumbUrl, isPeerRow } from './media-url.js';
import { dismiss as dismissMini } from './mini-player.js';
import { openSheet } from './sheet.js';
import { state } from './store.js';
import { escapeHtml, formatDuration, showToast } from './utils.js';
import { followPlayback, resumeAllowed } from './watch.js';

const MODES_KEY = 'tgdl-player';
const QUEUE_MAX = 500;
const RATES = [1, 1.25, 1.5, 1.75, 2, 0.75];
const ASK = 40;

const audio = document.getElementById('modal-audio');
const bar = document.getElementById('audio-bar');

let queue = []; // files, in playing order
let plain = null; // the order before shuffling
let at = -1;
let watch = null;
let more = null; // address of the whole list the queue came from
let modes = { shuffle: false, repeat: 'off' };
let rate = 1;
let failures = 0;
let sleepAt = 0; // ms, or Infinity for the end of this track
let sleepTimer = 0;
let sheet = null;
let lyrics = null; // { id, lines: [{ at, text }] }
let hooks = {};
const facts = new Map(); // id → what the file says about itself
const asking = new Set();

try {
    const kept = JSON.parse(localStorage.getItem(MODES_KEY) || '{}');
    modes = { shuffle: kept.shuffle === true, repeat: ['all', 'one'].includes(kept.repeat) ? kept.repeat : 'off' };
} catch {}

const current = () => queue[at] || null;
const same = (a, b) => !!a && !!b && a.id === b.id && (a.peer_id || 'self') === (b.peer_id || 'self');
const isAudio = (f) => f?.type === 'audio' && f.storage !== 'offline' && !!f.fullPath;
const viewerOpen = () => !document.getElementById('media-modal').classList.contains('hidden');

function clean(name) {
    return String(name || '')
        .replace(/\.[a-z0-9]{2,5}$/i, '')
        .replace(/_/g, ' ');
}

export function trackTitle(file) {
    return facts.get(file?.id)?.title || clean(file?.name);
}

function trackArtist(file) {
    return facts.get(file?.id)?.artist || file?.groupName || state.currentGroup || '';
}

// ─── Queue ──────────────────────────────────────────────────────────

function setQueue(files, file) {
    plain = null;
    queue = files.filter(isAudio);
    at = queue.findIndex((f) => same(f, file));
    if (at < 0) {
        queue.unshift(file);
        at = 0;
    }
    if (modes.shuffle) shuffle();
}

function shuffle() {
    const now = current();
    plain = queue.slice();
    const rest = queue.filter((f) => f !== now);
    for (let i = rest.length - 1; i > 0; i--) {
        const j = Math.floor(Math.random() * (i + 1));
        [rest[i], rest[j]] = [rest[j], rest[i]];
    }
    queue = now ? [now, ...rest] : rest;
    at = now ? 0 : -1;
}

/** The viewer has only what the page loaded so far; get the rest of it. */
async function fillQueue() {
    const url = more;
    more = null;
    if (!url) return;
    try {
        const r = await api.get(url);
        const now = current();
        if (!now || !r.files?.some((f) => same(f, now))) return;
        const files = r.files.map((f) => (same(f, now) ? now : f));
        setQueue(files, now);
        paint();
    } catch {} // the part we have will do
}

async function learn(files) {
    const ids = files.filter((f) => f && !isPeerRow(f) && Number(f.id) > 0 && !facts.has(f.id) && !asking.has(f.id)).map((f) => f.id);
    for (let i = 0; i < ids.length; i += ASK) {
        const part = ids.slice(i, i + ASK);
        for (const id of part) asking.add(id);
        try {
            const r = await api.get(`/api/music?ids=${part.join(',')}`);
            for (const id of part) facts.set(id, r.files[id] || {});
        } catch {
        } finally {
            for (const id of part) asking.delete(id);
        }
        paint();
    }
}

// ─── Playing ────────────────────────────────────────────────────────

function load(file, play) {
    watch?.stop();
    lyrics = null;
    audio.src = getMediaUrl(file) + (file.startAt > 0 ? `#t=${file.startAt}` : '');
    audio.defaultPlaybackRate = rate;
    audio.playbackRate = rate;
    watch = followPlayback(audio, file);
    if (!(file.startAt > 0) && resumeAllowed()) resume(watch);
    if (play) audio.play().catch(() => {}); // the browser wants a tap first
    learn([file, queue[at + 1]]);
    paint();
    session();
}

// Long recordings go on where they were left; songs are never kept.
async function resume(mine) {
    const known = await mine.place();
    if (!known || known.done || watch !== mine) return;
    const seek = () => {
        if (watch === mine && audio.currentTime < 5) audio.currentTime = known.position;
    };
    if (audio.readyState >= 1) seek();
    else audio.addEventListener('loadedmetadata', seek, { once: true });
}

function go(index, play = true) {
    if (!queue[index]) return;
    at = index;
    load(queue[at], play);
    if (viewerOpen()) hooks.follow?.(queue[at]);
}

function step(dir, byHand = true) {
    if (!current()) return;
    if (dir < 0 && audio.currentTime > 4) {
        audio.currentTime = 0;
        return;
    }
    let next = at + dir;
    if (next >= queue.length || next < 0) {
        if (!byHand && modes.repeat !== 'all') return;
        next = (next + queue.length) % queue.length;
    }
    if (next === at) {
        audio.currentTime = 0;
        audio.play().catch(() => {});
    } else go(next);
}

/** The viewer shows this file: play goes on, or waits for the button. */
export function show(file, files) {
    if (same(current(), file) && audio.src) {
        if (file.startAt > 0) audio.currentTime = file.startAt;
        paint();
        return;
    }
    const goOn = !!current() && !audio.paused;
    more = hooks.listUrl?.(QUEUE_MAX) || null;
    failures = 0;
    setQueue(files, file);
    load(file, goOn);
}

/** The viewer closed or moved on; `heard` when it showed the player. */
export function left(heard) {
    if (heard && current() && audio.paused) stop();
    paint();
}

export async function playAll() {
    const url = hooks.listUrl?.(QUEUE_MAX);
    if (!url) return;
    let files;
    try {
        files = (await api.get(url)).files.filter(isAudio);
    } catch (e) {
        showToast(e?.data?.error || e.message, 'error');
        return;
    }
    if (!files.length) {
        showToast(i18nT('player.nothing', 'There is no audio here.'), 'info');
        return;
    }
    more = null;
    failures = 0;
    const first = modes.shuffle ? files[Math.floor(Math.random() * files.length)] : files[0];
    setQueue(files, first);
    load(first, true);
}

export function stop() {
    watch?.stop();
    watch = null;
    queue = [];
    plain = more = lyrics = null;
    at = -1;
    setSleep(0);
    audio.pause();
    audio.removeAttribute('src');
    audio.load();
    if ('mediaSession' in navigator) {
        navigator.mediaSession.metadata = null;
        navigator.mediaSession.playbackState = 'none';
    }
    sheet?.close();
    paint();
}

function toggle() {
    if (audio.paused) audio.play().catch(() => {});
    else audio.pause();
}

function setSleep(minutes) {
    clearTimeout(sleepTimer);
    sleepAt = minutes === Infinity ? Infinity : minutes ? Date.now() + minutes * 60000 : 0;
    if (minutes && minutes !== Infinity) {
        sleepTimer = setTimeout(() => {
            sleepAt = 0;
            audio.pause();
            paint();
        }, minutes * 60000);
    }
}

function keepModes() {
    try {
        localStorage.setItem(MODES_KEY, JSON.stringify(modes));
    } catch {}
}

// ─── Lock screen, headphones, keyboards with media keys ─────────────

function session() {
    const file = current();
    if (!file || !('mediaSession' in navigator)) return;
    const cover = getThumbUrl(file, 320);
    navigator.mediaSession.metadata = new MediaMetadata({
        title: trackTitle(file),
        artist: trackArtist(file),
        album: facts.get(file.id)?.album || '',
        artwork: cover ? [{ src: cover, sizes: '320x320', type: 'image/webp' }] : [],
    });
}

function wireSession() {
    if (!('mediaSession' in navigator)) return;
    const on = (name, fn) => {
        try {
            navigator.mediaSession.setActionHandler(name, fn);
        } catch {} // not known to this browser
    };
    on('play', () => current() && audio.play().catch(() => {}));
    on('pause', () => audio.pause());
    on('previoustrack', () => step(-1));
    on('nexttrack', () => step(1));
    on('seekto', (e) => {
        if (current() && Number.isFinite(e.seekTime)) audio.currentTime = e.seekTime;
    });
}

function place() {
    const { duration, currentTime, playbackRate } = audio;
    if (!Number.isFinite(duration) || !duration || !navigator.mediaSession?.setPositionState) return;
    try {
        navigator.mediaSession.setPositionState({ duration, playbackRate, position: Math.min(currentTime, duration) });
    } catch {}
}

// ─── Drawing ────────────────────────────────────────────────────────

const icon = (name) => `<i class="${name}" aria-hidden="true"></i>`;
const btn = (act, name, label, cls = '') =>
    `<button type="button" class="pl-btn ${cls}" data-pl="${act}" title="${escapeHtml(label)}" aria-label="${escapeHtml(label)}">${icon(name)}</button>`;
const cover = (file, width) => {
    const url = getThumbUrl(file, width);
    return `<span class="pl-cover">${icon('ri-music-2-line')}${url ? `<img src="${escapeHtml(url)}" alt="" loading="lazy">` : ''}</span>`;
};
const playLabel = () => (audio.paused ? i18nT('player.play', 'Play') : i18nT('player.pause', 'Pause'));
const playIcon = () => (audio.paused ? 'ri-play-fill' : 'ri-pause-fill');
const length = (file) => {
    const ms = facts.get(file.id)?.durationMs;
    return ms ? formatDuration(ms / 1000) : '';
};

function paint() {
    const file = current();
    const shown = !!file && !viewerOpen();
    bar.classList.toggle('hidden', !shown);
    document.body.classList.toggle('has-audio-bar', shown);
    if (shown) {
        const key = `${file.id}|${trackTitle(file)}|${trackArtist(file)}|${document.documentElement.lang}`;
        if (bar.dataset.key !== key) {
            bar.dataset.key = key;
            bar.innerHTML = `
                <span class="pl-line"><i></i></span>
                <button type="button" class="pl-now" data-pl="open" aria-label="${escapeHtml(i18nTf('player.open', { title: trackTitle(file) }, `Open the player: ${trackTitle(file)}`))}">
                    ${cover(file, 120)}
                    <span class="pl-words"><b>${escapeHtml(trackTitle(file))}</b><small>${escapeHtml(trackArtist(file))}</small></span>
                </button>
                ${btn('prev', 'ri-skip-back-fill', i18nT('player.prev', 'Previous'), 'pl-wide')}
                ${btn('toggle', playIcon(), playLabel(), 'pl-main')}
                ${btn('next', 'ri-skip-forward-fill', i18nT('player.next', 'Next'))}
                ${btn('stop', 'ri-close-line', i18nT('common.close', 'Close'))}`;
        }
    }
    if (sheet) paintSheet();
    // The viewer shows the same track with the browser's own controls.
    if (file && viewerOpen()) {
        const title = document.getElementById('audio-title');
        const art = document.getElementById('audio-cover');
        if (art && art.dataset.of !== String(file.id)) {
            art.dataset.of = file.id;
            art.innerHTML = cover(file, 320);
        }
        if (title && facts.get(file.id)?.title) title.textContent = [trackArtist(file), trackTitle(file)].filter(Boolean).join(' – ');
    }
    paintButtons();
    paintTime();
}

function paintButtons() {
    for (const el of document.querySelectorAll('[data-pl="toggle"]')) {
        el.innerHTML = icon(playIcon());
        el.title = playLabel();
        el.setAttribute('aria-label', playLabel());
    }
}

function paintTime() {
    const { currentTime, duration } = audio;
    const known = Number.isFinite(duration) && duration > 0;
    const line = bar.querySelector('.pl-line i');
    if (line) line.style.width = known ? `${(currentTime / duration) * 100}%` : '0';
    const box = sheet?.body;
    if (!box) return;
    const range = box.querySelector('[data-pl-seek]');
    if (range && !range.dataset.held) {
        range.max = known ? duration : 0;
        range.value = currentTime;
        range.disabled = !known;
        range.style.setProperty('--done', known ? `${(currentTime / duration) * 100}%` : '0%');
        range.setAttribute('aria-valuetext', formatDuration(currentTime));
        box.querySelector('[data-pl-at]').textContent = formatDuration(currentTime);
    }
    const end = box.querySelector('[data-pl-end]');
    if (end) end.textContent = known ? formatDuration(duration) : '';
    followLyrics(box);
}

function openPlayer() {
    if (sheet || !current()) return;
    sheet = openSheet({
        title: i18nT('player.title', 'Now playing'),
        content: '<div class="pl-sheet"></div>',
        size: 'md',
        onClose: () => {
            sheet = null;
        },
    });
    sheet.body.addEventListener('click', onClick);
    sheet.body.addEventListener('input', (e) => {
        const range = e.target.closest('[data-pl-seek]');
        if (!range) return;
        range.dataset.held = '1';
        range.style.setProperty('--done', `${(range.value / (range.max || 1)) * 100}%`);
        sheet.body.querySelector('[data-pl-at]').textContent = formatDuration(Number(range.value));
    });
    sheet.body.addEventListener('change', (e) => {
        const range = e.target.closest('[data-pl-seek]');
        if (range) {
            delete range.dataset.held;
            audio.currentTime = Number(range.value);
        } else if (e.target.matches('[data-pl-sleep]')) {
            const v = e.target.value;
            setSleep(v === 'end' ? Infinity : Number(v));
        }
    });
    paint();
    learnVisible();
}

/** Titles of the rows in view, a page at a time. */
function learnVisible() {
    const list = sheet?.body.querySelector('.pl-queue');
    if (!list) return;
    list.addEventListener('scroll', () => ask(), { passive: true });
    const ask = () => {
        const rows = [...list.children];
        const h = rows[0]?.offsetHeight || 56;
        const from = Math.max(0, Math.floor(list.scrollTop / h) - 4);
        learn(queue.slice(from, from + Math.ceil(list.clientHeight / h) + 12));
    };
    list.querySelector('[aria-current]')?.scrollIntoView({ block: 'nearest' });
    ask();
}

function paintSheet() {
    const file = current();
    const box = sheet?.body.querySelector('.pl-sheet');
    if (!box || !file) return;
    if (!box.children.length) {
        box.innerHTML = `
            <div class="pl-top"></div>
            <div class="pl-time"><span data-pl-at>0:00</span><input type="range" min="0" step="1" value="0" data-pl-seek aria-label="${escapeHtml(i18nT('player.seek', 'Position'))}"><span data-pl-end></span></div>
            <div class="pl-keys">
                ${btn('shuffle', 'ri-shuffle-line', i18nT('player.shuffle', 'Shuffle'))}
                ${btn('prev', 'ri-skip-back-fill', i18nT('player.prev', 'Previous'))}
                ${btn('toggle', playIcon(), playLabel(), 'pl-main')}
                ${btn('next', 'ri-skip-forward-fill', i18nT('player.next', 'Next'))}
                ${btn('repeat', 'ri-repeat-2-line', i18nT('player.repeat', 'Repeat'))}
            </div>
            <div class="pl-more">
                <button type="button" class="pl-pill" data-pl="rate"></button>
                <button type="button" class="pl-pill" data-pl="lyrics" aria-expanded="false">${escapeHtml(i18nT('player.lyrics', 'Lyrics'))}</button>
                <label class="pl-pill">${icon('ri-zzz-line')}<select data-pl-sleep aria-label="${escapeHtml(i18nT('player.sleep', 'Stop after'))}">
                    <option value="0">${escapeHtml(i18nT('player.sleep_off', 'No timer'))}</option>
                    ${[15, 30, 60].map((n) => `<option value="${n}">${escapeHtml(i18nTf('player.sleep_n', { n }, `${n} min`))}</option>`).join('')}
                    <option value="end">${escapeHtml(i18nT('player.sleep_end', 'After this one'))}</option>
                </select></label>
            </div>
            <div class="pl-lyrics" hidden></div>
            <h4 class="pl-head"></h4>
            <ol class="pl-queue"></ol>`;
    }
    const f = facts.get(file.id) || {};
    const top = box.querySelector('.pl-top');
    const key = `${file.id}|${trackTitle(file)}|${trackArtist(file)}|${f.album || ''}`;
    if (top.dataset.key !== key) {
        top.dataset.key = key;
        top.innerHTML = `${cover(file, 320)}<div class="pl-words"><b>${escapeHtml(trackTitle(file))}</b><span>${escapeHtml(trackArtist(file))}</span>${f.album ? `<small>${escapeHtml(f.album)}</small>` : ''}</div>`;
    }
    const press = (act, on, name, label) => {
        const el = box.querySelector(`[data-pl="${act}"]`);
        el.setAttribute('aria-pressed', String(on));
        if (name) el.innerHTML = icon(name);
        if (label) {
            el.title = label;
            el.setAttribute('aria-label', label);
        }
    };
    press('shuffle', modes.shuffle);
    press(
        'repeat',
        modes.repeat !== 'off',
        modes.repeat === 'one' ? 'ri-repeat-one-line' : 'ri-repeat-2-line',
        { off: i18nT('player.repeat', 'Repeat'), all: i18nT('player.repeat_all', 'Repeat all'), one: i18nT('player.repeat_one', 'Repeat this one') }[modes.repeat],
    );
    const speed = box.querySelector('[data-pl="rate"]');
    speed.textContent = `${rate}×`;
    speed.setAttribute('aria-label', i18nTf('player.rate', { n: rate }, `Speed ${rate}×`));
    speed.classList.toggle('is-on', rate !== 1);
    const words = box.querySelector('[data-pl="lyrics"]');
    words.hidden = !f.lyrics;
    const sleep = box.querySelector('[data-pl-sleep]');
    if (!sleepAt) sleep.value = '0';
    sleep.closest('.pl-pill').classList.toggle('is-on', !!sleepAt);
    const pane = box.querySelector('.pl-lyrics');
    if (!f.lyrics || (lyrics && lyrics.id !== file.id) || !lyrics) pane.hidden = true;
    words.setAttribute('aria-expanded', String(!pane.hidden));

    box.querySelector('.pl-head').textContent = i18nTf('player.queue', { n: at + 1, total: queue.length }, `${at + 1} of ${queue.length}`);
    const list = box.querySelector('.pl-queue');
    if (list.dataset.of !== queueKey()) {
        list.dataset.of = queueKey();
        list.innerHTML = queue.map((q, i) => `<li><button type="button" data-pl="pick" data-i="${i}">${rowHtml(q)}</button></li>`).join('');
    }
    [...list.children].forEach((li, i) => {
        const button = li.firstElementChild;
        const html = rowHtml(queue[i]);
        if (button.dataset.t !== html) {
            if (button.dataset.t !== undefined || facts.has(queue[i].id)) button.innerHTML = html;
            button.dataset.t = html;
        }
        if (i === at) button.setAttribute('aria-current', 'true');
        else button.removeAttribute('aria-current');
    });
}

const keys = new WeakMap();
let keySeq = 0;
function queueKey() {
    if (!keys.has(queue)) keys.set(queue, String(++keySeq));
    return keys.get(queue);
}

const rowHtml = (f) => `<span class="pl-words"><b>${escapeHtml(trackTitle(f))}</b><small>${escapeHtml(trackArtist(f))}</small></span><span class="pl-len">${length(f)}</span>`;

// ─── Lyrics ─────────────────────────────────────────────────────────

/** Plain text, or LRC with [mm:ss.xx] in front of its lines. */
export function parseLyrics(text) {
    const lines = [];
    let timed = false;
    for (const raw of String(text || '').split('\n')) {
        const stamps = [...raw.matchAll(/\[(\d{1,3}):(\d{2}(?:[.:]\d{1,3})?)\]/g)];
        const words = raw.replace(/\[(\d{1,3}):(\d{2}(?:[.:]\d{1,3})?)\]/g, '').trim();
        if (!stamps.length) {
            if (!/^\[[a-z#]+:.*\]$/i.test(raw.trim())) lines.push({ at: null, text: words });
            continue;
        }
        timed = true;
        for (const s of stamps) lines.push({ at: Number(s[1]) * 60 + Number(s[2].replace(':', '.')), text: words });
    }
    return timed ? lines.filter((l) => l.at !== null).sort((a, b) => a.at - b.at) : lines;
}

async function toggleLyrics() {
    const pane = sheet?.body.querySelector('.pl-lyrics');
    const file = current();
    if (!pane) return;
    if (!pane.hidden) {
        pane.hidden = true;
        lyrics = null;
        return paint();
    }
    try {
        const r = await api.get(`/api/music/${file.id}/lyrics`);
        if (!same(current(), file) || !sheet) return;
        lyrics = { id: file.id, lines: parseLyrics(r.text) };
    } catch (e) {
        showToast(e?.data?.error || e.message, 'error');
        return;
    }
    pane.innerHTML = lyrics.lines.map((l) => `<p${l.at === null ? '' : ` data-at="${l.at}"`}>${escapeHtml(l.text) || '&nbsp;'}</p>`).join('');
    pane.hidden = false;
    pane.scrollTop = 0;
    paint();
}

function followLyrics(box) {
    if (!lyrics?.lines.length || lyrics.lines[0].at === null) return;
    const pane = box.querySelector('.pl-lyrics');
    const now = lyrics.lines.findLastIndex((l) => l.at <= audio.currentTime + 0.2);
    const old = pane.querySelector('.is-now');
    const el = pane.children[now];
    if (old === (el || null)) return;
    old?.classList.remove('is-now');
    if (!el) return;
    el.classList.add('is-now');
    pane.scrollTo({ top: el.offsetTop - pane.clientHeight / 2 + el.offsetHeight / 2, behavior: 'smooth' });
}

// ─── Wiring ─────────────────────────────────────────────────────────

function onClick(e) {
    const line = e.target.closest('.pl-lyrics [data-at]');
    if (line) {
        audio.currentTime = Number(line.dataset.at);
        return;
    }
    const el = e.target.closest('[data-pl]');
    if (!el) return;
    switch (el.dataset.pl) {
        case 'open':
            return openPlayer();
        case 'toggle':
            return toggle();
        case 'prev':
            return step(-1);
        case 'next':
            return step(1);
        case 'stop':
            return stop();
        case 'pick':
            return Number(el.dataset.i) === at ? toggle() : go(Number(el.dataset.i));
        case 'lyrics':
            return toggleLyrics();
        case 'rate':
            rate = RATES[(RATES.indexOf(rate) + 1) % RATES.length];
            audio.defaultPlaybackRate = rate;
            audio.playbackRate = rate;
            return paint();
        case 'shuffle':
            modes.shuffle = !modes.shuffle;
            if (modes.shuffle) shuffle();
            else if (plain) {
                const now = current();
                queue = plain;
                plain = null;
                at = queue.indexOf(now);
            }
            keepModes();
            return paint();
        case 'repeat':
            modes.repeat = { off: 'all', all: 'one', one: 'off' }[modes.repeat];
            keepModes();
            return paint();
    }
}

/** `follow(file)` moves an open viewer along when the next track starts. */
export function setupPlayer(h) {
    hooks = h;
    bar.addEventListener('click', onClick);
    // A cover that is not there leaves the note.
    const noCover = (e) => e.target.matches?.('.pl-cover img') && e.target.remove();
    document.addEventListener('error', noCover, true);
    audio.addEventListener('play', () => {
        document.getElementById('modal-video')?.pause();
        dismissMini();
        if ('mediaSession' in navigator) navigator.mediaSession.playbackState = 'playing';
        paintButtons();
        fillQueue();
    });
    audio.addEventListener('playing', () => {
        failures = 0;
        place();
    });
    audio.addEventListener('pause', () => {
        if ('mediaSession' in navigator && current()) navigator.mediaSession.playbackState = 'paused';
        paintButtons();
    });
    audio.addEventListener('seeked', place);
    audio.addEventListener('ratechange', () => {
        rate = audio.playbackRate; // also from the browser's own menu
        place();
    });
    audio.addEventListener('timeupdate', paintTime);
    audio.addEventListener('loadedmetadata', () => {
        paintTime();
        place();
    });
    audio.addEventListener('ended', () => {
        if (sleepAt === Infinity) {
            sleepAt = 0;
            paint();
        } else if (modes.repeat === 'one') {
            audio.currentTime = 0;
            audio.play().catch(() => {});
        } else step(1, false);
    });
    audio.addEventListener('error', () => {
        const file = current();
        if (!file || !audio.getAttribute('src')) return;
        showToast(i18nTf('player.failed', { name: trackTitle(file) }, `Cannot play “${trackTitle(file)}”.`), 'error');
        if (++failures < 3 && at + 1 < queue.length && !viewerOpen()) step(1, false);
    });
    // One thing at a time makes a sound.
    document.addEventListener(
        'play',
        (e) => {
            if (e.target.tagName === 'VIDEO' && !e.target.muted && !audio.paused) audio.pause();
        },
        true,
    );
    onLanguageChange(() => {
        const box = sheet?.body.querySelector('.pl-sheet');
        if (box) box.innerHTML = '';
        paint();
    });
    wireSession();
}
