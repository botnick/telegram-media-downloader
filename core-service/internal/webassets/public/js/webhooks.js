// Settings → Tell other apps: webhooks for Discord, ntfy, Jellyfin and
// anything that takes JSON. Addresses hold secrets, so the server never sends
// them back; leaving the field empty keeps the saved one.

import { api } from './api.js';
import { state } from './store.js';
import { escapeHtml, showToast, formatRelativeTime } from './utils.js';
import { openSheet, confirmSheet } from './sheet.js';
import { cardHead, switchRow, button } from './setting-rows.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';

let card = null;
let hooks = null;
let failed = false;

const KINDS = {
    discord: { icon: 'ri-discord-fill', name: 'Discord', url: 'https://discord.com/api/webhooks/…' },
    ntfy: { icon: 'ri-notification-2-fill', name: 'ntfy', url: 'https://ntfy.sh/my-topic' },
    jellyfin: { icon: 'ri-film-fill', name: 'Jellyfin', url: 'http://192.168.1.10:8096' },
    json: { icon: 'ri-code-s-slash-line', name: '', url: 'http://homeassistant.local:8123/api/webhook/…' },
};
const kindName = (kind) => KINDS[kind].name || i18nT('hooks.kind.json', 'Home Assistant, n8n and others');
const kindHelp = (kind) =>
    ({
        discord: i18nT('hooks.help.discord', 'A message in a channel, with small pictures if you like.'),
        ntfy: i18nT('hooks.help.ntfy', 'A notification on your phone, through ntfy.sh or your own server.'),
        jellyfin: i18nT('hooks.help.jellyfin', 'Looks for new videos as soon as some arrive.'),
        json: i18nT('hooks.help.json', 'Sends the details as JSON to any address.'),
    })[kind];
const urlHelp = (kind) =>
    ({
        discord: i18nT('hooks.url.discord', 'In Discord: channel settings → Integrations → Webhooks → New Webhook → Copy Webhook URL.'),
        ntfy: i18nT('hooks.url.ntfy', 'The address of your topic. On ntfy.sh anyone who knows it can read along, so choose one that is hard to guess.'),
        jellyfin: i18nT('hooks.url.jellyfin', 'The address you open Jellyfin with.'),
        json: i18nT('hooks.url.json', 'In Home Assistant: an automation with the trigger “Webhook”. In n8n: the node “Webhook”, method POST.'),
    })[kind];
const events = () => ({
    files: i18nT('hooks.event.files', 'New files'),
    problems: i18nT('hooks.event.problems', 'Problems'),
    daily: i18nT('hooks.event.daily', 'Daily summary'),
    gone: i18nT('hooks.event.gone', 'Posts deleted on Telegram'),
    unsent: i18nT('alerts.event.unsent', 'Messages people take back'),
    automation: i18nT('alerts.event.automation', 'What automations did, if they are set to tell'),
});

function errMsg(e) {
    const text = {
        BAD_URL: i18nT('hooks.err.url', 'This is not a full address. It starts with http:// or https://.'),
        NOT_DISCORD: i18nT('hooks.err.discord', 'This is not the address of a Discord webhook.'),
        NO_TOPIC: i18nT('hooks.err.topic', 'The topic is missing at the end of the address.'),
        NO_TOKEN: i18nT('hooks.err.key', 'Jellyfin needs an API key.'),
        FAILED: i18nTf('hooks.err.failed', { msg: e?.data?.error }, `It did not get through: ${e?.data?.error}`),
    }[e?.data?.code];
    return text || e?.data?.error || e?.message || i18nT('alerts.err.failed', 'Something went wrong.');
}

function rowHelp(h) {
    if (h.lastError) return `<span class="hk-error">${escapeHtml(i18nTf('hooks.err.failed', { msg: h.lastError }, `It did not get through: ${h.lastError}`))}</span>`;
    const what = h.kind === 'jellyfin' ? '' : Object.entries(events()).filter(([id]) => h.events?.[id]).map(([, label]) => label).join(', ');
    const last = !h.enabled
        ? i18nT('hooks.off', 'switched off')
        : h.lastSentAt
          ? i18nTf('hooks.last', { when: formatRelativeTime(h.lastSentAt) }, `last sent: ${formatRelativeTime(h.lastSentAt)}`)
          : i18nT('hooks.never', 'nothing sent yet');
    return escapeHtml([what, last].filter(Boolean).join(' · '));
}

