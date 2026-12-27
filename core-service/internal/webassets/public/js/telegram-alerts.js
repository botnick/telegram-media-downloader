// Settings → Telegram alerts: problems and a daily summary, sent by the
// operator's own bot (a message an account sends to itself never rings, and
// a signed-out account cannot send at all).
//
// Connecting takes two steps in a sheet: paste the BotFather token
// (POST /api/alerts/bot answers with a one-time t.me link), then press Start
// in Telegram while the page asks POST /api/alerts/link until it is found.
// Every other control saves itself with PUT /api/alerts.

import { api } from './api.js';
import { showToast, escapeHtml } from './utils.js';
import { openSheet, confirmSheet } from './sheet.js';
import { state } from './store.js';
import { cardHead, switchRow, fieldRow, actionRow, button } from './setting-rows.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';

const POLL_MS = 2500;
const EVENTS = [
    ['disk', 'Disk almost full or downloads paused'],
    ['account', 'A Telegram account was signed out'],
    ['monitor', 'Monitoring down for more than 10 minutes'],
    ['backup', 'Files that could not be backed up'],
    ['daily', 'Daily summary'],
    ['gone', 'Posts deleted on Telegram whose files are here'],
    ['unsent', 'Messages people take back'],
    ['automation', 'What automations did, if they are set to tell'],
];
const LANGS = [
    ['en', 'English'],
    ['th', 'ไทย'],
    ['id', 'Indonesia'],
    ['zh-CN', '简体中文'],
];

let card = null;
let status = null;
let failed = false;

function browserZone() {
    try {
        return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
    } catch {
        return 'UTC';
    }
}

function errMsg(e) {
    const text = {
        BAD_TOKEN: i18nT('alerts.err.token', 'Telegram does not accept this token. Copy it again from @BotFather.'),
        BOT_IN_USE: i18nT('alerts.err.in_use', 'Another program is already using this bot. Make a new bot just for these alerts.'),
        BOT_BLOCKED: i18nT('alerts.err.blocked', 'The bot cannot write to you. Open its chat in Telegram and press Start again.'),
        LINK_EXPIRED: i18nT('alerts.err.expired', 'The link has expired. Start again with the token.'),
        BAD_PASSWORD: i18nT('login.wrong', 'Invalid password'),
        TWO_STEP_REQUIRED: i18nT('login.code_lead', 'Enter the 6-digit code from your authenticator app.'),
        BAD_CODE: i18nT('twostep.err.code', 'Wrong code. Is the clock of your phone right?'),
        CODE_USED: i18nT('twostep.err.used', 'This code was already used. Wait for the next one.'),
        TOO_MANY_CODES: i18nT('twostep.err.many', 'Too many wrong codes. Try again in 15 minutes.'),
        NO_APP_HERE: i18nT('tgapp.need', 'Needs a dashboard address that starts with https://'),
        TELEGRAM_UNREACHABLE: i18nT('alerts.err.offline', 'Telegram cannot be reached from the server right now.'),
    }[e?.data?.code];
    return text || e?.data?.error || e?.message || i18nT('alerts.err.failed', 'Something went wrong.');
}

