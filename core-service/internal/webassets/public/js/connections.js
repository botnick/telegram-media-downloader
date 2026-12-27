// Settings → Browser and apps: the button for Telegram in the browser, sharing
// from a phone, and the connections (API tokens) other programs use.

import { api } from './api.js';
import { escapeHtml, showToast, copyText, formatRelativeTime } from './utils.js';
import { openSheet, confirmSheet } from './sheet.js';
import { cardHead, actionRow, button } from './setting-rows.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';

let card = null;
let tokens = null;
let failed = false;

const scopes = () => ({
    save: i18nT('apps.scope.save', 'Save posts'),
    read: i18nT('apps.scope.read', 'Look at the library'),
    full: i18nT('apps.scope.full', 'Everything but settings and passwords'),
});
const errMsg = (e) => e?.data?.error || e?.message || i18nT('alerts.err.failed', 'Something went wrong.');
const link = (attrs, label) => `<a class="tg-btn-secondary st-button st-link" ${attrs}>${escapeHtml(label)}</a>`;

function listHtml() {
    if (!tokens) return failed ? button('data-ap-reload', i18nT('alerts.reload', 'Could not load. Try again')) : `<p class="cd-help">${escapeHtml(i18nT('common.loading', 'Loading…'))}</p>`;
    return tokens
        .map((k) => {
            const used = k.lastUsed ? i18nTf('apps.used', { when: formatRelativeTime(k.lastUsed) }, `last used: ${formatRelativeTime(k.lastUsed)}`) : i18nT('apps.unused', 'not used yet');
            return actionRow(k.name, escapeHtml(`${scopes()[k.scope]} · ${used}`), button(`data-ap-remove="${escapeHtml(k.id)}" aria-label="${escapeHtml(`${i18nT('apps.remove', 'Remove')}: ${k.name}`)}"`, i18nT('apps.remove', 'Remove')));
        })
        .join('');
}

function render() {
    if (!card) return;
    card.innerHTML = `${cardHead({
        icon: 'ri-puzzle-line',
        title: i18nT('apps.title', 'Browser and apps'),
        subtitle: i18nT('apps.subtitle', 'Save a post to this library straight from Telegram in the browser, a phone or a program of your own.'),
    })}
        <div class="st-list">
            ${actionRow(i18nT('apps.chrome', 'Chrome, Edge, Brave'), escapeHtml(i18nT('apps.chrome_help', 'A button on every post in Telegram Web, and one in the right-click menu.')), button('data-ap-chrome', i18nT('twostep.set_up', 'Set up')))}
            ${actionRow(i18nT('apps.others', 'Firefox, Safari and others'), escapeHtml(i18nT('apps.others_help', 'The same button through Tampermonkey, Violentmonkey or Userscripts.')), button('data-ap-script', i18nT('twostep.set_up', 'Set up')))}
            ${actionRow(i18nT('apps.plugin', 'exteraGram and AyuGram'), escapeHtml(i18nT('apps.plugin_help', 'Android: “Save to my server” in the menu of every message, private chats too.')), button('data-ap-plugin', i18nT('twostep.set_up', 'Set up')))}
            ${actionRow(i18nT('apps.phone', 'Phone'), escapeHtml(i18nT('apps.phone_help', 'Android: install this page as an app (needs HTTPS), then pick it in the share menu. iPhone: send the post to your bot, see Telegram bot.')), '')}
        </div>
        <section class="st-group">
            <h4>${escapeHtml(i18nT('apps.connections', 'Connections'))}</h4>
            <div class="st-list" data-ap-list>${listHtml()}</div>
            <button type="button" class="tg-btn-secondary st-button st-last" data-ap-new>${escapeHtml(i18nT('apps.new', 'New connection'))}</button>
        </section>`;
}

async function refresh() {
    try {
        tokens = (await api.get('/api/tokens')).tokens;
        failed = false;
    } catch {
        failed = !tokens;
    }
    const list = card?.querySelector('[data-ap-list]');
    if (list) list.innerHTML = listHtml();
}

