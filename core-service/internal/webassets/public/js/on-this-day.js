// On this day (#/on-this-day): what was posted on this date in earlier years,
// files and, for admins, a few of the saved messages. Also the line about it
// above All Media (/api/on-this-day).

import { state, getGroupName } from './store.js';
import { api } from './api.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';
import { escapeHtml, formatDuration, showToast } from './utils.js';
import { getThumbUrl } from './media-url.js';
import { openSheet } from './sheet.js';
import { switchRow } from './setting-rows.js';
import { inWords, yearNumber, zone } from './timeline.js';
import { yearSeen, yearToOffer } from './year.js';

const HIDDEN_KEY = 'tgdl-memories-hidden';
const num = (n) => Number(n || 0).toLocaleString();
const text = (key, fallback, vars) => escapeHtml(vars ? i18nTf(key, vars, fallback) : i18nT(key, fallback));
const iso = (d) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
const today = () => iso(new Date());

let _open = () => {};
let _showDay = () => {};

/** `open(files, index)` shows the viewer, `showDay(range)` the gallery of one day. */
export function setupMemories({ open, showDay }) {
    _open = open;
    _showDay = showDay;
    const line = document.getElementById('memory-row');
    line?.addEventListener('click', (e) => {
        if (e.target.closest('[data-year-hide]')) {
            yearSeen(_line.year.year);
            _paintLine();
            return;
        }
        if (!e.target.closest('[data-memory-hide]')) return;
        try {
            localStorage.setItem(HIDDEN_KEY, today());
        } catch {}
        _paintLine();
    });
    onLanguageChange(() => {
        _paintLine();
        if (cur && isOpen()) paint();
    });
}

const ago = (year, from) => new Intl.RelativeTimeFormat(document.documentElement.lang || undefined, { numeric: 'auto' }).format(year - from, 'year');
const things = (n) => (n === 1 ? i18nT('memories.one', '1 photo or video') : i18nTf('memories.count', { n: num(n) }, `${num(n)} photos and videos`));

// ─── The line above All Media ───────────────────────────────────────

let _wanted = false;
let _line = null; // { day, years, total, covers, year }

export function showMemoryLine(wanted) {
    _wanted = wanted;
    _paintLine();
    const offer = yearToOffer();
    if (!wanted || _line?.day === today() || (_hiddenToday() && !offer)) return;
    const day = today();
    api.get(`/api/on-this-day?day=${day}&limit=1&messages=0&zone=${encodeURIComponent(zone())}`)
        .then(async (r) => {
            const year = r.library && offer ? await api.get(`/api/year?year=${offer}&zone=${encodeURIComponent(zone())}`).catch(() => null) : null;
            const years = r.library ? r.years.filter((y) => y.total > 0) : [];
            _line = { day, years: years.length, total: years.reduce((n, y) => n + y.total, 0), covers: years.slice(0, 3).map((y) => y.files[0]), year: year?.files ? year : null };
            _paintLine();
        })
        .catch(() => {});
}

function _hiddenToday() {
    try {
        return localStorage.getItem(HIDDEN_KEY) === today();
    } catch {
        return false;
    }
}

function _paintLine() {
    const line = document.getElementById('memory-row');
    if (!line) return;
    // In January the year that is over comes first, until it was looked at.
    const year = _wanted && _line?.day === today() && _line.year && yearToOffer() === _line.year.year ? _line.year : null;
    if (year) {
        line.classList.remove('hidden');
        line.innerHTML = _lineHtml({
            href: `#/year/${year.year}`,
            covers: year.liked.slice(0, 3),
            title: i18nTf('year.line', { year: yearNumber(year.year) }, `Look back at ${year.year}`),
            about: year.files === 1 ? i18nT('albums.files_one', '1 file') : i18nTf('albums.files', { n: num(year.files) }, `${num(year.files)} files`),
            hide: 'data-year-hide',
            hideText: i18nT('year.hide', 'Hide'),
        });
        wireThumbs(line);
        return;
    }
    const show = _wanted && _line?.day === today() && _line.total > 0 && !_hiddenToday();
    line.classList.toggle('hidden', !show);
    if (!show) {
        line.innerHTML = '';
        return;
    }
    const years = _line.years === 1 ? i18nT('memories.from_one', 'from 1 earlier year') : i18nTf('memories.from', { n: _line.years }, `from ${_line.years} earlier years`);
    const files = _line.total === 1 ? i18nT('albums.files_one', '1 file') : i18nTf('albums.files', { n: num(_line.total) }, `${num(_line.total)} files`);
    line.innerHTML = _lineHtml({ href: '#/on-this-day', covers: _line.covers, title: i18nT('memories.title', 'On this day'), about: `${files} ${years}`, hide: 'data-memory-hide', hideText: i18nT('memories.hide', 'Hide for today') });
    wireThumbs(line);
}

