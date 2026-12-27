// The page behind a link to an album (shared-album.html). It only knows its
// own address: everything it asks for is below /share/album/<token>/.

import { initI18n, t, tf } from './i18n.js';

const $ = (s) => document.querySelector(s);
const base = location.pathname.replace(/\/+$/, '');
const url = (f, download) => `${base}/file/${f.id}${download ? '?download=1' : ''}`;
const thumb = (f) => `${base}/thumb/${f.id}`;
const icon = { audio: 'ri-music-2-line', documents: 'ri-file-line', stickers: 'ri-file-line', videos: 'ri-play-fill', images: 'ri-image-line' };

const files = []; // all that were loaded, in order
let shown = []; // those the viewer goes through
let at = -1;
let page = 0;
let more = true;
let busy = false;
let turn = 0; // changes with what the viewer shows

function size(n) {
    if (!(n > 0)) return '';
    const unit = Math.min(4, Math.floor(Math.log2(n) / 10));
    return `${(n / 1024 ** unit).toFixed(unit > 1 && n / 1024 ** unit < 100 ? 1 : 0)} ${['B', 'KB', 'MB', 'GB', 'TB'][unit]}`;
}

function clock(seconds) {
    const s = Math.round(seconds);
    const two = (n) => String(n).padStart(2, '0');
    return s >= 3600 ? `${Math.floor(s / 3600)}:${two(Math.floor(s / 60) % 60)}:${two(s % 60)}` : `${Math.floor(s / 60)}:${two(s % 60)}`;
}

function make(tag, className, text) {
    const el = document.createElement(tag);
    if (className) el.className = className;
    if (text) el.textContent = text;
    return el;
}

/** Instead of the album: a word about why it cannot be shown. */
function say(iconName, title, text) {
    $('#album').hidden = true;
    $('#message').hidden = false;
    $('#message i').className = iconName;
    $('#message h1').textContent = title;
    $('#message p').textContent = text;
    $('#unlock').hidden = true;
    document.title = title;
}

function refused(code) {
    if (code === 'password') {
        say('ri-lock-line', t('shared.locked', 'This album has a password'), t('shared.locked_help', 'Ask the person who sent you the link.'));
        $('#unlock').hidden = false;
        $('#password').setAttribute('aria-label', t('shared.password', 'Password'));
        $('#password').placeholder = t('shared.password', 'Password');
        $('#unlock .go').textContent = t('shared.open', 'Open album');
        $('#password').focus();
    } else if (code === 'expired') say('ri-time-line', t('shared.expired', 'This link has expired'), t('shared.ask', 'Ask the person who sent it for a new one.'));
    else if (code === 'revoked' || code === 'not_found') say('ri-link-unlink-m', t('shared.revoked', 'This album is not shared any more'), t('shared.ask', 'Ask the person who sent it for a new one.'));
    else if (code === 'bad_sig') say('ri-link-unlink-m', t('shared.bad', 'This link is not complete'), t('shared.bad_help', 'Part of it may have been lost when it was copied.'));
    else say('ri-error-warning-line', t('shared.failed', 'The album could not be loaded'), t('shared.failed_help', 'Reload the page to try again.'));
}

$('#unlock').addEventListener('submit', async (e) => {
    e.preventDefault();
    const go = $('#unlock .go');
    go.disabled = true;
    $('#wrong').textContent = '';
    try {
        const res = await fetch(`${base}/unlock`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ password: $('#password').value }) });
        if (res.ok) await load();
        else if (res.status === 403) refused((await res.json()).code);
        else {
            $('#wrong').textContent = res.status === 429 ? t('shared.many', 'Too many wrong passwords. Try again in 15 minutes.') : t('shared.wrong', 'Wrong password');
            $('#password').select();
        }
    } catch {
        $('#wrong').textContent = t('login.err.offline', 'Connection error');
    }
    go.disabled = false;
});

async function load() {
    if (busy || !more) return;
    busy = true;
    $('#more').textContent = t('common.loading', 'Loading…');
    try {
        const res = await fetch(`${base}/files?page=${page + 1}`);
        const data = await res.json().catch(() => ({}));
        if (!res.ok) {
            busy = false;
            more = page === 0;
            if (page && res.status === 429) return retry();
            return refused(data.code);
        }
        page += 1;
        more = data.more;
        if (page === 1) head(data);
        const have = new Set(files.map((f) => f.id)); // new files move the pages
        for (const f of data.files) if (!have.has(f.id)) add(f);
        $('#more').textContent = '';
        busy = false;
        if (at >= 0) steps();
        if (more && $('#more').getBoundingClientRect().top < innerHeight + 800) load();
    } catch {
        busy = false;
        if (page) retry();
        else refused('');
    }
}

