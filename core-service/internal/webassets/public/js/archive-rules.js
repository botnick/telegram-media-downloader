// Archiving by itself (#159): the rule of every chat, chats with a rule of
// their own, and what is waiting, done or stuck. GET/PUT /api/archive-rules,
// POST /api/archive-rules/retry. Used by the card of the archive locations
// and by the page of a chat.

import { api } from './api.js';
import { ws } from './ws.js';
import { escapeHtml, formatBytes, showToast } from './utils.js';
import { openSheet } from './sheet.js';
import { getGroupName } from './store.js';
import { switchRow, fieldRow, actionRow, button } from './setting-rows.js';
import { t as i18nT, tf as i18nTf } from './i18n.js';

const URL = '/api/archive-rules';
const KINDS = ['photos', 'videos', 'audio', 'files'];
const kindName = (k) =>
    ({
        photos: i18nT('ar.photos', 'Photos'),
        videos: i18nT('ar.videos', 'Videos'),
        audio: i18nT('ar.audio', 'Music and voice'),
        files: i18nT('ar.files', 'Other files'),
    })[k];
const DAYS = [0, 1, 7, 14, 30, 90, 180, 365];
const dayName = (d) => (d === 1 ? i18nT('ar.day', 'One day after the download') : d ? i18nTf('ar.days', { n: d }, `${d} days after the download`) : i18nT('ar.at_once', 'As soon as they are here'));
const failed = (e) => showToast(e?.data?.error || e?.message || i18nT('archive.err.failed', 'Something went wrong.'), 'error', 8000);
const amount = (a) => i18nTf('archive.files', { n: Number(a?.files || 0).toLocaleString(), size: formatBytes(a?.bytes || 0) }, `${a?.files || 0} files · ${formatBytes(a?.bytes || 0)}`);

/** A rule in a few words. */
function inWords(rule, locations) {
    if (!rule?.location) return i18nT('ar.none', 'Not by itself');
    const place = locations.find((l) => l.id === rule.location)?.name || '?';
    const kinds = rule.kinds?.length ? ` · ${KINDS.filter((k) => rule.kinds.includes(k)).map(kindName).join(', ')}` : '';
    return `${place} · ${dayName(rule.days)}${kinds}`;
}

/** The rows for one rule; `like` is the default a chat can follow. */
function rows(id, rule, locations, like) {
    const chosen = rule ? rule.location || 'none' : 'default';
    const options = [
        ...(like ? [['default', i18nTf('ar.default', { rule: inWords(like, locations) }, `Like all chats (${inWords(like, locations)})`)]] : []),
        ['none', i18nT('ar.none', 'Not by itself')],
        ...locations.map((l) => [l.id, l.online ? l.name : `${l.name} (${i18nT('archive.offline', 'Not connected')})`]),
    ];
    let html = fieldRow(
        `${id}-to`,
        i18nT('ar.to', 'Archive by itself to'),
        `<select id="${id}-to" class="tg-input st-field" data-ar-to>${options.map(([v, name]) => `<option value="${escapeHtml(v)}" ${v === chosen ? 'selected' : ''}>${escapeHtml(name)}</option>`).join('')}</select>`,
    );
    if (!rule?.location) return html;
    const days = DAYS.includes(rule.days) ? DAYS : [...DAYS, rule.days].sort((a, b) => a - b);
    html += fieldRow(
        `${id}-days`,
        i18nT('ar.when', 'When'),
        `<select id="${id}-days" class="tg-input st-field" data-ar-days>${days.map((d) => `<option value="${d}" ${d === rule.days ? 'selected' : ''}>${escapeHtml(dayName(d))}</option>`).join('')}</select>`,
    );
    for (const k of KINDS) html += switchRow(`data-ar-kind="${k}"`, !rule.kinds?.length || rule.kinds.includes(k), kindName(k));
    return html;
}

