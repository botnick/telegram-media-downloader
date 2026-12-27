// Unsent (#/unsent): messages somebody took back, kept because the server had
// already seen them. One switch turns it on for every chat (/api/unsent*).

import { api } from './api.js';
import { ws } from './ws.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';
import { escapeHtml, formatBytes, formatDuration, showToast } from './utils.js';
import { confirmSheet, openSheet } from './sheet.js';
import { switchRow, fieldRow, actionRow, button } from './setting-rows.js';
import { renderText } from './conversation.js';
import { openActionMenu } from './gallery-tile-menu.js';

const HOURS = [24, 48, 168, 720];
const num = (n) => Number(n || 0).toLocaleString();
const text = (key, fallback, vars) => escapeHtml(vars ? i18nTf(key, vars, fallback) : i18nT(key, fallback));

let cur = null; // { chat, name, q, items, total, next, enabled, failed, loading }
let seq = 0;

const root = () => document.getElementById('page-unsent');
const list = () => root()?.querySelector('[data-un="list"]');
const isOpen = () => root() && !root().classList.contains('hidden');

export async function showUnsent(chat = '') {
    if (!root().dataset.wired) wire();
    if (!cur || cur.chat !== chat) cur = { chat, name: '', q: '', items: [], total: 0, next: '', enabled: false, failed: false, loaded: false };
    shell();
    await load();
}

async function load(more = false) {
    const mine = ++seq;
    const params = new URLSearchParams();
    if (cur.chat) params.set('chat', cur.chat);
    if (cur.q) params.set('q', cur.q);
    if (more) params.set('before', cur.next);
    try {
        const got = await api.get(`/api/unsent?${params}`);
        if (mine !== seq) return;
        Object.assign(cur, { items: more ? cur.items.concat(got.items) : got.items, total: got.total, next: got.next, enabled: got.enabled, failed: false, loaded: true });
        if (cur.chat) cur.name = cur.items.find((i) => i.chat)?.chat || cur.name;
    } catch {
        if (mine !== seq) return;
        if (more) showToast(i18nT('unsent.load_failed', 'The messages could not be loaded.'), 'error');
        cur.failed = !cur.loaded;
    }
    if (isOpen()) paint();
}

function shell() {
    root().innerHTML = `
        <div class="un-head">
            <label class="un-search"><i class="ri-search-line" aria-hidden="true"></i>
                <input type="search" data-un="q" autocomplete="off" maxlength="200" value="${escapeHtml(cur.q)}" placeholder="${text('unsent.search', 'Search people, chats and words')}" aria-label="${text('unsent.search', 'Search people, chats and words')}"></label>
            <button type="button" class="tg-btn-secondary un-set" data-act="settings"><i class="ri-settings-3-line" aria-hidden="true"></i><span>${text('unsent.settings', 'Settings')}</span></button>
        </div>
        <p class="un-status" data-un="status" role="status"></p>
        <div data-un="list"></div>`;
    paint();
}

const dayOf = (ms) => new Date(ms).toLocaleDateString(undefined, { day: 'numeric', month: 'long', year: 'numeric' });

/** "after 40 seconds": how long the message was there. */
function lasted(item) {
    const s = Math.max(1, Math.round((item.deletedAt - item.date) / 1000));
    const [n, unit] = s < 60 ? [s, 'second'] : s < 3600 ? [Math.round(s / 60), 'minute'] : s < 172800 ? [Math.round(s / 3600), 'hour'] : [Math.round(s / 86400), 'day'];
    const time = new Intl.NumberFormat(document.documentElement.lang || undefined, { style: 'unit', unit, unitDisplay: 'long' }).format(n);
    return i18nTf('unsent.after', { time }, `Taken back after ${time}`);
}

