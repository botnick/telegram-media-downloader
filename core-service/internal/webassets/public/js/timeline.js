// The library by time: a sheet with every month there is, and the range the
// gallery is narrowed to after choosing one (state.galleryRange). Times are
// those of the posts on Telegram; the server uses the download time of files
// whose post date is not known yet.

import { state } from './store.js';
import { api } from './api.js';
import { navigate } from './router.js';
import { openSheet } from './sheet.js';
import { gallerySort } from './gallery-toolbar.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';
import { escapeHtml } from './utils.js';

const num = (n) => Number(n || 0).toLocaleString();
const text = (key, fallback) => escapeHtml(i18nT(key, fallback));
export const zone = () => Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
export const inWords = (date, opts) => new Intl.DateTimeFormat(document.documentElement.lang || undefined, opts).format(date);

/** A year alone, without the era some calendars put before it. */
export const yearNumber = (year) => new Intl.DateTimeFormat(document.documentElement.lang || undefined, { year: 'numeric' }).formatToParts(new Date(year, 6, 1)).find((p) => p.type === 'year')?.value || String(year);

let _hooks = {};

/** Sorted by likes or size there is no "from here on": only that time shows. */
function _direction() {
    if (state.galleryRange?.day || state.galleryRange?.span) return 'only';
    return { liked: 'only', size: 'only', posted_asc: 'on' }[gallerySort()] || 'back';
}

/** Query-string suffix of the chosen time. */
export function rangeQs() {
    const range = state.galleryRange;
    if (!range) return '';
    const way = _direction();
    return (way === 'back' ? '' : `&from=${range.from}`) + (way === 'on' ? '' : `&to=${range.to}`);
}

export function rangeLabel() {
    const range = state.galleryRange;
    if (!range) return '';
    const start = new Date(range.from * 1000);
    if (range.day) return inWords(start, { day: 'numeric', month: 'long', year: 'numeric' });
    if (range.span === 'year') return yearNumber(start.getFullYear());
    const month = inWords(start, { month: 'long', year: 'numeric' });
    const way = _direction();
    if (way === 'only') return month;
    return way === 'on' ? i18nTf('timeline.on', { month }, `${month} and later`) : i18nTf('timeline.back', { month }, `${month} and earlier`);
}

/** The button and the line under the toolbar that says what is chosen. */
export function syncRange() {
    const range = state.galleryRange;
    document.getElementById('gallery-date-btn')?.classList.toggle('is-active', !!range);
    const line = document.getElementById('gallery-range');
    if (!line) return;
    line.classList.toggle('hidden', !range);
    line.innerHTML = range
        ? `<button type="button" class="tl-chip" data-range-clear title="${text('timeline.clear', 'Show all dates')}"><i class="ri-calendar-line" aria-hidden="true"></i><span>${escapeHtml(rangeLabel())}</span><i class="ri-close-line" aria-hidden="true"></i><span class="sr-only">${text('timeline.clear', 'Show all dates')}</span></button>`
        : '';
}

/** `reload()` reads the gallery again; `query()` is what narrows it now. */
export function setupTimeline(hooks) {
    _hooks = hooks;
    document.getElementById('gallery-date-btn')?.addEventListener('click', openTimeline);
    document.getElementById('gallery-range')?.addEventListener('click', (e) => {
        if (!e.target.closest('[data-range-clear]')) return;
        _choose(null);
        document.getElementById('gallery-date-btn')?.focus();
    });
    onLanguageChange(syncRange);
}

function _choose(range) {
    state.galleryRange = range;
    syncRange();
    _hooks.reload?.();
}

const _short = (n) => new Intl.NumberFormat(document.documentElement.lang || undefined, { notation: 'compact', maximumFractionDigits: 1 }).format(n);

function _yearsHtml(months) {
    const byYear = new Map();
    let most = 1;
    for (const m of months) {
        const [year, month] = m.month.split('-').map(Number);
        if (!byYear.has(year)) byYear.set(year, new Map());
        byYear.get(year).set(month, m.count);
        most = Math.max(most, m.count);
    }
    return [...byYear]
        .map(([year, counts]) => {
            const total = [...counts.values()].reduce((a, b) => a + b, 0);
            const cells = Array.from({ length: 12 }, (_, i) => {
                const start = new Date(year, i, 1);
                const count = counts.get(i + 1) || 0;
                const name = escapeHtml(inWords(start, { month: 'short' }));
                if (!count) return `<span class="tl-month is-empty" aria-hidden="true">${name}</span>`;
                const long = inWords(start, { month: 'long', year: 'numeric' });
                const chosen = state.galleryRange && !state.galleryRange.day && state.galleryRange.span !== 'year' && state.galleryRange.from === start.getTime() / 1000;
                // The bar grows with the root, or one busy month hides the rest.
                return `<button type="button" class="tl-month" data-month="${year}-${i + 1}" ${chosen ? 'aria-current="true"' : ''} style="--tl-share:${Math.max(0.06, Math.sqrt(count / most)).toFixed(3)}" aria-label="${escapeHtml(`${long}: ${num(count)}`)}"><b>${name}</b><small>${escapeHtml(_short(count))}</small></button>`;
            }).join('');
            return `<section class="tl-year"><h4><span>${escapeHtml(inWords(new Date(year, 6, 1), { year: 'numeric' }))}</span><small>${num(total)}</small></h4><div class="tl-months">${cells}</div></section>`;
        })
        .join('');
}

export async function openTimeline() {
    const wrap = document.createElement('div');
    wrap.className = 'tl-sheet';
    const handle = openSheet({ title: i18nT('timeline.title', 'Go to a month'), content: wrap, size: 'sm' });
    const memories = `<a class="tl-today" href="#/on-this-day"><i class="ri-calendar-event-line" aria-hidden="true"></i><span>${text('memories.title', 'On this day')}</span><i class="ri-arrow-right-s-line" aria-hidden="true"></i></a><a class="tl-today" href="#/year"><i class="ri-calendar-2-line" aria-hidden="true"></i><span>${text('year.title', 'Year in review')}</span><i class="ri-arrow-right-s-line" aria-hidden="true"></i></a>`;
    const load = async () => {
        wrap.innerHTML = '<div class="albums-loading" role="status"><i class="ri-loader-4-line animate-spin" aria-hidden="true"></i></div>';
        try {
            const { months } = await api.get(`/api/timeline?zone=${encodeURIComponent(zone())}${_hooks.query?.() || ''}`);
            wrap.innerHTML = months.length ? memories + _yearsHtml(months) : `${memories}<p class="tl-none">${text('timeline.none', 'Nothing here to go to.')}</p>`;
            wrap.querySelector('[aria-current]')?.scrollIntoView({ block: 'center' });
        } catch {
            wrap.innerHTML = `<div class="albums-empty"><p>${text('timeline.failed', 'The months could not be loaded.')}</p><button type="button" class="tg-btn-secondary" data-retry>${text('albums.retry', 'Try again')}</button></div>`;
        }
    };
    wrap.addEventListener('click', (e) => {
        if (e.target.closest('[data-retry]')) return load();
        const link = e.target.closest('.tl-today');
        if (link) {
            // Closing the sheet steps back in the history, which would undo
            // the link; navigate() waits for that.
            e.preventDefault();
            handle.close();
            navigate(link.getAttribute('href'));
            return;
        }
        const cell = e.target.closest('[data-month]');
        if (!cell) return;
        const [year, month] = cell.dataset.month.split('-').map(Number);
        handle.close();
        _choose({ from: new Date(year, month - 1, 1).getTime() / 1000, to: new Date(year, month, 1).getTime() / 1000 });
    });
    await load();
}
