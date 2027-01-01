// A year in review (#/year/2026): how much of the library is from that year,
// by month, kind and chat (/api/year). Whatever has a number of files opens
// those files. Like the calendar it goes by the date of the posts.

import { state, getGroupName } from './store.js';
import { api } from './api.js';
import { navigate } from './router.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';
import { createAvatar, escapeHtml, formatBytes } from './utils.js';
import { inWords, yearNumber, zone } from './timeline.js';
import { fileHtml, wireThumbs } from './on-this-day.js';

const SEEN_KEY = 'tgdl-year-seen';
const num = (n) => Number(n || 0).toLocaleString();
const text = (key, fallback, vars) => escapeHtml(vars ? i18nTf(key, vars, fallback) : i18nT(key, fallback));
const count = (n) => (n === 1 ? text('albums.files_one', '1 file') : text('albums.files', `${num(n)} files`, { n: num(n) }));
const KINDS = {
    images: ['ri-image-line', 'viewer.tab.images', 'Photos'],
    videos: ['ri-film-line', 'viewer.tab.videos', 'Videos'],
    audio: ['ri-music-2-line', 'viewer.tab.audio', 'Audio'],
    documents: ['ri-file-text-line', 'viewer.tab.documents', 'Files'],
    other: ['ri-shapes-line', 'year.other', 'Other'],
};

let _open = () => {};
let _showRange = () => {};
let cur = null; // { year, data, failed }
let seq = 0;

const root = () => document.getElementById('page-year');
const isOpen = () => root() && !root().classList.contains('hidden');

/** `open(files, index)` shows the viewer, `showRange(range, { type, chat })` the gallery of that time. */
export function setupYear({ open, showRange }) {
    _open = open;
    _showRange = showRange;
    onLanguageChange(() => cur && isOpen() && paint());
}

/** The year the line above the library offers: last year, in January, until it was looked at. */
export function yearToOffer(now = new Date()) {
    const year = now.getFullYear() - 1;
    try {
        if (Number(localStorage.getItem(SEEN_KEY)) >= year) return 0;
    } catch {}
    return now.getMonth() === 0 ? year : 0;
}

export function yearSeen(year) {
    try {
        localStorage.setItem(SEEN_KEY, String(Math.max(year, Number(localStorage.getItem(SEEN_KEY)) || 0)));
    } catch {}
}

export async function showYear(wanted) {
    if (!root().dataset.wired) wire();
    const asked = /^\d{4}$/.test(wanted) ? Number(wanted) : 0;
    const year = asked >= 2013 && asked <= new Date().getFullYear() ? asked : 0; // Telegram's years
    if (!cur || (year && cur.year !== year)) cur = { year, data: null, failed: false };
    paint();
    const mine = ++seq;
    try {
        const data = await api.get(`/api/year?zone=${encodeURIComponent(zone())}${year ? `&year=${year}` : ''}`);
        if (mine !== seq) return;
        cur = { year: data.year, data, failed: false };
        yearSeen(data.year);
    } catch {
        if (mine !== seq) return;
        cur.failed = true;
    }
    if (isOpen()) paint();
}

function monthsHtml(d) {
    const most = Math.max(1, ...d.months.map((m) => m.files));
    return `<section class="yr-part"><h3>${text('year.months', 'Month by month')}</h3><div class="yr-months">${d.months
        .map((m, i) => {
            const start = new Date(d.year, i, 1);
            const inner = `<small>${m.files ? escapeHtml(new Intl.NumberFormat(document.documentElement.lang || undefined, { notation: 'compact', maximumFractionDigits: 1 }).format(m.files)) : ''}</small><i style="--yr-share:${(m.files / most).toFixed(4)}"></i><b>${escapeHtml(inWords(start, { month: 'short' }))}</b>`;
            if (!m.files) return `<span class="yr-month is-empty" aria-hidden="true">${inner}</span>`;
            return `<button type="button" class="yr-month${m.files === most ? ' is-most' : ''}" data-month="${i}" aria-label="${escapeHtml(inWords(start, { month: 'long', year: 'numeric' }))}: ${count(m.files)}, ${escapeHtml(formatBytes(m.size))}">${inner}</button>`;
        })
        .join('')}</div></section>`;
}

const row = (data, face, name, side, hint = '') =>
    `<${data ? `button type="button" ${data}` : 'div'} class="yr-row">${face}<span class="yr-name"><b dir="auto">${name}</b>${hint}</span><span class="yr-side">${side}</span>${data ? '<i class="ri-arrow-right-s-line" aria-hidden="true"></i></button>' : '</div>'}`;

const sides = (it) => `<b>${count(it.files)}</b><small>${escapeHtml(formatBytes(it.size))}</small>`;