function mediaHtml(item) {
    const m = item.media;
    if (!m) return '';
    const facts = [m.seconds ? formatDuration(m.seconds) : '', m.size ? formatBytes(m.size) : ''].filter(Boolean).join(' · ');
    if (m.file === 'here') {
        const src = `/api/unsent/${Number(item.id)}/file`;
        if (m.kind === 'photo') return `<a class="un-photo" href="${src}" target="_blank" rel="noopener"><img src="${src}" alt="" loading="lazy" decoding="async"></a>`;
        if (m.kind === 'video' || m.kind === 'gif') return `<video class="un-video" controls playsinline preload="metadata" src="${src}"></video>`;
        if (m.kind === 'audio') return `<audio class="un-audio" controls preload="metadata" src="${src}"></audio>`;
        return `<a class="un-file" href="${src}?download=1" download><i class="ri-file-line" aria-hidden="true"></i><span>${escapeHtml(m.name)}</span><small>${escapeHtml(facts)}</small></a>`;
    }
    if (m.file === 'library')
        return m.kind === 'photo' || m.kind === 'video' || m.kind === 'gif'
            ? `<a class="un-photo" href="#/file/${Number(item.downloadId)}"><img src="/api/thumbs/${Number(item.downloadId)}?w=320" alt="${text('unsent.in_library', 'In your library')}" loading="lazy" decoding="async"></a>`
            : `<a class="un-file" href="#/file/${Number(item.downloadId)}"><i class="ri-folder-open-line" aria-hidden="true"></i><span>${escapeHtml(m.name)}</span><small>${text('unsent.in_library', 'In your library')}</small></a>`;
    if (['poll', 'location', 'contact', 'dice', 'other'].includes(m.kind)) return m.name ? `<p class="un-lost">${escapeHtml(m.name)}</p>` : '';
    return `<p class="un-lost"><i class="ri-file-warning-line" aria-hidden="true"></i> ${text('unsent.lost', 'There was a file. It was too large, or gone before it could be saved.')}</p>`;
}

function itemHtml(item) {
    const who = item.sender || item.chat || i18nT('unsent.someone', 'Someone');
    const where = item.kind !== 'private' && item.chat && item.chat !== who && !cur.chat ? item.chat : '';
    const more = text('unsent.more', 'Actions');
    return `<li class="un-item" data-id="${Number(item.id)}">
        <div class="un-top"><b>${escapeHtml(who)}</b>${where ? `<span>${escapeHtml(where)}</span>` : ''}
            <time datetime="${new Date(item.deletedAt).toISOString()}">${escapeHtml(new Date(item.deletedAt).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' }))}</time>
            <button type="button" class="un-more" data-more data-action-menu aria-haspopup="menu" title="${more}" aria-label="${more}"><i class="ri-more-2-fill" aria-hidden="true"></i></button></div>
        ${item.text ? `<div class="un-text" dir="auto">${renderText(item.text, item.entities)}</div>` : ''}
        ${item.before ? `<p class="un-before" dir="auto"><span>${text('unsent.before', 'Before an edit:')}</span> ${escapeHtml(item.before)}</p>` : ''}
        ${mediaHtml(item)}
        <p class="un-when" title="${escapeHtml(new Date(item.date).toLocaleString())}">${escapeHtml(lasted(item))}</p>
    </li>`;
}

function paint() {
    const box = list();
    if (!box) return;
    const status = root().querySelector('[data-un="status"]');
    const filter = cur.chat ? `<button type="button" class="un-chip" data-act="all-chats">${escapeHtml(cur.name || cur.chat)} <i class="ri-close-line" aria-hidden="true"></i></button>` : '';
    status.innerHTML = cur.loaded
        ? `${filter}<span>${cur.total ? (cur.total === 1 ? text('unsent.one', '1 message taken back') : text('unsent.count', `${num(cur.total)} messages taken back`, { n: num(cur.total) })) : ''}</span>${cur.enabled || !cur.total ? '' : `<span class="un-off">${text('unsent.is_off', 'Switched off, so new ones are not kept.')}</span>`}`
        : '';
    if (cur.failed) {
        box.innerHTML = `<div class="albums-empty"><p>${text('unsent.load_failed', 'The messages could not be loaded.')}</p><button type="button" class="tg-btn-secondary" data-act="retry">${text('albums.retry', 'Try again')}</button></div>`;
    } else if (!cur.loaded) {
        box.innerHTML = '<div class="albums-loading" role="status"><i class="ri-loader-4-line animate-spin" aria-hidden="true"></i></div>';
    } else if (!cur.items.length) {
        const [head, help] = cur.q || cur.chat
            ? [i18nT('unsent.none_found', 'Nothing found'), '']
            : cur.enabled
              ? [i18nT('unsent.none', 'Nobody has taken anything back yet'), i18nT('unsent.none_help', 'From now on it shows up here when somebody does.')]
              : [i18nT('unsent.intro', 'See what people take back'), i18nT('unsent.intro_help', 'Your server remembers new messages for two days. When somebody deletes one, you find it here. All others are forgotten, so it needs little space.')];
        box.innerHTML = `<div class="albums-empty"><i class="ri-chat-delete-line" aria-hidden="true"></i><p>${escapeHtml(head)}</p>${help ? `<p class="albums-hint">${escapeHtml(help)}</p>` : ''}
            ${cur.enabled || cur.q || cur.chat ? '' : `<button type="button" class="tg-btn" data-act="on">${text('unsent.turn_on', 'Turn on')}</button>`}</div>`;
    } else {
        let day = '';
        let html = '';
        for (const item of cur.items) {
            const d = dayOf(item.deletedAt);
            if (d !== day) {
                html += `${day ? '</ul>' : ''}<h3 class="un-day">${escapeHtml(d)}</h3><ul class="un-list">`;
                day = d;
            }
            html += itemHtml(item);
        }
        box.innerHTML = `${html}</ul>${cur.next ? `<div class="un-end"><button type="button" class="tg-btn-secondary" data-act="more">${text('share.maint.load_more', 'Load more')}</button></div>` : ''}`;
    }
}