function render() {
    if (!card) return;
    const heading = cardHead({
        icon: 'ri-notification-3-line',
        title: i18nT('alerts.title', 'Telegram bot'),
        subtitle: i18nT('alerts.subtitle', 'Your own bot tells you when something needs you, saves what you send to it and finds files for you.'),
    });
    if (!status) {
        card.innerHTML =
            heading +
            (failed
                ? `<button type="button" class="tg-btn-secondary text-sm px-3 py-2 rounded-lg" data-al-reload>${escapeHtml(i18nT('alerts.reload', 'Could not load. Try again'))}</button>`
                : `<p class="cd-help">${escapeHtml(i18nT('common.loading', 'Loading…'))}</p>`);
        return;
    }
    if (!status.linked) {
        card.innerHTML = `${heading}
            <button type="button" class="tg-btn text-sm px-4 py-2 inline-flex items-center gap-2" data-al-connect>
                <i class="ri-telegram-line" aria-hidden="true"></i><span>${escapeHtml(i18nT('alerts.connect', 'Connect Telegram'))}</span>
            </button>`;
        return;
    }
    const bot = `@${status.botUsername}`;
    const connected = i18nTf('alerts.connected', { bot, name: status.chatName || '' }, `${bot} sends to ${status.chatName || ''}`);
    const last = status.lastSentAt
        ? i18nTf('alerts.last_sent', { date: new Date(status.lastSentAt).toLocaleString() }, `Last message: ${new Date(status.lastSentAt).toLocaleString()}`)
        : '';
    const problem = status.lastError
        ? `<div class="fb-banner fb-banner--error mb-3" role="alert"><i class="ri-error-warning-line" aria-hidden="true"></i><div class="min-w-0"><div>${escapeHtml(i18nT('alerts.undelivered', 'The last message was not delivered.'))}${status.waiting ? ` ${escapeHtml(i18nTf('alerts.waiting_n', { n: status.waiting }, `Waiting to be sent: ${status.waiting}`))}` : ''}</div><div class="text-xs">${escapeHtml(status.lastError)}</div></div></div>`
        : '';
    const saveHelp = status.canSave
        ? i18nTf('alerts.chat_help', { bot }, `Write a word to ${bot} and it sends you files from your library. Forward a post, a t.me link or a file to it and it is saved.`)
        : i18nT('alerts.save_group', 'Only works when the bot is connected to your own chat, not to a group.');
    const saveError = status.saveError
        ? `<div class="fb-banner fb-banner--error" role="alert"><i class="ri-error-warning-line" aria-hidden="true"></i><div class="min-w-0"><div>${escapeHtml(i18nT('alerts.save_problem', 'The bot’s messages cannot be read right now. Is another program using this bot?'))}</div><div class="text-xs">${escapeHtml(status.saveError)}</div></div></div>`
        : '';
    card.innerHTML = `${heading}${problem}
        <div class="st-list">
            ${actionRow(connected, escapeHtml(last), button('data-al-test', i18nT('alerts.test', 'Send a test')) + button('data-al-remove', i18nT('alerts.disconnect', 'Disconnect')))}
            ${switchRow('data-al-save', status.save, i18nT('alerts.chat', 'Chat with the bot'), { help: saveHelp, disabled: !status.canSave })}
            ${saveError}
            ${status.canSave ? fieldRow('al-address', i18nT('alerts.address', 'Dashboard address'), `<input id="al-address" type="url" inputmode="url" autocomplete="off" spellcheck="false" maxlength="300" placeholder="https://" class="tg-input st-field" value="${escapeHtml(status.address || '')}">`, { help: i18nT('alerts.address_help', 'For the bot’s “Open in dashboard” button') }) : ''}
            ${status.canSave ? switchRow('data-al-app', status.app, i18nT('tgapp.title', 'Open the dashboard in Telegram'), { help: status.canApp ? i18nT('tgapp.help', 'A button in the chat with the bot. Your Telegram account signs you in, without the password.') : i18nT('tgapp.need', 'Needs a dashboard address that starts with https://'), disabled: !status.canApp }) : ''}
            ${switchRow('data-al-enabled', status.enabled, i18nT('alerts.enabled', 'Send alerts'))}
        </div>
        <fieldset class="st-group" ${status.enabled ? '' : 'hidden'}>
            <legend>${escapeHtml(i18nT('alerts.events', 'Tell me about'))}</legend>
            <div class="st-list">
                ${EVENTS.map(([name, label]) => switchRow(`data-al-event="${name}"`, name === 'gone' || name === 'unsent' ? !!status.events?.[name] : status.events?.[name] !== false, i18nT(`alerts.event.${name}`, label))).join('')}
                ${fieldRow('al-disk', i18nT('alerts.disk_gb', 'Warn below (GB free)'), `<input id="al-disk" type="number" min="0" max="1048576" step="any" inputmode="decimal" class="tg-input st-field st-field--short" value="${escapeHtml(String(status.diskGB))}">`)}
                ${fieldRow('al-time', i18nT('alerts.daily_time', 'Summary time'), `<input id="al-time" type="time" required class="tg-input st-field st-field--short" value="${escapeHtml(status.dailyTime)}" aria-describedby="al-time-help">`, { help: status.timezone })}
                ${digestRow()}
                ${fieldRow('al-lang', i18nT('alerts.language', 'Message language'), `<select id="al-lang" class="tg-input st-field">${LANGS.map(([id, name]) => `<option value="${id}" ${id === status.lang ? 'selected' : ''}>${name}</option>`).join('')}</select>`)}
            </div>
        </fieldset>`;
}

