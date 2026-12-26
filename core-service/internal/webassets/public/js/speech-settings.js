// Settings → Speech to text: the engine that turns videos and voice messages
// into text, and which files it gets. Any server with the OpenAI
// transcription API works; it is tried before it is saved
// (PUT /api/speech/engine). Every other control saves itself.

import { api } from './api.js';
import { ws } from './ws.js';
import { showToast, escapeHtml } from './utils.js';
import { openSheet, confirmSheet } from './sheet.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';

// What each kind of engine usually needs; every field can be changed.
const ENGINES = {
    own: { url: '', model: 'Systran/faster-whisper-large-v3', placeholder: 'http://speaches:8000' },
    openai: { url: 'https://api.openai.com/v1', model: 'gpt-transcribe' },
    groq: { url: 'https://api.groq.com/openai/v1', model: 'whisper-large-v3-turbo' },
};
const LANGUAGES = ['th', 'en', 'id', 'zh', 'ja', 'ko', 'vi', 'ms', 'hi', 'ar', 'ru', 'uk', 'es', 'pt', 'fr', 'de', 'it', 'tr'];
const REFRESH_MS = 3000;

let card = null;
let status = null;
let failed = false;
let timer = 0;

function errMsg(e) {
    const text = {
        BAD_URL: i18nT('speech.err.url', 'This is not a web address.'),
        NO_MODEL: i18nT('speech.err.model', 'Enter the name of the model.'),
        BAD_KEY: i18nT('speech.err.key', 'The engine does not accept this key.'),
        ENGINE_UNREACHABLE: i18nT('speech.err.offline', 'Nothing answers at this address. The server running this page must be able to reach it.'),
        ENGINE_SLOW: i18nT('speech.err.slow', 'The engine did not answer in time. It may still be loading the model: try again in a minute.'),
        NOT_AN_ENGINE: i18nT('speech.err.other', 'Something answers there, but it is not a transcription engine.'),
    }[e?.data?.code];
    const detail = e?.data?.error || e?.message || '';
    if (text) return text;
    return e?.data?.code === 'ENGINE_REFUSED' ? i18nTf('speech.err.refused', { error: detail }, `The engine refused: ${detail}`) : detail || i18nT('alerts.err.failed', 'Something went wrong.');
}

function languageName(code) {
    try {
        return new Intl.DisplayNames([document.documentElement.lang || 'en'], { type: 'language' }).of(code) || code;
    } catch {
        return code;
    }
}

const check = (name, on, label) =>
    `<label class="cd-topic-option"><input type="checkbox" class="cd-checkbox-input" data-sp-check="${name}" ${on ? 'checked' : ''}><span class="cd-checkbox-control" aria-hidden="true"><i class="ri-check-line"></i></span><span class="cd-topic-name">${escapeHtml(label)}</span></label>`;

function hours(seconds) {
    const h = seconds / 3600;
    return h >= 10 ? Math.round(h).toLocaleString() : h.toLocaleString(undefined, { maximumFractionDigits: 1 });
}

const host = () => {
    try {
        return new URL(status.url.includes('://') ? status.url : `http://${status.url}`).host;
    } catch {
        return status.url;
    }
};