/** The rule the rows inside `box` say, or null for the default. */
function read(box, before) {
    const to = box.querySelector('[data-ar-to]').value;
    if (to === 'default') return null;
    if (to === 'none') return { location: '', days: 0, kinds: [] };
    const days = box.querySelector('[data-ar-days]');
    const kinds = [...box.querySelectorAll('[data-ar-kind]')].filter((k) => k.checked).map((k) => k.dataset.arKind);
    return {
        location: to,
        days: days ? Number(days.value) : 30,
        // The last one on stays on: nothing at all is what "Not by itself" is for.
        kinds: kinds.length ? (kinds.length === KINDS.length ? [] : kinds) : before?.kinds || [],
    };
}

const changesRule = (el) => el.matches('[data-ar-to], [data-ar-days], [data-ar-kind]');

function keepFocus(box, paint) {
    const el = document.activeElement;
    const sel = box.contains(el) && (el.id ? `#${CSS.escape(el.id)}` : el.dataset.arKind ? `[data-ar-kind="${el.dataset.arKind}"]` : '');
    paint();
    if (sel) box.querySelector(sel)?.focus({ preventScroll: true });
}

async function put(body) {
    const r = await api.put(URL, body);
    showToast(i18nT('common.saved', 'Saved'), 'success', 1500);
    return r;
}

// ---- The card of the archive locations ------------------------------------

let view = null;

export async function loadRules() {
    try {
        view = await api.get(URL);
    } catch {
        view = null;
    }
    return view;
}

/** "Waiting" of a location for its row. */
export const waitingAt = (id) => (view?.waiting?.[id]?.files ? i18nTf('ar.waiting', { amount: amount(view.waiting[id]) }, `Waiting: ${amount(view.waiting[id])}`) : '');

export function rulesHtml(locations) {
    if (!view || !locations.length) return '';
    const own = view.chats.filter((c) => c.rule);
    const [from, to] = (view.hours || '01:00-06:00').split('-');
    const time = (iso) => new Date(iso * 1000).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' });
    const place = (id) => locations.find((l) => l.id === id)?.name || '';
    const kind = (r) =>
        ({
            auto: i18nT('ar.run.auto', 'By itself'),
            move: i18nT('ar.run.move', 'By hand'),
            restore: i18nT('ar.run.restore', 'Brought back'),
            scan: i18nT('ar.run.scan', 'Found by a scan'),
        })[r.kind] || r.kind;
    const stopped = view.stopped || (!view.open && Object.values(view.waiting).some((w) => w.files) ? i18nTf('ar.later', { hours: view.hours }, `Goes on at the chosen hours (${view.hours}).`) : '');
    return `<div class="ar-rules" data-ar-rules>
        <h3 class="ar-title">${escapeHtml(i18nT('ar.title', 'Archive by itself'))}</h3>
        <p class="st-subtitle">${escapeHtml(i18nT('ar.help', 'For all chats that have no rule of their own. Files wait while the drive is away. What you bring back stays here.'))}</p>
        <div class="st-list">
            ${rows('ar-all', view.default, locations)}
            ${switchRow('data-ar-timed', !!view.hours, i18nT('ar.timed', 'Only at certain hours'), { help: i18nT('ar.timed_help', "The server's clock counts.") })}
            ${view.hours ? fieldRow('ar-from', i18nT('ar.hours', 'From and to'), `<span class="ar-hours"><input type="time" id="ar-from" class="tg-input" data-ar-hour value="${from}"><input type="time" class="tg-input" data-ar-hour value="${to}" aria-label="${escapeHtml(i18nT('ar.until', 'Until'))}"></span>`) : ''}
            ${actionRow(
                i18nT('ar.own', 'Chats with their own rule'),
                own.length
                    ? own.map((c) => `<a class="ar-chat" href="#/groups/${encodeURIComponent(c.id)}"><b>${escapeHtml(getGroupName(c.id, { fallback: c.name || c.id }))}</b> ${escapeHtml(inWords(c.rule, locations))}</a>`).join('')
                    : escapeHtml(i18nT('ar.own_none', 'None. Set it on the page of a chat, or for several at once.')),
                button('data-ar-many', i18nT('ar.many', 'Choose chats')),
            )}
            ${stopped ? actionRow(i18nT('ar.stopped', 'Not moving now'), escapeHtml(stopped), view.stopped ? button('data-ar-retry', i18nT('ar.retry', 'Try again')) : '') : ''}
            ${
                view.problemCount
                    ? actionRow(
                          i18nTf('ar.problems', { n: view.problemCount }, `Could not be moved: ${view.problemCount}`),
                          view.problems
                              .slice(0, 5)
                              .map((p) => `<span class="ar-line">${escapeHtml(p.name || `#${p.id}`)}: ${escapeHtml(p.error)}</span>`)
                              .join(''),
                          view.stopped ? '' : button('data-ar-retry', i18nT('ar.retry', 'Try again')),
                      )
                    : ''
            }
        </div>
        ${
            view.runs.length
                ? `<details class="ar-runs"><summary>${escapeHtml(i18nT('ar.runs', 'What was moved'))}</summary>${view.runs
                      .map(
                          (r) =>
                              `<p class="ar-line"><b>${escapeHtml(time(r.finishedAt))}</b> ${escapeHtml([kind(r), place(r.location), amount(r), r.failed ? i18nTf('ar.failed', { n: r.failed }, `failed: ${r.failed}`) : '', r.error || ''].filter(Boolean).join(' · '))}</p>`,
                      )
                      .join('')}</details>`
                : ''
        }
    </div>`;
}