function _lineHtml({ href, covers, title, about, hide, hideText }) {
    const label = escapeHtml(hideText);
    return `<a href="${href}" class="mem-open">
            ${covers.length ? `<span class="mem-covers">${covers.map((f) => `<img alt="" decoding="async" src="${escapeHtml(getThumbUrl(f, 160))}">`).join('')}</span>` : '<i class="ri-calendar-2-line mem-open-icon" aria-hidden="true"></i>'}
            <span class="mem-words"><b>${escapeHtml(title)}</b><small>${escapeHtml(about)}</small></span></a>
        <button type="button" class="mem-hide" ${hide} title="${label}" aria-label="${label}"><i class="ri-close-line" aria-hidden="true"></i></button>`;
}

/** Pictures that cannot be loaded leave the icon below them. */
export function wireThumbs(el) {
    for (const img of el.querySelectorAll('.mem-file img, .mem-covers img')) img.addEventListener('error', () => img.remove(), { once: true });
}

// ─── The page ───────────────────────────────────────────────────────

let cur = null; // { day, years, failed }
let seq = 0;

const root = () => document.getElementById('page-memories');
const isOpen = () => root() && !root().classList.contains('hidden');

export async function showMemories() {
    if (!root().dataset.wired) wire();
    if (!cur) cur = { day: today(), years: null, failed: false };
    paint();
    await load();
}

async function load() {
    const mine = ++seq;
    try {
        const got = await api.get(`/api/on-this-day?day=${cur.day}&zone=${encodeURIComponent(zone())}`);
        if (mine !== seq) return;
        Object.assign(cur, { years: got.years, failed: false });
    } catch {
        if (mine !== seq) return;
        cur.failed = true;
    }
    if (isOpen()) paint();
}

function go(day) {
    cur = { day, years: null, failed: false };
    paint();
    load();
}

export function fileHtml(f, year, i) {
    const video = f.type === 'videos';
    const thumb = getThumbUrl(f, 320);
    const name = (f.caption || '').replace(/\s+/g, ' ').trim().slice(0, 120) || f.name || '';
    return `<button type="button" class="mem-file" data-year="${year}" data-file="${i}" title="${escapeHtml(name)}" aria-label="${escapeHtml(name)}">
        <i class="${video ? 'ri-film-line' : 'ri-image-line'}" aria-hidden="true"></i>${thumb ? `<img loading="lazy" decoding="async" alt="" src="${escapeHtml(thumb)}">` : ''}
        ${video ? `<span class="mem-time"><i class="ri-play-fill" aria-hidden="true"></i>${f.duration ? escapeHtml(formatDuration(f.duration)) : ''}</span>` : ''}</button>`;
}

function quoteHtml(m) {
    const chat = m.chat || getGroupName(m.groupId);
    const who = [...new Set([m.sender, chat].filter(Boolean))].join(' · ');
    return `<a class="mem-quote" href="#/messages/${encodeURIComponent(m.groupId)}?msg=${Number(m.messageId)}"><span dir="auto">${escapeHtml(m.text)}</span>
        <small>${escapeHtml(who)} · ${escapeHtml(inWords(new Date(m.date), { hour: '2-digit', minute: '2-digit' }))}</small></a>`;
}

function yearHtml(y) {
    const at = new Date(y.from * 1000);
    const said = y.written ? (y.written === 1 ? i18nT('memories.message_one', '1 message') : i18nTf('memories.messages', { n: num(y.written) }, `${num(y.written)} messages`)) : '';
    return `<section class="mem-year">
        <header><h3>${escapeHtml(ago(y.year, Number(cur.day.slice(0, 4))))}</h3>
            <p>${escapeHtml([inWords(at, { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' }), y.total ? things(y.total) : '', said].filter(Boolean).join(' · '))}</p>
            ${y.total ? `<button type="button" class="mem-all" data-day="${y.year}">${text('memories.whole_day', 'See the whole day')}<i class="ri-arrow-right-s-line" aria-hidden="true"></i></button>` : ''}</header>
        ${y.files.length ? `<div class="mem-files">${y.files.map((f, i) => fileHtml(f, y.year, i)).join('')}</div>` : ''}
        ${y.messages.length ? `<div class="mem-quotes">${y.messages.map(quoteHtml).join('')}</div>` : ''}
    </section>`;
}