async function copy(text) {
    (await copyText(text)) ? showToast(i18nT('maintenance.export.copied', 'Copied'), 'success', 1500) : showToast(i18nT('speech.copy_failed', 'Could not copy. Select the text instead.'), 'error');
}

/** A connection is the address of this server and its key in one line. */
const line = (token) => `${location.origin}/#${token}`;
const secret = (text) => `<div class="sp-command"><code tabindex="0">${escapeHtml(text)}</code>${button('data-ap-copy', i18nT('common.copy', 'Copy'))}</div>`;

function openNew() {
    const form = document.createElement('form');
    form.className = 'aw-form';
    form.innerHTML = `
        <div><label class="cd-label" for="ap-name">${escapeHtml(i18nT('apps.name', 'Name'))}</label>
            <input id="ap-name" type="text" maxlength="60" required autocomplete="off" class="tg-input cd-input w-full" placeholder="${escapeHtml(i18nT('apps.name_example', 'My script'))}"></div>
        <div><label class="cd-label" for="ap-scope">${escapeHtml(i18nT('apps.may', 'What it may do'))}</label>
            <select id="ap-scope" class="tg-input cd-input w-full">${Object.entries(scopes())
                .map(([value, label]) => `<option value="${value}">${escapeHtml(label)}</option>`)
                .join('')}</select></div>
        <div class="aw-error hidden" role="alert" data-ap-error></div>
        <div class="aw-footer"><button type="button" class="aw-cancel" data-ap-close>${escapeHtml(i18nT('common.cancel', 'Cancel'))}</button><button type="submit" class="tg-btn aw-primary">${escapeHtml(i18nT('apps.create', 'Create'))}</button></div>`;
    const handle = openSheet({ title: i18nT('apps.new', 'New connection'), content: form, size: 'sm', onClose: refresh });
    setTimeout(() => form.querySelector('#ap-name')?.focus(), 60);
    let made = '';
    form.addEventListener('click', (e) => {
        if (e.target.closest('[data-ap-close]')) handle.close();
        else if (e.target.closest('[data-ap-copy]')) copy(made);
    });
    form.addEventListener('submit', async (e) => {
        e.preventDefault();
        const go = form.querySelector('[type="submit"]');
        if (made || go.disabled) return;
        go.disabled = true;
        try {
            const scope = form.querySelector('#ap-scope').value;
            const r = await api.post('/api/tokens', { name: form.querySelector('#ap-name').value, scope });
            made = r.token;
            form.innerHTML = `<p class="aw-lead">${escapeHtml(i18nT('apps.key', 'This is its key. Copy it now, it is not shown again.'))}</p>${secret(made)}
                <p class="cd-help">${escapeHtml(i18nT('apps.key_help', 'Programs send it with every request as the header “Authorization: Bearer …”.'))}</p>
                <div class="aw-footer"><button type="button" class="tg-btn aw-primary" data-ap-close>${escapeHtml(i18nT('apps.done', 'Done'))}</button></div>`;
        } catch (err) {
            const box = form.querySelector('[data-ap-error]');
            box.textContent = errMsg(err);
            box.classList.remove('hidden');
            go.disabled = false;
        }
    });
}

