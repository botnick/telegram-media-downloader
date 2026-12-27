// What is said in a video or a voice message, and the text a picture or a
// video shows, next to the player.
//
// The button in the viewer's bar opens a panel (right side on a computer,
// lower half on a phone). Lines of a recording carry their time and a tap
// jumps there; a tap on a line of a photo copies it and shows where it is.
// Making the text is admin only (POST /api/downloads/<id>/transcript and
// …/picture-text); guests see finished ones.

import { api } from './api.js';
import { ws } from './ws.js';
import { state } from './store.js';
import { isPeerRow } from './media-url.js';
import { copyText, escapeHtml, formatDuration, showToast } from './utils.js';
import { confirmSheet } from './sheet.js';
import { captionLines, setCaptions } from './viewer-captions.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';

const OPEN_KEY = 'viewer-transcript';

let file = null;
let texts = {}; // the server's answers for `file`: { said, shown }
let tab = 'said';
let data = null; // the one the panel shows
let open = false;
let failed = false;
let busy = false;
let active = -1;
let seq = 0;
let wired = false;

const modal = () => document.getElementById('media-modal');
const player = () => document.getElementById(file?.kind === 'video' ? 'modal-video' : 'modal-audio');

function wantsOpen() {
    try {
        return localStorage.getItem(OPEN_KEY) === '1';
    } catch {
        return false;
    }
}

function toSrt(segments) {
    const stamp = (ms) => {
        const pad = (n, l = 2) => String(Math.floor(n)).padStart(l, '0');
        return `${pad(ms / 3600000)}:${pad((ms / 60000) % 60)}:${pad((ms / 1000) % 60)},${pad(ms % 1000, 3)}`;
    };
    return segments.map((s, i) => `${i + 1}\n${stamp(s.s)} --> ${stamp(s.e)}\n${s.t}\n`).join('\n');
}

const action = (name, icon, label, cls = 'tr-icon') =>
    `<button type="button" class="${cls}" data-tr="${name}" title="${escapeHtml(label)}" aria-label="${escapeHtml(label)}"><i class="${icon}" aria-hidden="true"></i></button>`;

const PATHS = { said: 'transcript', shown: 'picture-text' };
const tabsFor = (kind) => ({ video: ['said', 'shown'], audio: ['said'], image: ['shown'] })[kind] || [];
// Without an engine only finished texts have anything to show, and a photo
// without any text is not worth a button.
const useful = (name) => {
    const d = texts[name];
    return !!d && (d.status === 'done' ? name === 'said' || d.segments.length > 0 : !!d.available);
};
const isDone = () => data?.status === 'done';
const timed = () => file?.kind !== 'image';

function keep(name, answer) {
    texts[name] = name === 'shown' ? { ...answer, segments: answer.lines || [] } : answer;
    data = texts[tab] || null;
}

function noteHtml(text, button = '') {
    return `<div class="tr-note"><p>${escapeHtml(text)}</p>${button}</div>`;
}

const makeButton = (label) => `<button type="button" class="tg-btn text-sm px-4 py-2" data-tr="make" ${busy ? 'disabled' : ''}>${escapeHtml(label)}</button>`;
const cancelButton = () => `<button type="button" class="tr-text-btn" data-tr="cancel">${escapeHtml(i18nT('common.cancel', 'Cancel'))}</button>`;