function paint() {
    const day = new Date(`${cur.day}T12:00:00`);
    const isToday = cur.day === today();
    const before = text('memories.before', 'The day before');
    const after = text('memories.after', 'The day after');
    const pick = text('memories.pick', 'Choose a date');
    let body;
    if (cur.failed) {
        body = `<div class="albums-empty"><p>${text('memories.failed', 'This day could not be loaded.')}</p><button type="button" class="tg-btn-secondary" data-act="retry">${text('albums.retry', 'Try again')}</button></div>`;
    } else if (!cur.years) {
        body = '<div class="albums-loading" role="status"><i class="ri-loader-4-line animate-spin" aria-hidden="true"></i></div>';
    } else if (!cur.years.length) {
        body = `<div class="albums-empty"><i class="ri-calendar-event-line" aria-hidden="true"></i><p>${text('memories.none', 'Nothing from this day in earlier years')}</p>
            <p class="albums-hint">${text('memories.none_help', 'Go to another day, or come back as your library grows.')}</p></div>`;
    } else {
        body = cur.years.map(yearHtml).join('');
    }
    const focus = root().contains(document.activeElement) ? document.activeElement.dataset.act : '';
    root().innerHTML = `
        <div class="mem-head">
            <button type="button" class="mem-step" data-act="before" title="${before}" aria-label="${before}"><i class="ri-arrow-left-s-line" aria-hidden="true"></i></button>
            <label class="mem-date" title="${pick}"><span>${escapeHtml(inWords(day, { day: 'numeric', month: 'long' }))}</span><i class="ri-arrow-down-s-line" aria-hidden="true"></i>
                <input type="date" data-act="date" value="${cur.day}" aria-label="${pick}"></label>
            <button type="button" class="mem-step" data-act="after" title="${after}" aria-label="${after}"><i class="ri-arrow-right-s-line" aria-hidden="true"></i></button>
            ${isToday ? '' : `<button type="button" class="mem-now" data-act="today">${text('memories.today', 'Today')}</button>`}
            ${state.role === 'admin' ? `<button type="button" class="mem-step mem-set" data-act="settings" title="${text('memories.settings', 'Settings')}" aria-label="${text('memories.settings', 'Settings')}"><i class="ri-settings-3-line" aria-hidden="true"></i></button>` : ''}
        </div>${body}`;
    if (focus) root().querySelector(`[data-act="${focus}"]`)?.focus();
    wireThumbs(root());
}

function step(days) {
    const d = new Date(`${cur.day}T12:00:00`);
    d.setDate(d.getDate() + days);
    go(iso(d));
}

function wire() {
    root().dataset.wired = '1';
    root().addEventListener('change', (e) => {
        if (e.target.dataset.act === 'date' && /^\d{4}-\d\d-\d\d$/.test(e.target.value)) go(e.target.value);
    });
    root().addEventListener('click', (e) => {
        if (e.target.closest('.mem-date')) {
            try {
                root().querySelector('.mem-date input').showPicker();
            } catch {}
            return;
        }
        const file = e.target.closest('[data-file]');
        if (file) {
            const files = cur.years.find((y) => y.year === Number(file.dataset.year)).files;
            return _open(files.slice(), Number(file.dataset.file));
        }
        const whole = e.target.closest('[data-day]');
        if (whole) {
            const y = cur.years.find((it) => it.year === Number(whole.dataset.day));
            return _showDay({ from: y.from, to: y.to, day: true });
        }
        const act = e.target.closest('[data-act]')?.dataset.act;
        if (act === 'before') step(-1);
        else if (act === 'after') step(1);
        else if (act === 'today') go(today());
        else if (act === 'retry') go(cur.day);
        else if (act === 'settings') openSettings();
    });
}

async function openSettings() {
    let settings;
    try {
        settings = await api.get('/api/on-this-day/settings');
    } catch {
        showToast(i18nT('memories.save_failed', 'That did not work. Try again.'), 'error');
        return;
    }
    const chats = (state.groups || []).map((g) => ({ id: String(g.id), name: getGroupName(g.id, { fallback: g.name }) })).sort((a, b) => a.name.localeCompare(b.name));
    const wrap = document.createElement('div');
    wrap.innerHTML = `${switchRow('data-mem="library"', settings.library, i18nT('memories.in_library', 'Show it above the library'))}
        ${chats.length ? `<h4 class="mem-set-title">${text('memories.chats', 'Chats that may come up')}</h4>${chats.map((c) => switchRow(`data-mem-chat="${escapeHtml(c.id)}"`, !settings.without.includes(c.id), c.name)).join('')}` : ''}
        <p class="albums-hint mem-set-note">${text('memories.nsfw', 'Files that the NSFW check has flagged never come up here.')}</p>`;
    openSheet({ title: i18nT('memories.title', 'On this day'), content: wrap, size: 'sm' });
    // One change at a time: each sends the whole list.
    let last = Promise.resolve();
    wrap.addEventListener('change', (e) => {
        const el = e.target;
        last = last.then(async () => {
            const without = new Set(settings.without);
            if (el.dataset.memChat) without[el.checked ? 'delete' : 'add'](el.dataset.memChat);
            try {
                settings = await api.put('/api/on-this-day/settings', el.dataset.memChat ? { without: [...without] } : { library: el.checked });
                _line = null;
                if (el.dataset.memChat) load();
            } catch {
                el.checked = !el.checked;
                showToast(i18nT('memories.save_failed', 'That did not work. Try again.'), 'error');
            }
        });
    });
}