/** Steps to install the button; the last one makes its connection. */
function openInstall(title, name, steps) {
    const box = document.createElement('div');
    box.className = 'aw-form';
    box.innerHTML = `<ol class="ap-steps">${steps.map((s) => `<li>${s}</li>`).join('')}<li><span>${escapeHtml(i18nT('apps.step.connect', 'Make its connection and paste it there:'))}</span><div data-ap-made>${button('data-ap-make', i18nT('apps.make', 'Make connection'))}</div></li></ol>
        <div class="aw-footer"><button type="button" class="tg-btn aw-primary" data-ap-close>${escapeHtml(i18nT('apps.done', 'Done'))}</button></div>`;
    const handle = openSheet({ title, content: box, size: 'sm', onClose: refresh });
    let made = '';
    box.addEventListener('click', async (e) => {
        const d = e.target.closest('button')?.dataset;
        if (!d) return;
        if ('apClose' in d) handle.close();
        else if ('apCopy' in d) copy(made);
        else if ('apMake' in d) {
            e.target.closest('button').disabled = true;
            try {
                made = line((await api.post('/api/tokens', { name, scope: 'save' })).token);
                box.querySelector('[data-ap-made]').innerHTML = secret(made);
                copy(made);
            } catch (err) {
                e.target.closest('button').disabled = false;
                showToast(errMsg(err), 'error');
            }
        }
    });
}

const words = (text) => `<span>${escapeHtml(text)}</span>`;

const setUpChrome = () =>
    openInstall(i18nT('apps.chrome', 'Chrome, Edge, Brave'), i18nT('apps.chrome_name', 'Browser button'), [
        `${words(i18nT('apps.step.download', 'Download the extension and unpack it into a folder that stays.'))}${link('href="/api/extension.zip" download', i18nT('twostep.download', 'Download'))}`,
        words(i18nT('apps.step.load', 'Open chrome://extensions, switch on Developer mode, press “Load unpacked” and choose the folder tgdl-extension.')),
        words(i18nT('apps.step.icon', 'Click the icon of the extension, next to the address bar.')),
    ]);

const setUpScript = () =>
    openInstall(i18nT('apps.others', 'Firefox, Safari and others'), i18nT('apps.script_name', 'Browser button (userscript)'), [
        words(i18nT('apps.step.manager', 'Install Tampermonkey or Violentmonkey, on Safari Userscripts.')),
        `${words(i18nT('apps.step.script', 'Add the script and confirm.'))}${link('href="/save.user.js" target="_blank" rel="noopener"', i18nT('apps.open_script', 'Open the script'))}`,
        words(i18nT('apps.step.press', 'Press the round button on a post in Telegram Web. It asks for the connection once.')),
    ]);

const setUpPlugin = () =>
    openInstall(i18nT('apps.plugin', 'exteraGram and AyuGram'), i18nT('apps.plugin_name', 'Telegram plugin'), [
        `${words(i18nT('apps.step.plugin', 'Download the plugin.'))}${link('href="/save.plugin" download="tgdl_save.plugin"', i18nT('twostep.download', 'Download'))}`,
        words(i18nT('apps.step.plugin_add', 'Send the file to your Saved Messages, tap it there and switch the plugin on.')),
        words(i18nT('apps.step.plugin_open', 'Open the settings of the plugin.')),
    ]);

async function remove(id) {
    const token = tokens.find((k) => k.id === id);
    const ok = await confirmSheet({
        title: i18nTf('apps.remove_title', { name: token.name }, `Remove “${token.name}”?`),
        message: i18nT('apps.remove_body', 'The program using it is locked out at once.'),
        confirmLabel: i18nT('apps.remove', 'Remove'),
        danger: true,
    });
    if (!ok) return;
    try {
        await api.delete(`/api/tokens/${encodeURIComponent(id)}`);
    } catch (e) {
        showToast(errMsg(e), 'error');
    }
    await refresh();
}

export async function init() {
    card = document.getElementById('settings-card-apps');
    if (!card) return;
    if (!card.dataset.wired) {
        card.dataset.wired = '1';
        card.addEventListener('click', (e) => {
            const d = e.target.closest('button')?.dataset;
            if (!d) return;
            if ('apChrome' in d) setUpChrome();
            else if ('apScript' in d) setUpScript();
            else if ('apPlugin' in d) setUpPlugin();
            else if ('apNew' in d) openNew();
            else if ('apReload' in d) refresh();
            else if (d.apRemove) remove(d.apRemove);
        });
        onLanguageChange(() => render());
        render();
    }
    await refresh();
}