function listHtml() {
    if (!hooks) return failed ? button('data-hk-reload', i18nT('alerts.reload', 'Could not load. Try again')) : `<p class="cd-help">${escapeHtml(i18nT('common.loading', 'Loading…'))}</p>`;
    return hooks
        .map(
            (h) => `<button type="button" class="hk-row" data-hk-edit="${escapeHtml(h.id)}">
            <i class="${KINDS[h.kind].icon}" aria-hidden="true"></i>
            <span class="st-text"><span class="st-label">${escapeHtml(h.name)}</span><span class="st-help">${rowHelp(h)}</span></span>
            <i class="ri-arrow-right-s-line" aria-hidden="true"></i></button>`,
        )
        .join('');
}

function render() {
    if (!card) return;
    card.innerHTML = `${cardHead({
        icon: 'ri-send-plane-line',
        title: i18nT('hooks.title', 'Tell other apps'),
        subtitle: i18nT('hooks.subtitle', 'Send word of new files and problems to Discord, your phone, Jellyfin, Home Assistant and others.'),
    })}
        <div class="st-list" data-hk-list>${listHtml()}</div>
        <button type="button" class="tg-btn-secondary st-button hk-add" data-hk-add>${escapeHtml(i18nT('hooks.add', 'Add'))}</button>`;
}

async function refresh() {
    try {
        hooks = (await api.get('/api/webhooks')).webhooks;
        failed = false;
    } catch {
        failed = !hooks;
    }
    const list = card?.querySelector('[data-hk-list]');
    if (list) list.innerHTML = listHtml();
}

function pickKind() {
    const box = document.createElement('div');
    box.innerHTML = Object.keys(KINDS)
        .map(
            (kind) => `<button type="button" class="hk-row" data-hk-kind="${kind}"><i class="${KINDS[kind].icon}" aria-hidden="true"></i>
            <span class="st-text"><span class="st-label">${escapeHtml(kindName(kind))}</span><span class="st-help">${escapeHtml(kindHelp(kind))}</span></span>
            <i class="ri-arrow-right-s-line" aria-hidden="true"></i></button>`,
        )
        .join('');
    const handle = openSheet({ title: i18nT('hooks.where', 'Where should it go?'), content: box, size: 'sm' });
    box.addEventListener('click', (e) => {
        const kind = e.target.closest('[data-hk-kind]')?.dataset.hkKind;
        if (!kind) return;
        handle.close();
        edit({ kind, name: '', enabled: true, events: { files: true, problems: kind !== 'jellyfin', daily: false, gone: false, unsent: false, automation: kind !== 'jellyfin' }, chats: [], pictures: false });
    });
}

function chatsHtml(h) {
    const known = (state.groups || []).map((g) => ({ id: String(g.id), name: g.name || String(g.id) }));
    for (const id of h.chats || []) if (!known.some((g) => g.id === id)) known.push({ id, name: id });
    known.sort((a, b) => a.name.localeCompare(b.name));
    const chosen = new Set(h.chats || []);
    return `<label class="cd-label" for="hk-which">${escapeHtml(i18nT('hooks.from', 'New files of'))}</label>
        <select id="hk-which" class="tg-input cd-input w-full"><option value="all">${escapeHtml(i18nT('hooks.all_chats', 'All chats'))}</option><option value="some" ${chosen.size ? 'selected' : ''}>${escapeHtml(i18nT('hooks.some_chats', 'Chosen chats only'))}</option></select>
        <div class="hk-chats" ${chosen.size ? '' : 'hidden'}>${known.map((g) => `<label><input type="checkbox" value="${escapeHtml(g.id)}" ${chosen.has(g.id) ? 'checked' : ''}><span>${escapeHtml(g.name)}</span></label>`).join('')}</div>`;
}