// Chats the bot sums up at the summary time.
function digestRow() {
    const names = (status.digestChats || []).filter((c) => c.on).map((c) => c.name);
    const help = !state.assistant
        ? i18nT('digest.no_model', 'Needs a model: Settings → AI')
        : names.length
          ? names.slice(0, 3).join(', ') + (names.length > 3 ? ` +${names.length - 3}` : '')
          : i18nT('digest.help', 'What was said in the chats you choose, in a few lines');
    return actionRow(i18nT('digest.title', 'Summaries of chats'), escapeHtml(help), button('data-al-digests', i18nT('digest.choose', 'Choose chats')));
}

function openDigests() {
    const box = document.createElement('div');
    const chats = status.digestChats || [];
    box.innerHTML = chats.length
        ? `<p class="cd-help">${escapeHtml(i18nT('digest.sheet', 'Once a day at the summary time, one message for each chat, with links to what was said. A quiet chat sends none.'))}</p>
           <div class="st-list">${chats.map((c) => switchRow(`data-al-digest="${escapeHtml(c.id)}"`, c.on, c.name)).join('')}</div>`
        : `<p class="cd-help">${escapeHtml(i18nT('digest.none', 'No chat keeps its messages yet. Switch on “Save all messages” in the settings of a chat first.'))}</p>`;
    box.addEventListener('change', async (e) => {
        const id = e.target.dataset.alDigest;
        const on = e.target.checked;
        try {
            await api.put('/api/alerts', { digests: { [id]: on } });
        } catch (err) {
            e.target.checked = !on;
            showToast(errMsg(err), 'error');
        }
    });
    openSheet({ title: i18nT('digest.title', 'Summaries of chats'), content: box, size: 'sm', onClose: refresh });
}

async function refresh() {
    try {
        status = await api.get('/api/alerts');
        failed = false;
    } catch {
        failed = !status;
    }
    render();
}

/** Re-render without losing the control the keyboard is on. */
function renderKeepingFocus() {
    const el = document.activeElement;
    const inside = card.contains(el);
    const selector = !inside
        ? ''
        : el.id
          ? `#${el.id}`
          : el.dataset.alEvent
            ? `[data-al-event="${el.dataset.alEvent}"]`
            : 'alEnabled' in el.dataset
              ? '[data-al-enabled]'
              : 'alApp' in el.dataset
                ? '[data-al-app]'
                : 'alSave' in el.dataset
                  ? '[data-al-save]'
                  : 'alTest' in el.dataset
                    ? '[data-al-test]'
                    : '';
    render();
    if (selector) card.querySelector(selector)?.focus({ preventScroll: true });
}

/** Where this browser opened the dashboard; no use to a phone when it is this computer only. */
const ownAddress = () => (/^(localhost|127\.|\[::1\])/.test(location.hostname) ? '' : location.origin);

async function save(patch) {
    try {
        status = { ...status, ...(await api.put('/api/alerts', patch)) };
        showToast(i18nT('common.saved', 'Saved'), 'success', 1500);
    } catch (e) {
        showToast(errMsg(e), 'error');
    }
    renderKeepingFocus();
}

function onChange(e) {
    const el = e.target;
    if ('alEnabled' in el.dataset) save({ enabled: el.checked });
    else if ('alSave' in el.dataset) save({ save: el.checked, ...(el.checked && !status.address && { address: ownAddress() }) });
    else if ('alApp' in el.dataset) setApp(el);
    else if (el.dataset.alEvent) save({ events: { [el.dataset.alEvent]: el.checked } });
    else if (el.id === 'al-disk') {
        const value = Number(el.value);
        if (el.value === '' || !el.checkValidity()) renderKeepingFocus();
        else save({ diskGB: value });
    } else if (el.id === 'al-time') {
        if (el.value) save({ dailyTime: el.value.slice(0, 5), timezone: browserZone() });
        else renderKeepingFocus();
    } else if (el.id === 'al-lang') save({ lang: el.value });
    else if (el.id === 'al-address') {
        if (el.checkValidity()) save({ address: el.value.trim() });
        else el.reportValidity();
    }
}