function progressHtml() {
    const lines = [];
    if (status.current) {
        const p = status.current.progress;
        lines.push(`${i18nT('speech.working', 'Working on')} ${status.current.name || `#${status.current.id}`}${p >= 0 ? ` · ${p}%` : ''}`);
    }
    if (status.queued > (status.current ? 1 : 0)) lines.push(i18nTf('speech.queued', { n: status.queued.toLocaleString() }, `Asked for by hand: ${status.queued}`));
    lines.push(i18nTf('speech.done', { n: status.done.toLocaleString() }, `Files with text: ${status.done}`));
    if (status.failed) lines.push(i18nTf('speech.failed', { n: status.failed.toLocaleString() }, `Failed: ${status.failed}`));
    if (status.tooLong) lines.push(i18nTf('speech.too_long', { n: status.tooLong.toLocaleString() }, `Over the length limit: ${status.tooLong}`));
    return lines.map((l) => `<li>${escapeHtml(l)}</li>`).join('');
}

function olderHtml() {
    if (status.existing) {
        return `<p class="cd-help">${escapeHtml(i18nTf('speech.older_running', { n: status.left.toLocaleString() }, `Files still to do: ${status.left}`))}</p>
            <button type="button" class="tg-btn-secondary text-sm px-3 py-2 rounded-lg" data-sp-older="stop">${escapeHtml(i18nT('speech.older_stop', 'Stop'))}</button>`;
    }
    if (!status.left) return `<p class="cd-help">${escapeHtml(i18nT('speech.older_none', 'Every file has been done.'))}</p>`;
    return `<p class="cd-help">${escapeHtml(i18nTf('speech.older', { n: status.left.toLocaleString() }, `Files without text: ${status.left}`))}</p>
        <button type="button" class="tg-btn-secondary text-sm px-3 py-2 rounded-lg" data-sp-older="start">${escapeHtml(i18nT('speech.older_start', 'Make text for them'))}</button>`;
}

function render() {
    if (!card) return;
    const heading = `<h3 class="text-tg-text font-medium mb-2 flex items-center gap-2">
            <i class="ri-closed-captioning-line text-tg-blue" aria-hidden="true"></i>
            <span>${escapeHtml(i18nT('speech.title', 'Speech to text'))}</span>
        </h3>
        <p class="text-xs text-tg-textSecondary mb-3">${escapeHtml(i18nT('speech.subtitle', 'Read and search what is said in videos and voice messages.'))}</p>`;
    if (!status) {
        card.innerHTML =
            heading +
            (failed
                ? `<button type="button" class="tg-btn-secondary text-sm px-3 py-2 rounded-lg" data-sp-reload>${escapeHtml(i18nT('alerts.reload', 'Could not load. Try again'))}</button>`
                : `<p class="cd-help">${escapeHtml(i18nT('common.loading', 'Loading…'))}</p>`);
        return;
    }
    const noFfmpeg = status.ffmpeg ? '' : `<p class="sp-problem" role="alert">${escapeHtml(i18nT('speech.no_ffmpeg', 'ffmpeg is not installed on the server, so sound cannot be read.'))}</p>`;
    if (!status.connected) {
        card.innerHTML = `${heading}${noFfmpeg}
            <button type="button" class="tg-btn text-sm px-4 py-2" data-sp-connect>${escapeHtml(i18nT('speech.connect', 'Connect an engine'))}</button>`;
        return;
    }
    card.innerHTML = `${heading}${noFfmpeg}
        <div class="al-bot">
            <div class="min-w-0">
                <div class="al-bot-name">${escapeHtml(status.model)}</div>
                <p class="cd-help">${escapeHtml(host())} · ${escapeHtml(status.language ? languageName(status.language) : i18nT('speech.auto_language', 'Detect the language'))}</p>
            </div>
            <div class="al-bot-actions">
                <button type="button" class="tg-btn-secondary text-sm px-3 py-2 rounded-lg" data-sp-connect>${escapeHtml(i18nT('speech.change', 'Change'))}</button>
                <button type="button" class="tg-btn-secondary text-sm px-3 py-2 rounded-lg" data-sp-remove>${escapeHtml(i18nT('alerts.disconnect', 'Disconnect'))}</button>
            </div>
        </div>
        ${status.lastError ? `<p class="sp-problem" role="alert">${escapeHtml(i18nTf('speech.paused', { error: status.lastError }, `The engine does not work right now; it is tried again soon. ${status.lastError}`))}</p>` : ''}
        ${status.timed ? '' : `<p class="cd-help">${escapeHtml(i18nT('speech.untimed', 'This model gives no times, so the text comes in pieces of up to 20 seconds.'))}</p>`}
        <fieldset class="al-events">
            <legend class="cd-label">${escapeHtml(i18nT('speech.which', 'Which files'))}</legend>
            ${check('auto', status.auto, i18nT('speech.auto', 'Make text for new files as they arrive'))}
            ${check('audio', status.audio, i18nT('speech.audio', 'Voice messages and music'))}
            ${check('video', status.video, i18nT('speech.video', 'Videos'))}
        </fieldset>
        <div class="al-fields">
            <div>
                <label class="cd-label" for="sp-max">${escapeHtml(i18nT('speech.max', 'Skip files longer than (minutes)'))}</label>
                <input id="sp-max" type="number" min="0" max="100000" step="1" inputmode="numeric" required class="tg-input cd-input w-full" value="${status.maxMinutes}" aria-describedby="sp-max-help">
                <p class="cd-help" id="sp-max-help">${escapeHtml(i18nT('speech.max_help', '0 = no limit. In the viewer you can still ask for any file.'))}</p>
            </div>
            <div>
                <p class="cd-label">${escapeHtml(i18nT('speech.older_title', 'Files already here'))}</p>
                <div data-sp-older-box>${olderHtml()}</div>
            </div>
        </div>
        <ul class="sp-progress" data-sp-progress>${progressHtml()}</ul>`;
}

/** Re-render without losing the control the keyboard is on. */
function renderKeepingFocus() {
    const el = document.activeElement;
    let selector = '';
    if (card?.contains(el)) {
        if (el.id) {
            if (el.value !== el.defaultValue) return; // still being typed
            selector = `#${el.id}`;
        } else {
            const [name, value] = [...el.attributes].map((a) => [a.name, a.value]).find(([n]) => n.startsWith('data-sp-')) || [];
            if (name) selector = name === 'data-sp-older' ? '[data-sp-older]' : value ? `[${name}="${value}"]` : `[${name}]`;
        }
    }
    render();
    if (selector) card.querySelector(selector)?.focus({ preventScroll: true });
}

async function refresh() {
    clearTimeout(timer);
    timer = 0;
    try {
        status = await api.get('/api/speech');
        failed = false;
    } catch {
        failed = !status;
    }
    renderKeepingFocus();
}

async function save(patch) {
    try {
        status = await api.put('/api/speech', patch);
        showToast(i18nT('common.saved', 'Saved'), 'success', 1500);
    } catch (e) {
        showToast(errMsg(e), 'error');
    }
    document.activeElement?.id === 'sp-max' ? render() : renderKeepingFocus();
}

function onChange(e) {
    const el = e.target;
    if (el.dataset.spCheck) save({ [el.dataset.spCheck]: el.checked });
    else if (el.id === 'sp-max') {
        if (el.value === '' || !el.checkValidity()) render();
        else save({ maxMinutes: Number(el.value) });
    }
}

async function older(run) {
    if (run) {
        const ok = await confirmSheet({
            title: i18nT('speech.older_start', 'Make text for them'),
            message: [
                i18nTf('speech.confirm', { n: status.left.toLocaleString(), host: host() }, `The sound of ${status.left} files is sent to ${host()}.`),
                status.leftSeconds ? i18nTf('speech.confirm_length', { h: hours(status.leftSeconds) }, `Known length: ${hours(status.leftSeconds)} hours.`) : '',
                i18nT('speech.confirm_end', 'A cloud engine may charge for this. You can stop at any time.'),
            ]
                .filter(Boolean)
                .join(' '),
            confirmLabel: i18nT('speech.older_go', 'Start'),
        });
        if (!ok) return;
    }
    try {
        status = await api.post('/api/speech/existing', { run });
    } catch (e) {
        showToast(errMsg(e), 'error');
    }
    renderKeepingFocus();
}

async function disconnect() {
    const ok = await confirmSheet({
        title: i18nT('speech.disconnect_title', 'Disconnect the engine?'),
        message: i18nT('speech.disconnect_body', 'No more text is made, and the key is deleted from this server. The texts made so far stay.'),
        confirmLabel: i18nT('alerts.disconnect', 'Disconnect'),
        danger: true,
    });
    if (!ok) return;
    try {
        status = await api.delete('/api/speech');
        render();
    } catch (e) {
        showToast(errMsg(e), 'error');
    }
}

function openConnect() {
    const box = document.createElement('form');
    box.className = 'aw-form';
    box.noValidate = true;
    const lang = status.connected ? status.language : LANGUAGES.includes(document.documentElement.lang?.slice(0, 2)) ? document.documentElement.lang.slice(0, 2) : '';
    const codes = !lang || LANGUAGES.includes(lang) ? LANGUAGES : [lang, ...LANGUAGES];
    box.innerHTML = `
        <p class="cd-help">${escapeHtml(i18nT('speech.help', 'Use your own server, where the sound stays with you, or a cloud service, which receives the sound of your files.'))}</p>
        <div class="sp-engines">
            <button type="button" class="tg-btn-secondary" data-sp-engine="own">${escapeHtml(i18nT('speech.own', 'Own server'))}</button>
            <button type="button" class="tg-btn-secondary" data-sp-engine="openai">OpenAI</button>
            <button type="button" class="tg-btn-secondary" data-sp-engine="groq">Groq</button>
        </div>
        <label class="cd-label" for="sp-url">${escapeHtml(i18nT('speech.url', 'Address'))}</label>
        <input id="sp-url" type="url" class="tg-input aw-input" autocomplete="off" autocapitalize="off" spellcheck="false" placeholder="${ENGINES.own.placeholder}" value="${escapeHtml(status.url || '')}">
        <label class="cd-label" for="sp-key">${escapeHtml(i18nT('speech.key', 'API key'))}</label>
        <input id="sp-key" type="password" class="tg-input aw-input" autocomplete="new-password" data-lpignore="true" data-1p-ignore="true" placeholder="${escapeHtml(status.hasKey ? i18nT('speech.key_keep', 'Saved. Leave empty to keep it') : i18nT('speech.key_none', 'Empty if the engine needs none'))}">
        <label class="cd-label" for="sp-model">${escapeHtml(i18nT('speech.model', 'Model'))}</label>
        <input id="sp-model" type="text" class="tg-input aw-input" autocomplete="off" autocapitalize="off" spellcheck="false" value="${escapeHtml(status.model || ENGINES.own.model)}">
        <label class="cd-label" for="sp-lang">${escapeHtml(i18nT('speech.language', 'Language of the speech'))}</label>
        <select id="sp-lang" class="tg-input aw-input"><option value="">${escapeHtml(i18nT('speech.auto_language', 'Detect the language'))}</option>${codes.map((c) => `<option value="${c}" ${c === lang ? 'selected' : ''}>${escapeHtml(languageName(c))}</option>`).join('')}</select>
        <p class="cd-help">${escapeHtml(i18nT('speech.language_help', 'If almost everything is in one language, choose it: detecting often guesses wrong.'))}</p>
        <div class="aw-error hidden" role="alert" data-sp-error></div>
        <div class="aw-footer">
            <button type="button" class="aw-cancel" data-sp-close>${escapeHtml(i18nT('common.cancel', 'Cancel'))}</button>
            <button type="submit" class="tg-btn aw-primary" data-sp-submit>${escapeHtml(i18nT('speech.try', 'Try and save'))}</button>
        </div>`;
    const field = (id) => box.querySelector(`#sp-${id}`);
    const handle = openSheet({ title: i18nT('speech.connect', 'Connect an engine'), content: box, size: 'sm' });
    const showError = (msg) => {
        const el = box.querySelector('[data-sp-error]');
        el.textContent = msg || '';
        el.classList.toggle('hidden', !msg);
    };
    box.addEventListener('click', (e) => {
        if (e.target.closest('[data-sp-close]')) return handle.close();
        const preset = ENGINES[e.target.closest('[data-sp-engine]')?.dataset.spEngine];
        if (!preset) return;
        field('url').value = preset.url;
        field('model').value = preset.model;
        showError('');
        field(preset.url ? 'key' : 'url').focus();
    });
    box.addEventListener('submit', async (e) => {
        e.preventDefault();
        const submit = box.querySelector('[data-sp-submit]');
        if (submit.disabled) return;
        const body = { url: field('url').value.trim(), model: field('model').value.trim(), language: field('lang').value };
        if (field('key').value.trim()) body.key = field('key').value.trim();
        if (!body.url) return showError(i18nT('speech.err.url', 'This is not a web address.'));
        submit.disabled = true;
        submit.textContent = i18nT('speech.trying', 'Trying…');
        showError('');
        try {
            status = await api.put('/api/speech/engine', body, { timeoutMs: 100000 });
            render();
            handle.close();
            showToast(i18nT('speech.connected', 'Connected. The engine works.'), 'success');
        } catch (err) {
            showError(errMsg(err));
            submit.disabled = false;
            submit.textContent = i18nT('speech.try', 'Try and save');
        }
    });
    if (!status.url) setTimeout(() => field('url').focus(), 30);
}

function onProgress(m) {
    if (!status || !card?.offsetParent) return;
    status.current = m.current || null;
    const list = card.querySelector('[data-sp-progress]');
    if (list) list.innerHTML = progressHtml();
    timer ||= setTimeout(refresh, REFRESH_MS); // the counts, not on every step
}

export async function init() {
    card = document.getElementById('settings-card-speech');
    if (!card) return;
    if (!card.dataset.wired) {
        card.dataset.wired = '1';
        card.addEventListener('click', (e) => {
            const button = e.target.closest('button');
            if (!button) return;
            if ('spConnect' in button.dataset) openConnect();
            else if ('spRemove' in button.dataset) disconnect();
            else if ('spReload' in button.dataset) refresh();
            else if (button.dataset.spOlder) older(button.dataset.spOlder === 'start');
        });
        card.addEventListener('change', onChange);
        ws.on('speech_status', onProgress);
        onLanguageChange(() => render());
        render();
    }
    await refresh();
}