function retry() {
    more = true;
    const again = make('button', 'go', t('albums.retry', 'Try again'));
    again.onclick = load;
    $('#more').replaceChildren(again);
}

function head(data) {
    $('#message').hidden = true;
    $('#album').hidden = false;
    document.title = data.name;
    $('header h1').textContent = data.name;
    const count = data.total === 1 ? t('albums.files_one', '1 file') : tf('albums.files', { n: data.total.toLocaleString() }, `${data.total} files`);
    $('header p').textContent = data.total ? [count, size(data.bytes)].filter(Boolean).join(' · ') : t('albums.empty_album', 'Nothing in here yet');
    $('#all').hidden = !data.total;
    $('#all').href = `${base}/zip`;
    $('#all span').textContent = t('shared.all', 'Download all');
}

function add(f) {
    files.push(f);
    const visual = f.type === 'images' || f.type === 'videos';
    if (!visual) {
        const row = make(f.type === 'audio' ? 'button' : 'a', 'row');
        if (f.type === 'audio') row.type = 'button';
        else {
            row.href = url(f, true);
            row.download = f.name || '';
        }
        row.append(make('i', icon[f.type] || icon.documents), make('b', '', f.name), make('small', '', f.duration ? clock(f.duration) : size(f.size)));
        if (f.type === 'audio') row.onclick = () => open(f);
        $('#list').append(row);
        return;
    }
    const tile = make('button', 'tile');
    tile.type = 'button';
    tile.setAttribute('aria-label', f.name || '');
    tile.append(make('i', icon[f.type]));
    const img = make('img');
    img.alt = '';
    img.loading = 'lazy';
    img.decoding = 'async';
    img.src = thumb(f);
    img.onerror = () => img.remove();
    tile.append(img);
    if (f.type === 'videos') {
        const mark = make('span');
        mark.append(make('i', 'ri-play-fill'));
        if (f.duration) mark.append(clock(f.duration));
        tile.append(mark);
    }
    tile.onclick = () => open(f);
    $('#grid').append(tile);
}

// ─── Viewer ─────────────────────────────────────────────────────────

const view = $('#view');

const group = (f) => (f.type === 'audio' ? (o) => o.type === 'audio' : (o) => o.type === 'images' || o.type === 'videos');

function open(f) {
    shown = files.filter(group(f));
    view.showModal();
    document.body.classList.add('is-viewing');
    history.pushState({ view: true }, ''); // the back button of a phone closes it
    show(shown.indexOf(f));
    $('#close').focus({ preventScroll: true });
}

function show(index) {
    at = index;
    turn += 1;
    const f = shown[at];
    const stage = $('#stage');
    $('#title').textContent = f.name;
    $('#save').href = url(f, true);
    $('#save').download = f.name || '';
    if (f.type === 'images') {
        const small = make('img', 'is-small');
        small.alt = '';
        small.src = thumb(f);
        small.onerror = () => small.remove();
        const full = make('img');
        full.alt = f.name || '';
        full.hidden = true;
        full.onload = () => {
            full.hidden = false;
            small.remove();
        };
        // Not every browser opens every picture (HEIC): the small one stays.
        full.onerror = () => {
            full.remove();
            small.style.opacity = 1;
        };
        full.src = url(f);
        stage.replaceChildren(small, full);
    } else if (f.type === 'videos') watch(f);
    else {
        const player = make('audio');
        player.controls = true;
        player.autoplay = true;
        player.onerror = () => stage.replaceChildren(cannotPlay());
        player.onended = () => at + 1 < shown.length && show(at + 1);
        player.src = url(f);
        const sound = make('div', 'sound');
        sound.append(make('i', icon.audio), make('b', '', f.name), player);
        stage.replaceChildren(sound);
    }
    steps();
}

function watch(f) {
    const player = make('video');
    player.controls = true;
    player.autoplay = true;
    player.playsInline = true;
    player.poster = thumb(f);
    const copy = f.copy;
    player.onerror = () => {
        f.copy = '';
        // The server makes room for newer copies, so one may be gone by now.
        if (!f.gaveUp) makeCopy(f);
        else $('#stage').replaceChildren(cannotPlay());
        if (copy) f.gaveUp = true;
    };
    // Sound without a picture: the browser does not know the picture's format.
    player.onloadedmetadata = () => !player.videoWidth && !copy && !f.soundOnly && makeCopy(f);
    player.src = copy || url(f);
    $('#stage').replaceChildren(player);
}