/** Later sign-ins need neither password nor code, so both are asked for now. */
async function setApp(el) {
    if (!el.checked) {
        try {
            status = { ...status, ...(await api.put('/api/alerts/app', { on: false })) };
            showToast(i18nT('common.saved', 'Saved'), 'success', 1500);
        } catch (e) {
            showToast(errMsg(e), 'error');
        }
        return renderKeepingFocus();
    }
    const twoStep = await api.get('/api/auth/two-step').then((r) => r.enabled).catch(() => false);
    const form = document.createElement('form');
    form.className = 'aw-form';
    form.noValidate = true;
    const field = (id, label, attrs) => `<div><label class="cd-label" for="${id}">${escapeHtml(label)}</label><input id="${id}" class="tg-input cd-input w-full" required ${attrs}></div>`;
    form.innerHTML = `<p class="aw-lead">${escapeHtml(i18nT('tgapp.lead', 'Whoever can use your Telegram account, or has the token of the bot, can then open the dashboard. Works in Telegram for phones and computers, not in Telegram Web.'))}</p>
        ${field('al-password', i18nT('twostep.password', 'Dashboard password'), 'type="password" autocomplete="current-password"')}
        ${twoStep ? field('al-code', i18nT('twostep.any_code', 'Code from the app, or a recovery code'), 'type="text" autocapitalize="characters" autocomplete="one-time-code" maxlength="16" spellcheck="false"') : ''}
        <div class="aw-error hidden" role="alert" data-al-error></div>
        <div class="aw-footer"><button type="button" class="aw-cancel" data-al-close>${escapeHtml(i18nT('common.cancel', 'Cancel'))}</button><button type="submit" class="tg-btn aw-primary">${escapeHtml(i18nT('tgapp.on', 'Switch on'))}</button></div>`;
    const handle = openSheet({ title: i18nT('tgapp.title', 'Open the dashboard in Telegram'), content: form, size: 'sm', onClose: render });
    setTimeout(() => form.querySelector('#al-password')?.focus(), 60);
    form.addEventListener('click', (e) => e.target.closest('[data-al-close]') && handle.close());
    form.addEventListener('submit', async (e) => {
        e.preventDefault();
        const go = form.querySelector('[type="submit"]');
        const problem = form.querySelector('[data-al-error]');
        if (go.disabled) return;
        const empty = [...form.querySelectorAll('input')].find((i) => !i.value.trim());
        if (empty) return empty.focus();
        go.disabled = true;
        problem.classList.add('hidden');
        try {
            status = { ...status, ...(await api.put('/api/alerts/app', { on: true, password: form.querySelector('#al-password').value, code: form.querySelector('#al-code')?.value })) };
            showToast(i18nT('tgapp.done', 'Done. The button is in the chat with the bot.'), 'success', 5000);
            handle.close();
        } catch (err) {
            problem.textContent = errMsg(err);
            problem.classList.remove('hidden');
        }
        go.disabled = false;
    });
}

async function test(button) {
    button.disabled = true;
    try {
        status = { ...status, ...(await api.post('/api/alerts/test', {})) };
        showToast(i18nT('alerts.test_sent', 'Sent. Check Telegram.'), 'success');
        render();
    } catch (e) {
        showToast(errMsg(e), 'error', 6000);
        await refresh();
    }
}

async function disconnect() {
    const ok = await confirmSheet({
        title: i18nT('alerts.disconnect_title', 'Disconnect the bot?'),
        message: i18nT('alerts.disconnect_body', 'No more alerts are sent, and the bot token is deleted from this server.'),
        confirmLabel: i18nT('alerts.disconnect', 'Disconnect'),
        danger: true,
    });
    if (!ok) return;
    try {
        status = await api.delete('/api/alerts');
        render();
    } catch (e) {
        showToast(errMsg(e), 'error');
    }
}