async function saveSettings(change) {
    try {
        const got = await api.put('/api/unsent/settings', change);
        if (cur) cur.enabled = got.settings.enabled;
        return got;
    } catch (e) {
        showToast(e?.data?.error || e.message, 'error');
        return null;
    }
}

async function openSettings() {
    let got;
    let bot = null;
    try {
        [got, bot] = await Promise.all([api.get('/api/unsent/settings'), api.get('/api/alerts').catch(() => null)]);
    } catch (e) {
        showToast(e?.data?.error || e.message, 'error');
        return;
    }
    const box = document.createElement('div');
    const render = () => {
        const s = got.settings;
        const hours = [...new Set([...HOURS, s.hours])].sort((a, b) => a - b);
        const days = (h) => (h % 24 ? i18nTf('unsent.hours', { n: h }, `${h} hours`) : h === 24 ? i18nT('unsent.day', '1 day') : i18nTf('trash.keep_days', { n: num(h / 24) }, `${num(h / 24)} days`));
        const told = bot?.linked
            ? switchRow('data-un-bot', !!bot.events?.unsent && bot.enabled, i18nT('unsent.tell', 'Tell me through the bot'), { help: i18nT('unsent.tell_help', 'With who it was and what it said.') })
            : actionRow(i18nT('unsent.tell', 'Tell me through the bot'), text('unsent.no_bot', 'Connect a bot of your own first.'), button('data-un-connect', i18nT('alerts.connect', 'Connect Telegram')));
        box.innerHTML = `<div class="st-list">
            ${switchRow('data-un-set="enabled"', s.enabled, i18nT('unsent.keep', 'Keep what people take back'), { help: i18nT('unsent.keep_help', 'For new messages in all chats of your accounts, whether you added them here or not.') })}
            </div>
            <div class="st-group" ${s.enabled ? '' : 'hidden'}><div class="st-list">
            ${switchRow('data-un-set="private"', s.private, i18nT('unsent.private', 'Private chats'))}
            ${switchRow('data-un-set="groups"', s.groups, i18nT('unsent.groups', 'Groups'))}
            ${switchRow('data-un-set="channels"', s.channels, i18nT('unsent.channels', 'Channels'))}
            ${switchRow('data-un-set="files"', s.files, i18nT('unsent.files', 'Photos, voice messages and files'), { help: i18nT('unsent.files_help', 'Up to 20 MB each') })}
            ${fieldRow('un-hours', i18nT('unsent.wait', 'Remember messages for'), `<select id="un-hours" class="tg-input st-field st-field--short un-hours">${hours.map((h) => `<option value="${h}" ${h === s.hours ? 'selected' : ''}>${escapeHtml(days(h))}</option>`).join('')}</select>`, { help: i18nT('unsent.wait_help', 'What nobody deletes in this time is forgotten.') })}
            ${told}</div>
            <p class="st-foot">${text('unsent.limits', 'Your server has to be running and see a message before it is deleted. Secret chats, view-once media and messages with a timer are never kept. Telegram does not say who deleted a message, so in a group it can also have been an admin.')}</p></div>
            ${got.kept ? `<div class="st-list un-clear">${actionRow(i18nTf('unsent.kept', { n: num(got.kept) }, `${num(got.kept)} kept`), '', button('data-un-clear', i18nT('unsent.clear', 'Delete all')))}</div>` : ''}`;
    };
    render();
    const sheet = openSheet({ title: i18nT('unsent.title', 'Unsent messages'), content: box, size: 'md', onClose: () => isOpen() && load() });
    box.addEventListener('change', async (e) => {
        const at = e.target.dataset.unSet || (e.target.id ? `#${e.target.id}` : 'bot');
        if (e.target.dataset.unSet) got = (await saveSettings({ [e.target.dataset.unSet]: e.target.checked })) || got;
        else if (e.target.id === 'un-hours') got = (await saveSettings({ hours: Number(e.target.value) })) || got;
        else {
            try {
                bot = await api.put('/api/alerts', { events: { unsent: e.target.checked }, ...(e.target.checked ? { enabled: true } : {}) });
            } catch (err) {
                showToast(err?.data?.error || err.message, 'error');
            }
        }
        render();
        box.querySelector(at.startsWith('#') ? at : at === 'bot' ? '[data-un-bot]' : `[data-un-set="${at}"]`)?.focus();
    });
    box.addEventListener('click', async (e) => {
        if (e.target.closest('[data-un-connect]')) {
            sheet.close();
            location.hash = '#/settings/card-alerts';
        } else if (e.target.closest('[data-un-clear]')) {
            const ok = await confirmSheet({
                title: i18nT('unsent.clear_title', 'Delete all kept messages?'),
                message: i18nT('unsent.clear_body', 'They are gone from Telegram, so they cannot be brought back.'),
                confirmLabel: i18nT('unsent.clear', 'Delete all'),
                danger: true,
            });
            if (ok) await remove({ all: true });
            if (ok) got.kept = 0;
            render();
        }
    });
}