/** Changes and clicks inside the card. `repaint` draws it again. */
export function wireRules(card, locations, repaint) {
    const save = async (body) => {
        try {
            view = await put(body);
        } catch (e) {
            failed(e);
        }
        keepFocus(card, repaint);
    };
    card.addEventListener('change', (e) => {
        const box = e.target.closest('[data-ar-rules]');
        if (!box) return;
        if (changesRule(e.target)) return void save({ default: read(box, view.default) });
        if (e.target.matches('[data-ar-timed]')) return void save({ hours: e.target.checked ? '01:00-06:00' : '' });
        if (e.target.matches('[data-ar-hour]')) {
            const hours = [...box.querySelectorAll('[data-ar-hour]')].map((i) => i.value).join('-');
            if (hours.length === 11) void save({ hours });
        }
    });
    card.addEventListener('click', async (e) => {
        if (e.target.closest('[data-ar-many]')) return void openMany(locations(), repaint);
        if (!e.target.closest('[data-ar-retry]')) return;
        try {
            await api.post(`${URL}/retry`, {});
            await loadRules();
        } catch (err) {
            failed(err);
        }
        repaint();
    });
}

// One rule for several chats.
function openMany(locations, done) {
    let rule = { location: locations.find((l) => l.online)?.id || locations[0].id, days: 30, kinds: [] };
    const chosen = new Set();
    const box = document.createElement('div');
    box.className = 'aw-form';
    const paint = () => {
        box.innerHTML = `<input type="search" class="tg-input aw-input" data-ar-find placeholder="${escapeHtml(i18nT('ar.find', 'Find a chat'))}" aria-label="${escapeHtml(i18nT('ar.find', 'Find a chat'))}" value="">
            <div class="cd-topic-list ar-pick" role="group" aria-label="${escapeHtml(i18nT('ar.many', 'Choose chats'))}">${view.chats
                .map(
                    (c) => `<label class="cd-topic-option" data-name="${escapeHtml(getGroupName(c.id, { fallback: c.name || c.id }).toLowerCase())}">
                <input type="checkbox" class="cd-checkbox-input" value="${escapeHtml(c.id)}" ${chosen.has(c.id) ? 'checked' : ''}><span class="cd-checkbox-control" aria-hidden="true"><i class="ri-check-line"></i></span>
                <span class="cd-topic-name">${escapeHtml(getGroupName(c.id, { fallback: c.name || c.id }))}<small>${escapeHtml(amount(c))}</small></span></label>`,
                )
                .join('')}</div>
            <div class="st-list" data-ar-one>${rows('ar-many', rule, locations, view.default)}</div>
            <div class="aw-footer"><button type="button" class="aw-cancel" data-ar-close>${escapeHtml(i18nT('common.cancel', 'Cancel'))}</button>
                <button type="button" class="tg-btn aw-primary" data-ar-ok ${chosen.size ? '' : 'disabled'}>${escapeHtml(i18nT('common.save', 'Save'))}</button></div>`;
    };
    paint();
    const sheet = openSheet({ title: i18nT('ar.many', 'Choose chats'), content: box, size: 'md' });
    box.addEventListener('input', (e) => {
        if (!e.target.matches('[data-ar-find]')) return;
        const q = e.target.value.trim().toLowerCase();
        for (const l of box.querySelectorAll('.ar-pick label')) l.classList.toggle('hidden', !l.dataset.name.includes(q));
    });
    box.addEventListener('change', (e) => {
        if (changesRule(e.target)) {
            rule = read(box, rule);
            keepFocus(box, () => {
                box.querySelector('[data-ar-one]').innerHTML = rows('ar-many', rule, locations, view.default);
            });
        } else if (e.target.closest('.ar-pick')) {
            if (e.target.checked) chosen.add(e.target.value);
            else chosen.delete(e.target.value);
            box.querySelector('[data-ar-ok]').disabled = !chosen.size;
        }
    });
    box.addEventListener('click', async (e) => {
        if (e.target.closest('[data-ar-close]')) return void sheet.close();
        if (!e.target.closest('[data-ar-ok]')) return;
        try {
            view = await put({ chats: [...chosen], rule });
            sheet.close();
            done();
        } catch (err) {
            failed(err);
        }
    });
}