function bodyHtml() {
    const shown = tab === 'shown';
    if (failed) return noteHtml(i18nT('transcript.load_failed', 'The text could not be loaded.'), `<button type="button" class="tr-text-btn" data-tr="reload">${escapeHtml(i18nT('tools.run.retry', 'Retry'))}</button>`);
    if (!data) return noteHtml(i18nT('common.loading', 'Loading…'));
    if (data.status === 'running') {
        const n = data.progress;
        if (shown) return noteHtml(n >= 0 ? i18nTf('ptext.running', { n }, `Reading… ${n}%`) : i18nT('ptext.starting', 'Reading…'), cancelButton());
        return noteHtml(n >= 0 ? i18nTf('transcript.running', { n }, `Listening… ${n}%`) : i18nT('transcript.starting', 'Listening…'), cancelButton());
    }
    if (data.status === 'queued') {
        return noteHtml(data.error ? i18nTf('transcript.engine_down', { error: data.error }, `The engine does not answer; it is tried again soon. ${data.error}`) : i18nT('transcript.queued', 'Waiting in line…'), cancelButton());
    }
    if (data.status === 'failed') {
        return noteHtml(`${i18nT('transcript.failed', 'No text could be made from this file.')} ${data.error || ''}`, data.available ? makeButton(i18nT('tools.run.retry', 'Retry')) : '');
    }
    if (data.status !== 'done') {
        return noteHtml(i18nT('transcript.none', 'This file has no text yet.'), data.available ? makeButton(shown ? i18nT('ptext.make', 'Read the text') : i18nT('transcript.make', 'Make text from speech')) : '');
    }
    if (!data.segments.length) return noteHtml(shown ? i18nT('ptext.empty', 'No text was found.') : i18nT('transcript.empty', 'Nothing is said in this file.'));
    const time = (s) => (timed() ? `<span class="tr-time">${formatDuration(s.s / 1000) || '0:00'}</span>` : '');
    return `${data.error ? `<p class="tr-warning">${escapeHtml(i18nTf('transcript.kept', { error: data.error }, `The new try failed; this is the text from before. ${data.error}`))}</p>` : ''}
        <ol class="tr-lines">${data.segments.map((s, i) => `<li><button type="button" class="tr-line" data-tr-line="${i}">${time(s)}<span class="tr-words" dir="auto">${escapeHtml(s.t)}</span></button></li>`).join('')}</ol>`;
}

function panel() {
    let el = document.getElementById('viewer-transcript');
    if (el) return el;
    el = document.createElement('section');
    el.id = 'viewer-transcript';
    el.className = 'tr-panel';
    el.hidden = true;
    document.getElementById('modal-swipe').after(el);
    el.addEventListener('click', onClick);
    return el;
}

// Captions follow the text the panel has, open or not.
let captioned = null;
function caption() {
    const segments = file?.kind === 'video' && texts.said?.status === 'done' ? texts.said.segments : null;
    if (segments === captioned) return;
    captioned = segments;
    setCaptions(segments);
}

function paint() {
    caption();
    const el = panel();
    const show = open && !!file;
    el.hidden = !show;
    modal()?.classList.toggle('has-transcript', show);
    const btn = button();
    if (btn) {
        const any = !!file && tabsFor(file.kind).some(useful);
        btn.classList.toggle('hidden', !any && !show);
        btn.classList.toggle('flex', any || show);
        btn.setAttribute('aria-expanded', String(show));
    }
    if (!show) return;
    const top = el.querySelector('.tr-body')?.scrollTop || 0;
    const done = isDone();
    const names = { said: i18nT('transcript.title', 'Spoken text'), shown: i18nT('ptext.panel', 'Text in the picture') };
    const tabs = tabsFor(file.kind).filter((name) => name === tab || useful(name));
    const focused = el.contains(document.activeElement) ? document.activeElement.dataset.trTab : '';
    el.setAttribute('aria-label', names[tab]);
    el.innerHTML = `<header class="tr-head">${
        tabs.length > 1
            ? `<div class="tr-tabs" role="group">${tabs.map((name) => `<button type="button" class="tr-tab" data-tr-tab="${name}" aria-pressed="${name === tab}">${escapeHtml(name === 'said' ? i18nT('ptext.tab_said', 'Spoken') : i18nT('ptext.tab_shown', 'On screen'))}</button>`).join('')}</div>`
            : `<h3>${escapeHtml(names[tab])}</h3>`
    }
            ${done && data.segments.length ? action('copy', 'ri-file-copy-line', i18nT('transcript.copy', 'Copy the text')) : ''}
            ${done && data.segments.length && tab === 'said' ? action('srt', 'ri-download-2-line', i18nT('transcript.srt', 'Download as subtitles (.srt)')) : ''}
            ${done && data.available ? action('make', 'ri-refresh-line', i18nT('transcript.again', 'Make the text again')) : ''}
            ${done && state.role === 'admin' ? action('delete', 'ri-delete-bin-line', i18nT('transcript.delete', 'Delete the text')) : ''}
            ${action('close', 'ri-close-line', i18nT('common.close', 'Close'))}
        </header><div class="tr-body" aria-live="polite">${bodyHtml()}</div>`;
    el.querySelector('.tr-body').scrollTop = top;
    if (focused) el.querySelector(`[data-tr-tab="${focused}"]`)?.focus({ preventScroll: true });
    active = -1;
    follow(!top);
}