function edit(h) {
    const { kind } = h;
    const form = document.createElement('form');
    form.className = 'aw-form';
    form.noValidate = true;
    const keep = i18nT('hooks.keep', 'Saved. Leave empty to keep it.');
    const tokenLabel = {
        ntfy: i18nT('hooks.token.ntfy', 'Access token (only for protected topics)'),
        jellyfin: i18nT('hooks.token.jellyfin', 'API key (Dashboard → API Keys)'),
        json: i18nT('hooks.token.json', 'Signing key (optional)'),
    }[kind];
    form.innerHTML = `
        <div><label class="cd-label" for="hk-url">${escapeHtml(i18nT('hooks.address', 'Address'))}</label>
            <input id="hk-url" type="url" inputmode="url" class="tg-input cd-input w-full" autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="${escapeHtml(h.id ? keep : KINDS[kind].url)}" aria-describedby="hk-url-help" data-lpignore="true" data-1p-ignore="true">
            <p class="cd-help" id="hk-url-help">${escapeHtml(h.id ? h.host : urlHelp(kind))}</p></div>
        ${
            tokenLabel
                ? `<div><label class="cd-label" for="hk-token">${escapeHtml(tokenLabel)}</label>
            <input id="hk-token" type="text" class="tg-input cd-input w-full" autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="${h.hasKey ? escapeHtml(keep) : ''}" data-lpignore="true" data-1p-ignore="true"></div>`
                : ''
        }
        <div><label class="cd-label" for="hk-name">${escapeHtml(i18nT('apps.name', 'Name'))}</label>
            <input id="hk-name" type="text" maxlength="60" class="tg-input cd-input w-full" autocomplete="off" value="${escapeHtml(h.name)}" placeholder="${escapeHtml(kindName(kind))}"></div>
        <div class="st-list hk-events">
            ${
                kind === 'jellyfin'
                    ? ''
                    : `${switchRow('data-hk-event="files"', h.events.files, events().files)}
            ${kind === 'discord' ? switchRow('data-hk-pictures', h.pictures, i18nT('hooks.pictures', 'With small pictures'), { help: i18nT('hooks.pictures_help', 'Up to 4 for each message. They are then stored by Discord.') }) : ''}
            ${switchRow('data-hk-event="problems"', h.events.problems, events().problems, { help: i18nT('hooks.problems_help', 'Disk full, account signed out, monitoring down, failed backups') })}
            ${switchRow('data-hk-event="daily"', h.events.daily, events().daily)}
            ${switchRow('data-hk-event="gone"', !!h.events.gone, events().gone)}
            ${switchRow('data-hk-event="unsent"', !!h.events.unsent, events().unsent)}
            ${switchRow('data-hk-event="automation"', !!h.events.automation, events().automation)}`
            }
            ${h.id ? switchRow('data-hk-enabled', h.enabled, i18nT('hooks.enabled', 'Switched on')) : ''}
        </div>
        <div data-hk-files>${chatsHtml(h)}</div>
        <div class="aw-error hidden" role="alert" data-hk-error></div>
        <p class="hk-ok hidden" role="status" data-hk-ok></p>
        <div class="aw-footer">
            ${h.id ? `<button type="button" class="aw-cancel hk-remove" data-hk-remove>${escapeHtml(i18nT('apps.remove', 'Remove'))}</button>` : `<button type="button" class="aw-cancel" data-hk-close>${escapeHtml(i18nT('common.cancel', 'Cancel'))}</button>`}
            <button type="button" class="tg-btn-secondary" data-hk-test>${escapeHtml(i18nT('alerts.test', 'Send a test'))}</button>
            <button type="submit" class="tg-btn aw-primary">${escapeHtml(i18nT('common.save', 'Save'))}</button></div>`;
    const handle = openSheet({ title: h.id ? h.name : kindName(kind), content: form, size: 'sm', onClose: refresh });
    const $ = (selector) => form.querySelector(selector);
    if (!h.id) setTimeout(() => $('#hk-url')?.focus(), 60);
    const say = (selector, text) => {
        for (const s of ['[data-hk-error]', '[data-hk-ok]']) {
            $(s).textContent = s === selector ? text : '';
            $(s).classList.toggle('hidden', s !== selector);
        }
        if (selector) $(selector).scrollIntoView({ block: 'nearest' });
    };
    const sync = () => {
        const files = $('[data-hk-event="files"]');
        $('[data-hk-files]').hidden = !!files && !files.checked;
        $('.hk-chats').hidden = $('#hk-which').value !== 'some';
        const pictures = $('[data-hk-pictures]');
        if (pictures) pictures.closest('.st-row').hidden = !files.checked;
    };
    const values = () => {
        const body = { kind, name: $('#hk-name').value, url: $('#hk-url').value.trim(), lang: document.documentElement.lang };
        if (h.id) body.id = h.id;
        const token = $('#hk-token')?.value.trim();
        if (token) body.token = token;
        body.events = {};
        for (const el of form.querySelectorAll('[data-hk-event]')) body.events[el.dataset.hkEvent] = el.checked;
        if ($('[data-hk-pictures]')) body.pictures = $('[data-hk-pictures]').checked;
        if ($('[data-hk-enabled]')) body.enabled = $('[data-hk-enabled]').checked;
        body.chats = $('#hk-which').value === 'some' ? [...form.querySelectorAll('.hk-chats input:checked')].map((el) => el.value) : [];
        try {
            body.timezone = Intl.DateTimeFormat().resolvedOptions().timeZone || '';
        } catch {}
        return body;
    };
    const run = async (work) => {
        const buttons = [...form.querySelectorAll('.aw-footer button')];
        if (buttons.some((b) => b.disabled)) return;
        buttons.forEach((b) => (b.disabled = true));
        say('', '');
        try {
            await work();
        } catch (e) {
            say('[data-hk-error]', errMsg(e));
        } finally {
            buttons.forEach((b) => (b.disabled = false));
        }
    };
    form.addEventListener('change', sync);
    form.addEventListener('click', (e) => {
        const d = e.target.closest('button')?.dataset;
        if (!d) return;
        if ('hkClose' in d) handle.close();
        else if ('hkTest' in d)
            run(async () => {
                await api.post('/api/webhooks/test', values());
                say('[data-hk-ok]', kind === 'jellyfin' ? i18nT('hooks.reached', 'Jellyfin answered. It works.') : i18nT('hooks.sent', 'Sent. Look whether it arrived.'));
            });
        else if ('hkRemove' in d) remove(h, handle);
    });
    form.addEventListener('submit', (e) => {
        e.preventDefault();
        run(async () => {
            const body = values();
            if ($('#hk-which').value === 'some' && !body.chats.length && !$('[data-hk-files]').hidden) {
                return say('[data-hk-error]', i18nT('hooks.err.chats', 'Tick at least one chat.'));
            }
            await (h.id ? api.put(`/api/webhooks/${encodeURIComponent(h.id)}`, body) : api.post('/api/webhooks', body));
            showToast(i18nT('common.saved', 'Saved'), 'success', 1500);
            handle.close();
        });
    });
    sync();
}

async function remove(h, handle) {
    const ok = await confirmSheet({
        title: i18nTf('apps.remove_title', { name: h.name }, `Remove “${h.name}”?`),
        message: i18nT('hooks.remove_body', 'Nothing more is sent there, and its address is deleted from this server.'),
        confirmLabel: i18nT('apps.remove', 'Remove'),
        danger: true,
    });
    if (!ok) return;
    try {
        await api.delete(`/api/webhooks/${encodeURIComponent(h.id)}`);
        handle.close();
    } catch (e) {
        showToast(errMsg(e), 'error');
    }
}

export async function init() {
    card = document.getElementById('settings-card-hooks');
    if (!card) return;
    if (!card.dataset.wired) {
        card.dataset.wired = '1';
        card.addEventListener('click', (e) => {
            const d = e.target.closest('button')?.dataset;
            if (!d) return;
            if ('hkAdd' in d) pickKind();
            else if ('hkReload' in d) refresh();
            else if (d.hkEdit) edit(hooks.find((h) => h.id === d.hkEdit));
        });
        onLanguageChange(render);
        render();
    }
    await refresh();
}