function openConnect() {
    let timer = 0;
    let open = true;
    const box = document.createElement('form');
    box.className = 'aw-form';
    box.noValidate = true;
    const handle = openSheet({
        title: i18nT('alerts.connect', 'Connect Telegram'),
        content: box,
        size: 'sm',
        onClose: () => {
            open = false;
            clearTimeout(timer);
        },
    });
    const showError = (msg) => {
        const el = box.querySelector('[data-al-error]');
        el.textContent = msg || '';
        el.classList.toggle('hidden', !msg);
    };

    const askToken = (message = '') => {
        clearTimeout(timer);
        box.innerHTML = `
            <p class="cd-help">${escapeHtml(i18nT('alerts.step1', 'Alerts come from a bot of your own. In Telegram, open @BotFather, send /newbot and follow its questions. It answers with a token.'))}</p>
            <a class="cr-link text-sm" href="https://t.me/BotFather" target="_blank" rel="noopener noreferrer">${escapeHtml(i18nT('alerts.open_botfather', 'Open @BotFather'))}</a>
            <label class="cd-label" for="al-token">${escapeHtml(i18nT('alerts.token', 'Bot token'))}</label>
            <input id="al-token" type="text" class="tg-input aw-input" autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="123456789:AA…" data-lpignore="true" data-1p-ignore="true">
            <div class="aw-error hidden" role="alert" data-al-error></div>
            <div class="aw-footer">
                <button type="button" class="aw-cancel" data-al-close>${escapeHtml(i18nT('common.cancel', 'Cancel'))}</button>
                <button type="submit" class="tg-btn aw-primary" data-al-submit>${escapeHtml(i18nT('common.next', 'Next'))}</button>
            </div>`;
        if (message) showError(message);
        setTimeout(() => box.querySelector('#al-token')?.focus(), 30);
    };

    const askStart = (bot) => {
        box.innerHTML = `
            <p class="cd-help">${escapeHtml(i18nTf('alerts.step2', { bot: `@${bot.username}` }, `Open @${bot.username} with the button below and press Start in Telegram.`))}</p>
            <a class="tg-btn aw-primary al-open" href="${escapeHtml(bot.link)}" target="_blank" rel="noopener noreferrer"><i class="ri-telegram-line" aria-hidden="true"></i><span>${escapeHtml(i18nT('alerts.open_bot', 'Open the bot'))}</span></a>
            <p class="cd-help" role="status">${escapeHtml(i18nT('alerts.waiting', 'Waiting for you to press Start…'))}</p>
            <div class="aw-error hidden" role="alert" data-al-error></div>
            <div class="aw-footer"><button type="button" class="aw-cancel" data-al-close>${escapeHtml(i18nT('common.cancel', 'Cancel'))}</button></div>`;
        box.querySelector('.al-open').focus();
        const poll = async () => {
            try {
                const r = await api.post('/api/alerts/link', { lang: document.documentElement.lang, timezone: browserZone(), address: ownAddress() });
                if (r.linked) {
                    status = r;
                    render();
                    refresh();
                    if (open) handle.close();
                    showToast(i18nT('alerts.linked', 'Connected. A first message is on its way.'), 'success', 5000);
                    return;
                }
                if (open) showError('');
            } catch (e) {
                if (!open) return;
                const code = e?.data?.code;
                if (code === 'LINK_EXPIRED' || code === 'BAD_TOKEN' || code === 'BOT_IN_USE') return askToken(errMsg(e));
                showError(errMsg(e)); // offline for a moment: keep asking
            }
            if (open) timer = setTimeout(poll, POLL_MS);
        };
        timer = setTimeout(poll, POLL_MS);
    };

    box.addEventListener('click', (e) => {
        if (e.target.closest('[data-al-close]')) handle.close();
    });
    box.addEventListener('submit', async (e) => {
        e.preventDefault();
        const button = box.querySelector('[data-al-submit]');
        if (!button || button.disabled) return;
        const token = box.querySelector('#al-token').value.trim();
        if (!token) return showError(i18nT('alerts.err.empty', 'Paste the token first.'));
        button.disabled = true;
        showError('');
        try {
            const bot = await api.post('/api/alerts/bot', { token });
            if (open) askStart(bot);
        } catch (err) {
            button.disabled = false;
            showError(errMsg(err));
        }
    });
    askToken();
}

export async function init() {
    card = document.getElementById('settings-card-alerts');
    if (!card) return;
    if (!card.dataset.wired) {
        card.dataset.wired = '1';
        card.addEventListener('click', (e) => {
            const button = e.target.closest('button');
            if (!button) return;
            if ('alConnect' in button.dataset) openConnect();
            else if ('alTest' in button.dataset) test(button);
            else if ('alDigests' in button.dataset) openDigests();
            else if ('alRemove' in button.dataset) disconnect();
            else if ('alReload' in button.dataset) refresh();
        });
        card.addEventListener('change', onChange);
        onLanguageChange(() => render());
        render();
    }
    await refresh();
}