// ---- The page of a chat ----------------------------------------------------

/** Fills `box` with the archive settings of one chat. */
export async function mountChatArchive(box, id) {
    if (!box) return;
    const mod = await import('./archive-locations.js');
    let one = null;
    let locations = [];
    const load = async () => {
        try {
            [locations, one] = await Promise.all([mod.loadLocations(), api.get(`${URL}?chat=${encodeURIComponent(id)}`)]);
        } catch {
            one = null;
        }
        if (box.isConnected) keepFocus(box, paint);
    };
    const paint = () => {
        if (!one) {
            box.innerHTML = button('data-ar-reload', i18nT('alerts.reload', 'Could not load. Try again'));
            return;
        }
        if (!locations.length) {
            box.innerHTML = `<div class="st-list">${actionRow(i18nT('ar.no_place', 'No archive location yet'), escapeHtml(i18nT('ar.no_place_help', 'Another drive or a NAS folder that keeps files while they stay in the library.')), button('data-ar-place', i18nT('archive.add', 'Add location')))}</div>`;
            return;
        }
        const rule = one.rule || (one.default.location ? one.default : null);
        const at = locations.find((l) => l.id === rule?.location);
        const lines = [
            i18nTf('ar.here', { amount: amount(one.here) }, `Here: ${amount(one.here)}`),
            i18nTf('ar.archived', { amount: amount(one.archived) }, `Archived: ${amount(one.archived)}`),
            one.waiting.files ? i18nTf('ar.waiting', { amount: amount(one.waiting) }, `Waiting: ${amount(one.waiting)}`) + (at && !at.online ? ` (${i18nT('archive.offline', 'Not connected')})` : '') : '',
        ].filter(Boolean);
        box.innerHTML = `<div class="st-list">
            ${rows('ar-chat', one.rule, locations, one.default)}
            ${actionRow(i18nT('ar.all_here', 'All files of this chat'), lines.map((l) => `<span class="ar-line">${escapeHtml(l)}</span>`).join(''), one.here.files ? button('data-ar-now', i18nT('ar.now', 'Archive now')) : '')}
        </div>`;
    };
    box.onchange = async (e) => {
        if (!changesRule(e.target)) return;
        try {
            await put({ chats: [id], rule: read(box, one.rule) });
        } catch (err) {
            failed(err);
        }
        await load();
    };
    box.onclick = (e) => {
        if (e.target.closest('[data-ar-reload]')) void load();
        else if (e.target.closest('[data-ar-place]')) mod.openAdd(load);
        else if (e.target.closest('[data-ar-now]')) void mod.openMoveToArchive({ groupId: id });
    };
    const moved = (m) => {
        if (!box.isConnected) return void ws.off('archive_job', moved);
        const job = m?.job || m?.payload?.job;
        if (job && !job.running) void load();
    };
    ws.on('archive_job', moved);
    await load();
}