function button() {
    let btn = document.getElementById('modal-transcript');
    if (btn) return btn;
    const share = document.getElementById('modal-share');
    if (!share?.parentElement) return null;
    btn = document.createElement('button');
    btn.id = 'modal-transcript';
    btn.type = 'button';
    btn.className =
        'hidden min-w-[44px] min-h-[40px] justify-center px-2.5 sm:px-4 py-1.5 sm:py-2 bg-tg-panel hover:bg-tg-hover rounded-lg text-xs sm:text-sm text-tg-text items-center font-medium transition';
    btn.setAttribute('aria-controls', 'viewer-transcript');
    btn.dataset.i18nTitle = btn.dataset.i18nAriaLabel = 'transcript.short';
    btn.title = i18nT('transcript.short', 'Text');
    btn.setAttribute('aria-label', btn.title);
    btn.innerHTML = `<i class="ri-closed-captioning-line sm:mr-1.5" aria-hidden="true"></i><span class="hidden sm:inline" data-i18n="transcript.short">${escapeHtml(i18nT('transcript.short', 'Text'))}</span>`;
    btn.addEventListener('click', () => toggle(!open));
    share.before(btn);
    return btn;
}

function toggle(next) {
    open = next;
    try {
        localStorage.setItem(OPEN_KEY, open ? '1' : '0');
    } catch {}
    paint();
}