async function remove(which) {
    try {
        await api.delete('/api/unsent', which);
        if (which.all) Object.assign(cur, { items: [], total: 0, next: '' });
        else {
            cur.items = cur.items.filter((i) => !which.ids.includes(i.id));
            cur.total -= which.ids.length;
        }
        if (isOpen()) paint();
    } catch (e) {
        showToast(e?.data?.error || e.message, 'error');
    }
}

function wire() {
    const el = root();
    el.dataset.wired = '1';
    el.addEventListener('click', async (e) => {
        const act = e.target.closest('[data-act]')?.dataset.act;
        if (act === 'retry') return load();
        if (act === 'more') return load(true);
        if (act === 'settings') return openSettings();
        if (act === 'all-chats') return void (location.hash = '#/unsent');
        if (act === 'on') {
            if (await saveSettings({ enabled: true })) {
                paint();
                openSettings();
            }
            return;
        }
        const more = e.target.closest('[data-more]');
        const item = more && cur.items.find((i) => i.id === Number(more.closest('[data-id]').dataset.id));
        if (!item) return;
        openActionMenu(
            [
                item.text ? { icon: 'ri-file-copy-line', label: i18nT('unsent.copy', 'Copy the words'), run: () => navigator.clipboard?.writeText(item.text).then(() => showToast(i18nT('unsent.copied', 'Copied'), 'success'), () => {}) } : null,
                cur.chat ? null : { icon: 'ri-chat-delete-line', label: i18nT('unsent.only_chat', 'Only this chat'), run: () => (location.hash = `#/unsent/${encodeURIComponent(item.groupId)}`) },
                { icon: 'ri-delete-bin-line', label: i18nT('unsent.delete', 'Delete'), run: () => remove({ ids: [item.id] }) },
            ].filter(Boolean),
            { anchor: more, label: item.sender || item.chat },
        );
    });
    let timer = 0;
    el.addEventListener('input', (e) => {
        if (e.target.dataset.un !== 'q') return;
        clearTimeout(timer);
        timer = setTimeout(() => {
            cur.q = e.target.value.trim();
            load();
        }, 250);
    });
    el.addEventListener('error', (e) => e.target.matches?.('.un-photo img') && e.target.remove(), true);
    ws.on('unsent', () => isOpen() && !cur.next && load());
    onLanguageChange(() => isOpen() && shell());
}