/** The server makes a copy this browser can show; wait for it and play it. */
async function makeCopy(f) {
    const mine = ++turn;
    const box = make('div', 'sound');
    const state = make('span');
    const bar = make('div', 'bar');
    bar.append(make('div'));
    box.append(make('b', '', t('viewer.copy.title', 'Making this video playable')), bar, state,
        make('p', '', t('shared.copy_help', 'This browser cannot show the original, so a copy that it can is being made. You can come back later.')));
    let failures = 0;
    for (;;) {
        let r = null;
        try {
            const res = await fetch(`${base}/playable/${f.id}`);
            if (res.ok) r = await res.json();
            else if (res.status !== 429) failures += 2;
        } catch {
            failures += 1;
        }
        if (turn !== mine) return;
        if (r?.state === 'ready') {
            f.copy = `${base}/playable/${f.id}/file`;
            return watch(f);
        }
        if (r?.state === 'no' && r.reason === 'no_picture') {
            if (f.soundOnly) return $('#stage').replaceChildren(cannotPlay());
            f.soundOnly = true;
            return watch(f);
        }
        if (r?.state === 'no' || failures > 5) return $('#stage').replaceChildren(cannotPlay());
        if (r) {
            failures = 0;
            state.textContent = r.ahead ? tf('viewer.copy.waiting', { n: r.ahead }, `Waiting for ${r.ahead} other`) : `${r.percent}%`;
            bar.firstChild.style.width = `${r.ahead ? 0 : r.percent}%`;
            if (!box.isConnected) $('#stage').replaceChildren(box);
        }
        await new Promise((done) => setTimeout(done, 1500));
        if (turn !== mine) return;
    }
}

function cannotPlay() {
    const box = make('div', 'sound');
    box.append(make('i', 'ri-file-warning-line'), make('p', '', t('shared.cannot_play', 'This browser cannot play the file. Download it to watch it.')));
    return box;
}

function steps() {
    if (more && !busy && at >= shown.length - 5) load();
    const now = shown[at];
    if (!now) return;
    shown = files.filter(group(now));
    at = shown.indexOf(now);
    $('#prev').disabled = at <= 0;
    $('#next').disabled = at >= shown.length - 1;
}

const step = (by) => shown[at + by] && show(at + by);

view.addEventListener('close', () => {
    turn += 1;
    $('#stage').replaceChildren();
    document.body.classList.remove('is-viewing');
    at = -1;
    if (history.state?.view) history.back();
});
addEventListener('popstate', () => view.open && view.close());
$('#close').onclick = () => view.close();
$('#prev').onclick = () => step(-1);
$('#next').onclick = () => step(1);
view.addEventListener('keydown', (e) => {
    if (e.target.matches('video, audio')) return; // the arrows seek there
    if (e.key === 'ArrowLeft') step(-1);
    if (e.key === 'ArrowRight') step(1);
});
let touch = null;
$('#stage').addEventListener('touchstart', (e) => {
    touch = e.touches.length === 1 && !(window.visualViewport?.scale > 1.05) ? e.touches[0] : null;
}, { passive: true });
$('#stage').addEventListener('touchend', (e) => {
    if (!touch) return;
    const dx = e.changedTouches[0].clientX - touch.clientX;
    const dy = e.changedTouches[0].clientY - touch.clientY;
    // The lower part of a video is its seek bar.
    const seeking = e.target.matches('video') && touch.clientY > innerHeight * 0.8;
    if (!seeking && Math.abs(dx) > 60 && Math.abs(dx) > Math.abs(dy) * 1.5) step(dx < 0 ? 1 : -1);
}, { passive: true });

await initI18n();
for (const [id, key, word] of [['#save', 'shared.save', 'Download'], ['#close', 'common.close', 'Close'], ['#prev', 'shared.prev', 'Previous'], ['#next', 'shared.next', 'Next']]) {
    $(id).setAttribute('aria-label', t(key, word));
    $(id).title = t(key, word);
}
new IntersectionObserver((seen) => page && seen[0].isIntersecting && !$('#more button') && load(), { rootMargin: '800px' }).observe($('#more'));
load();
