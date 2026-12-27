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
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';

const POLL_MS = 2500;
const EVENTS = [
    ['disk', 'Disk almost full or downloads paused'],
    ['account', 'A Telegram account was signed out'],
    ['monitor', 'Monitoring down for more than 10 minutes'],
    ['backup', 'Files that could not be backed up'],
    ['daily', 'Daily summary'],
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
        TELEGRAM_UNREACHABLE: i18nT('alerts.err.offline', 'Telegram cannot be reached from the server right now.'),
    }[e?.data?.code];
    return text || e?.data?.error || e?.message || i18nT('alerts.err.failed', 'Something went wrong.');
}

function check(name, on, label) {
    return `<label class="cd-topic-option"><input type="checkbox" class="cd-checkbox-input" data-al-event="${name}" ${on ? 'checked' : ''}><span class="cd-checkbox-control" aria-hidden="true"><i class="ri-check-line"></i></span><span class="cd-topic-name">${escapeHtml(label)}</span></label>`;
}

function render() {
    if (!card) return;
    const heading = `<h3 class="text-tg-text font-medium mb-2 flex items-center gap-2">
            <i class="ri-notification-3-line text-tg-blue" aria-hidden="true"></i>
            <span>${escapeHtml(i18nT('alerts.title', 'Telegram bot'))}</span>
        </h3>
        <p class="text-xs text-tg-textSecondary mb-3">${escapeHtml(i18nT('alerts.subtitle', 'Your own bot tells you when something needs you, and saves what you send to it.'))}</p>`;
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
    const off = status.enabled ? '' : 'disabled';
    card.innerHTML = `${heading}${problem}
        <div class="al-bot">
            <div class="min-w-0">
                <div class="al-bot-name">${escapeHtml(connected)}</div>
                ${last ? `<div class="cd-help">${escapeHtml(last)}</div>` : ''}
            </div>
            <div class="al-bot-actions">
                <button type="button" class="tg-btn-secondary text-xs px-3 py-1.5" data-al-test>${escapeHtml(i18nT('alerts.test', 'Send a test'))}</button>
                <button type="button" class="tg-btn-secondary text-xs px-3 py-1.5" data-al-remove>${escapeHtml(i18nT('alerts.disconnect', 'Disconnect'))}</button>
            </div>
        </div>
        <div class="al-save">
            <label class="cd-topic-option"><input type="checkbox" class="cd-checkbox-input" data-al-save ${status.save ? 'checked' : ''} ${status.canSave ? '' : 'disabled'} aria-describedby="al-save-help"><span class="cd-checkbox-control" aria-hidden="true"><i class="ri-check-line"></i></span><span class="cd-topic-name">${escapeHtml(i18nT('alerts.save', 'Save what I send to the bot'))}</span></label>
            <p class="cd-help" id="al-save-help">${escapeHtml(
                status.canSave
                    ? i18nTf('alerts.save_help', { bot }, `Forward a post to ${bot}, or send it a t.me link or a file. Your accounts download it, and the bot says when it is done.`)
                    : i18nT('alerts.save_group', 'Only works when the bot is connected to your own chat, not to a group.'),
            )}</p>
            ${status.saveError ? `<div class="fb-banner fb-banner--error" role="alert"><i class="ri-error-warning-line" aria-hidden="true"></i><div class="min-w-0"><div>${escapeHtml(i18nT('alerts.save_problem', 'The bot’s messages cannot be read right now. Is another program using this bot?'))}</div><div class="text-xs">${escapeHtml(status.saveError)}</div></div></div>` : ''}
        </div>
        <label class="cd-topic-option"><input type="checkbox" class="cd-checkbox-input" data-al-enabled ${status.enabled ? 'checked' : ''}><span class="cd-checkbox-control" aria-hidden="true"><i class="ri-check-line"></i></span><span class="cd-topic-name">${escapeHtml(i18nT('alerts.enabled', 'Send alerts'))}</span></label>
        <fieldset class="al-events" ${off}>
            <legend class="cd-label">${escapeHtml(i18nT('alerts.events', 'Tell me about'))}</legend>
            ${EVENTS.map(([name, label]) => check(name, status.events?.[name] !== false, i18nT(`alerts.event.${name}`, label))).join('')}
        </fieldset>
        <fieldset class="al-fields" ${off}>
            <div>
                <label class="cd-label" for="al-disk">${escapeHtml(i18nT('alerts.disk_gb', 'Warn below (GB free)'))}</label>
                <input id="al-disk" type="number" min="0" max="1048576" step="any" inputmode="decimal" class="tg-input cd-input w-full" value="${escapeHtml(String(status.diskGB))}">
            </div>
            <div>
                <label class="cd-label" for="al-time">${escapeHtml(i18nT('alerts.daily_time', 'Summary time'))}</label>
                <input id="al-time" type="time" required class="tg-input cd-input w-full" value="${escapeHtml(status.dailyTime)}" aria-describedby="al-zone">
                <p class="cd-help" id="al-zone">${escapeHtml(status.timezone)}</p>
            </div>
            <div>
                <label class="cd-label" for="al-lang">${escapeHtml(i18nT('alerts.language', 'Message language'))}</label>
                <select id="al-lang" class="tg-input cd-input w-full">${LANGS.map(([id, name]) => `<option value="${id}" ${id === status.lang ? 'selected' : ''}>${name}</option>`).join('')}</select>
            </div>
        </fieldset>`;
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
              : 'alSave' in el.dataset
                ? '[data-al-save]'
                : 'alTest' in el.dataset
                  ? '[data-al-test]'
                  : '';
    render();
    if (selector) card.querySelector(selector)?.focus({ preventScroll: true });
}

async function save(patch) {
    try {
        status = await api.put('/api/alerts', patch);
        showToast(i18nT('common.saved', 'Saved'), 'success', 1500);
    } catch (e) {
        showToast(errMsg(e), 'error');
    }
    renderKeepingFocus();
}

function onChange(e) {
    const el = e.target;
    if ('alEnabled' in el.dataset) save({ enabled: el.checked });
    else if ('alSave' in el.dataset) save({ save: el.checked });
    else if (el.dataset.alEvent) save({ events: { [el.dataset.alEvent]: el.checked } });
    else if (el.id === 'al-disk') {
        const value = Number(el.value);
        if (el.value === '' || !el.checkValidity()) renderKeepingFocus();
        else save({ diskGB: value });
    } else if (el.id === 'al-time') {
        if (el.value) save({ dailyTime: el.value.slice(0, 5), timezone: browserZone() });
        else renderKeepingFocus();
    } else if (el.id === 'al-lang') save({ lang: el.value });
}

async function test(button) {
    button.disabled = true;
    try {
        status = await api.post('/api/alerts/test', {});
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
                const r = await api.post('/api/alerts/link', { lang: document.documentElement.lang, timezone: browserZone() });
                if (r.linked) {
                    status = r;
                    render();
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
            else if ('alRemove' in button.dataset) disconnect();
            else if ('alReload' in button.dataset) refresh();
        });
        card.addEventListener('change', onChange);
        onLanguageChange(() => render());
        render();
    }
    await refresh();
}