// Marks the line being spoken and keeps it in sight.
function follow(jump = false) {
    if (!open || !isDone() || !data.segments.length || !timed()) return;
    const now = (player()?.currentTime || 0) * 1000;
    let i = data.segments.length - 1;
    while (i >= 0 && data.segments[i].s > now + 50) i--;
    if (i === active) return;
    active = i;
    const body = panel().querySelector('.tr-body');
    body.querySelector('.is-active')?.classList.remove('is-active');
    const line = body.querySelector(`[data-tr-line="${i}"]`);
    if (!line) return;
    line.classList.add('is-active');
    const top = line.offsetTop - body.clientHeight / 3;
    if (body.contains(document.activeElement) && !jump) return; // reading along by keyboard
    body.scrollTo({ top, behavior: jump || matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' });
}

async function load(names = file ? tabsFor(file.kind) : []) {
    const id = ++seq;
    const target = file;
    if (!target) return;
    const answers = await Promise.all(names.map((name) => api.get(`/api/downloads/${target.id}/${PATHS[name]}`).catch(() => null)));
    if (id !== seq) return;
    names.forEach((name, i) => answers[i] && keep(name, answers[i]));
    failed = !data;
    paint();
}

async function send(method) {
    if (busy || !file) return;
    const id = ++seq;
    const name = tab;
    busy = true;
    try {
        const answer = await api[method](`/api/downloads/${file.id}/${PATHS[name]}`, {});
        if (id === seq) keep(name, answer);
    } catch (e) {
        showToast(e?.data?.code === 'NO_FFMPEG' ? i18nT('speech.no_ffmpeg', 'ffmpeg is not installed on the server, so sound cannot be read.') : e?.data?.error || e?.message, 'error');
    } finally {
        busy = false;
        if (id === seq) paint();
    }
}

async function copy(text) {
    (await copyText(text)) ? showToast(i18nT('maintenance.export.copied', 'Copied.'), 'success', 1500) : showToast(i18nT('transcript.copy_failed', 'Copying is blocked by the browser.'), 'error');
}

// Draws around a line of the photo for a moment, however it is zoomed.
function pointAt(box) {
    const img = document.getElementById('modal-image');
    if (!img?.naturalWidth || box?.length !== 8) return;
    // The element is wider or higher than the photo in it.
    const outer = img.getBoundingClientRect();
    const scale = Math.min(outer.width / img.naturalWidth, outer.height / img.naturalHeight);
    const area = { width: img.naturalWidth * scale, height: img.naturalHeight * scale };
    area.left = outer.left + (outer.width - area.width) / 2;
    area.top = outer.top + (outer.height - area.height) / 2;
    const xs = box.filter((_, i) => i % 2 === 0).map((x) => area.left + (x / 1000) * area.width);
    const ys = box.filter((_, i) => i % 2).map((y) => area.top + (y / 1000) * area.height);
    document.querySelector('.tr-mark')?.remove();
    const mark = document.createElement('div');
    mark.className = 'tr-mark';
    mark.style.left = `${Math.min(...xs) - 4}px`;
    mark.style.top = `${Math.min(...ys) - 4}px`;
    mark.style.width = `${Math.max(...xs) - Math.min(...xs) + 8}px`;
    mark.style.height = `${Math.max(...ys) - Math.min(...ys) + 8}px`;
    modal().append(mark);
    setTimeout(() => mark.remove(), 1600);
}

async function onClick(e) {
    const line = e.target.closest('[data-tr-line]');
    if (line) {
        const segment = data.segments[Number(line.dataset.trLine)];
        if (!timed()) {
            pointAt(segment.b);
            return void copy(segment.t);
        }
        const el = player();
        if (!el) return;
        el.currentTime = segment.s / 1000;
        el.play?.()?.catch(() => {});
        return;
    }
    const next = e.target.closest('[data-tr-tab]')?.dataset.trTab;
    if (next) {
        tab = next;
        data = texts[tab] || null;
        return paint();
    }
    const what = e.target.closest('[data-tr]')?.dataset.tr;
    if (what === 'close') {
        toggle(false);
        button()?.focus();
    } else if (what === 'make') send('post');
    else if (what === 'cancel') send('delete');
    else if (what === 'reload') load();
    else if (what === 'copy') copy(data.segments.map((s) => s.t).join('\n'));
    else if (what === 'srt') {
        const a = document.createElement('a');
        a.href = URL.createObjectURL(new Blob([toSrt(captionLines(data.segments))], { type: 'application/x-subrip' }));
        a.download = `${(file.name || 'file').replace(/\.[^.]+$/, '')}.srt`;
        a.click();
        setTimeout(() => URL.revokeObjectURL(a.href), 1000);
    } else if (what === 'delete') {
        const target = file;
        const ok = await confirmSheet({
            title: i18nT('transcript.delete', 'Delete the text'),
            message: i18nT('transcript.delete_body', 'The text is removed here and from the search. The file stays.'),
            confirmLabel: i18nT('common.delete', 'Delete'),
            danger: true,
        });
        if (ok && file === target) send('delete');
    }
}

function wire() {
    if (wired) return;
    wired = true;
    for (const id of ['modal-video', 'modal-audio']) document.getElementById(id)?.addEventListener('timeupdate', () => follow());
    for (const [name, text, status] of [
        ['said', 'transcript', 'speech_status'],
        ['shown', 'picture_text', 'picture_text_status'],
    ]) {
        const here = () => file && tabsFor(file.kind).includes(name);
        ws.on(text, (m) => here() && Number(m.downloadId) === Number(file.id) && load([name]));
        ws.on(status, (m) => {
            const answer = here() && texts[name];
            if (!answer) return;
            if (m.current && Number(m.current.id) === Number(file.id)) {
                texts[name] = { ...answer, status: 'running', progress: m.current.progress };
                data = texts[tab] || null;
                paint();
            } else if (answer.status === 'running' || answer.status === 'queued') load([name]);
        });
    }
    onLanguageChange(() => file && paint());
}

/** Called for every file the viewer opens; kind is 'video', 'audio', 'image'
 *  or other. show is 'said' or 'shown' to open the panel with that text. */
export function syncTranscript(next, kind, { show = '' } = {}) {
    seq++;
    texts = {};
    data = null;
    failed = false;
    active = -1;
    const tabs = tabsFor(kind);
    const fits = tabs.length > 0 && next?.id != null && !isPeerRow(next);
    file = fits ? { id: next.id, name: next.name, kind } : null;
    tab = tabs.includes(show) ? show : tabs[0] || 'said';
    open = fits && (!!show || wantsOpen());
    if (fits) wire();
    paint();
    if (!fits) return;
    // With the panel left open, files without any text keep it closed.
    const auto = open && !show;
    if (auto) {
        open = false;
        paint();
    }
    load().then(() => {
        if (file?.id !== next.id) return;
        if (!show && !useful(tab)) {
            tab = tabs.find(useful) || tab;
            data = texts[tab] || null;
        }
        if (auto && useful(tab)) open = kind !== 'image' || isDone();
        paint();
    });
}

export function closeTranscript() {
    seq++;
    file = null;
    texts = {};
    data = null;
    open = false;
    paint();
}