function bodyHtml(d) {
    if (!d.files && !d.written) {
        return `<div class="albums-empty"><i class="ri-calendar-2-line" aria-hidden="true"></i><p>${text('year.none', 'Nothing from this year')}</p>
            <p class="albums-hint">${text('year.none_help', 'The library has no files that were posted in it.')}</p></div>`;
    }
    const before = d.years.find((y) => y.year === d.year - 1);
    const most = Math.max(1, ...d.chats.map((c) => c.files));
    const rest = d.chatsTotal - d.chats.length;
    const day = d.busiest && new Date(d.busiest.from * 1000);
    return `
        <div class="yr-sums">
            ${d.files ? `<button type="button" data-all><b>${num(d.files)}</b><span>${text('year.files', 'files')}<i class="ri-arrow-right-s-line" aria-hidden="true"></i></span></button>` : ''}
            ${d.files ? `<div><b>${escapeHtml(formatBytes(d.size))}</b><span>${text('year.space', 'total size')}</span></div>` : ''}
            ${d.written ? `<div><b>${num(d.written)}</b><span>${text('year.messages', 'saved messages')}</span></div>` : ''}
        </div>
        ${before ? `<p class="yr-before">${text('year.before', `${d.year - 1}: ${num(before.files)} files`, { year: yearNumber(before.year), n: num(before.files) })}</p>` : ''}
        ${d.files ? monthsHtml(d) : ''}
        ${d.busiest ? `<section class="yr-part"><h3>${text('year.busiest', 'The busiest day')}</h3>${row('data-busiest', '<i class="ri-fire-line yr-icon" aria-hidden="true"></i>', escapeHtml(inWords(day, { weekday: 'long', day: 'numeric', month: 'long' })), `<b>${count(d.busiest.files)}</b>`)}</section>` : ''}
        ${d.chats.length ? `<section class="yr-part"><h3>${text('year.chats', 'Chats with the most files')}</h3>${d.chats
            .map((c, i) => {
                const name = getGroupName(c.id, { fallback: c.name });
                const type = (state.groups || []).find((g) => String(g.id) === c.id)?.type;
                return row(`data-chat="${i}"`, createAvatar({ id: c.id, name, type, size: 'md' }), escapeHtml(name), sides(c), `<span class="yr-bar" style="--yr-share:${(c.files / most).toFixed(4)}"></span>`);
            })
            .join('')}
            ${rest > 0 ? `<p class="yr-rest">${rest === 1 ? text('year.more_one', 'and 1 more chat') : text('year.more', `and ${num(rest)} more chats`, { n: num(rest) })}</p>` : ''}</section>` : ''}
        ${d.kinds.length ? `<section class="yr-part"><h3>${text('year.kinds', 'What they are')}</h3>${d.kinds
            .map((k) => {
                const [icon, key, name] = KINDS[k.type] || KINDS.other;
                return row(k.type === 'other' ? '' : `data-kind="${k.type}"`, `<i class="${icon} yr-icon" aria-hidden="true"></i>`, text(key, name), sides(k));
            })
            .join('')}</section>` : ''}
        ${d.liked.length ? `<section class="yr-part"><h3>${text('year.liked', 'Most liked on Telegram')}</h3><div class="mem-files">${d.liked.map((f, i) => fileHtml(f, d.year, i)).join('')}</div></section>` : ''}`;
}

/** The next year with files in a direction, or 0. */
function neighbour(way) {
    const years = (cur.data?.years || []).map((y) => y.year).filter((y) => (way < 0 ? y < cur.year : y > cur.year));
    return years.length ? (way < 0 ? Math.max(...years) : Math.min(...years)) : 0;
}

function paint() {
    const arrow = (act, way, icon, label) => {
        const to = neighbour(way);
        return `<button type="button" class="mem-step" data-act="${act}" ${to ? '' : 'disabled'} title="${label}" aria-label="${label}"><i class="${icon}" aria-hidden="true"></i></button>`;
    };
    let body;
    if (cur.failed) {
        body = `<div class="albums-empty"><p>${text('year.failed', 'This year could not be loaded.')}</p><button type="button" class="tg-btn-secondary" data-act="retry">${text('albums.retry', 'Try again')}</button></div>`;
    } else if (!cur.data) {
        body = '<div class="albums-loading" role="status"><i class="ri-loader-4-line animate-spin" aria-hidden="true"></i></div>';
    } else {
        body = bodyHtml(cur.data);
    }
    const focus = root().contains(document.activeElement) ? document.activeElement.dataset.act : '';
    root().innerHTML = `<div class="mem-head">
            ${arrow('before', -1, 'ri-arrow-left-s-line', text('year.earlier', 'An earlier year'))}
            <h2 class="yr-title">${cur.year ? escapeHtml(yearNumber(cur.year)) : ''}</h2>
            ${arrow('after', 1, 'ri-arrow-right-s-line', text('year.later', 'A later year'))}
        </div>${body}`;
    if (focus) root().querySelector(`[data-act="${focus}"]`)?.focus();
    wireThumbs(root());
}

function wire() {
    root().dataset.wired = '1';
    root().addEventListener('click', (e) => {
        const el = e.target.closest('button');
        if (!el) return;
        const d = cur.data;
        const act = el.dataset.act;
        if (act === 'retry') return showYear(String(cur.year || ''));
        if (act) {
            const to = neighbour(act === 'before' ? -1 : 1);
            if (to) navigate(`#/year/${to}`);
            return;
        }
        const whole = { from: d.from, to: d.to, span: 'year' };
        if (el.dataset.file) return _open(d.liked.slice(), Number(el.dataset.file));
        if (el.dataset.month) {
            const { from, to } = d.months[Number(el.dataset.month)];
            return _showRange({ from, to, span: 'month' });
        }
        if (el.dataset.chat) return _showRange(whole, { chat: d.chats[Number(el.dataset.chat)].id });
        if (el.dataset.kind) return _showRange(whole, { type: el.dataset.kind });
        if ('busiest' in el.dataset) return _showRange({ from: d.busiest.from, to: d.busiest.to, day: true });
        if ('all' in el.dataset) _showRange(whole);
    });
}
