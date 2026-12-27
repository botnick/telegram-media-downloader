// Settings → AI: which language models answer questions and sum up chats.
// One runs on this server (PUT /api/assistant); the others belong to services
// with a free allowance, or to any server that speaks the OpenAI form. A
// service is tried before it is saved (PUT /api/assistant/services/:id).

import { api } from './api.js';
import { ws } from './ws.js';
import { state } from './store.js';
import { showToast, escapeHtml } from './utils.js';
import { openSheet, confirmSheet } from './sheet.js';
import { cardHead, switchRow, actionRow, button } from './setting-rows.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';

const KEY_PAGE = {
    google: 'https://aistudio.google.com/api-keys',
    openrouter: 'https://openrouter.ai/settings/keys',
    groq: 'https://console.groq.com/keys',
    zai: 'https://z.ai/manage-apikey/apikey-list',
    cloudflare: 'https://dash.cloudflare.com/profile/api-tokens',
};

let card = null;
let status = null;
let failed = false;

const gigabytes = (bytes) => i18nTf('ai.gb', { n: (bytes / 1e9).toLocaleString(undefined, { maximumFractionDigits: 1 }) }, `${(bytes / 1e9).toFixed(1)} GB`);
const errMsg = (e) =>
    ({
        BAD_KEY: i18nT('ai.err.key', 'The service does not accept this key.'),
        BAD_URL: i18nT('speech.err.url', 'This is not a web address.'),
        BAD_ACCOUNT: i18nT('ai.err.account', 'The account ID has 32 letters and digits.'),
        UNREACHABLE: i18nT('ai.err.offline', 'Nothing answers there. The server running this page must be able to reach it.'),
    })[e?.data?.code] ||
    e?.data?.error ||
    e?.message ||
    i18nT('alerts.err.failed', 'Something went wrong.');

// What is free there, and what happens to what is sent.
const about = (id) =>
    ({
        google: i18nT('ai.about.google', 'Free without a card. Google may use what you send to improve its products, and people may read it.'),
        openrouter: i18nT('ai.about.openrouter', 'Free models without a card: 50 requests a day, 1,000 once you have ever bought $10 of credit. What happens to your text depends on who runs the model.'),
        groq: i18nT('ai.about.groq', 'Free without a card and very fast, for short questions. Normally keeps nothing; may keep text up to 30 days to look into faults and misuse.'),
        zai: i18nT('ai.about.zai', 'Two free models. Its terms allow it to improve its products with what you send, unless you use it as a business.'),
        cloudflare: i18nT('ai.about.cloudflare', 'A free allowance every day. Needs your account ID and a token for Workers AI.'),
        custom: i18nT('ai.about.custom', 'Ollama, LM Studio, a paid service: anything that speaks the OpenAI form.'),
    })[id];
const nameOf = (s) => (s.id === 'custom' ? i18nT('ai.custom', 'Another server') : s.name);

function progress() {
    const d = status.download;
    if (!d) return '';
    const p = d.total ? Math.floor((d.done / d.total) * 100) : 0;
    return i18nTf('ai.downloading', { p, size: gigabytes(d.total) }, `Downloading: ${p}% of ${gigabytes(d.total)}`);
}

function localRow() {
    const label = i18nT('ai.local', 'On this server');
    if (!status.models.length) return actionRow(label, escapeHtml(i18nT('ai.local_none', 'There is no built-in model for this kind of computer. A server with Ollama works too.')), '');
    const chosen = status.models.find((m) => m.pack === status.local);
    if (!chosen) return actionRow(label, escapeHtml(i18nT('ai.local_help', 'Nothing to sign up for, and nothing leaves this server. Slower than a service.')), button('data-ai-local', i18nT('ai.set_up', 'Set up')));
    const line = status.localReady ? chosen.name : progress() || i18nT('ai.download_waits', 'The download goes on soon.');
    const trouble = status.localProblem ? `<span class="ai-trouble">${escapeHtml(status.localProblem)}</span>` : '';
    return actionRow(label, `<span data-ai-progress>${escapeHtml(line)}</span>${trouble}`, button('data-ai-local', i18nT('speech.change', 'Change')));
}

function serviceRow(s) {
    if (!s.connected) return actionRow(nameOf(s), escapeHtml(about(s.id)), button(`data-ai-connect="${s.id}"`, i18nT('ai.connect', 'Connect')));
    const where = [s.id === 'custom' ? s.host : '', s.model].filter(Boolean).join(' · ');
    const trouble = s.problem ? `<span class="ai-trouble">${escapeHtml(i18nTf('ai.last_problem', { error: s.problem }, `Last problem: ${s.problem}`))}</span>` : '';
    return actionRow(nameOf(s), `<span><i class="ri-check-line ai-ok" aria-hidden="true"></i> ${escapeHtml(where)}</span>${trouble}`, button(`data-ai-connect="${s.id}"`, i18nT('speech.change', 'Change')));
}

function render() {
    if (status) state.assistant = status.on;
    if (!card) return;
    const heading = cardHead({
        icon: 'ri-sparkling-2-line',
        title: i18nT('ai.title', 'AI'),
        subtitle: i18nT('ai.subtitle', 'Ask your messages and files in your own words, and catch up on a chat you missed. Every answer shows the messages it comes from.'),
    });
    if (!status) {
        card.innerHTML = heading + (failed ? button('data-ai-reload', i18nT('alerts.reload', 'Could not load. Try again')) : `<p class="cd-help">${escapeHtml(i18nT('common.loading', 'Loading…'))}</p>`);
        return;
    }
    card.innerHTML = `${heading}
        <div class="st-list">
            ${localRow()}
            ${switchRow('data-ai-private', status.private, i18nT('ai.private', 'Only on this server'), { help: i18nT('ai.private_help', 'Never send anything to the services below.') })}
        </div>
        <h4 class="ai-group">${escapeHtml(i18nT('ai.services', 'Services'))}</h4>
        <div class="st-list${status.private ? ' ai-unused' : ''}">${status.services.map(serviceRow).join('')}</div>
        <p class="st-foot">${escapeHtml(i18nT('ai.foot', 'A question goes to the first service that can answer, and to the next one when its free allowance is used up. The messages needed for the answer are sent along.'))}</p>`;
}

function renderKeepingFocus() {
    const el = document.activeElement;
    const attr = card?.contains(el) && [...el.attributes].find((a) => a.name.startsWith('data-ai-'));
    render();
    if (attr) card.querySelector(attr.value ? `[${attr.name}="${attr.value}"]` : `[${attr.name}]`)?.focus({ preventScroll: true });
}

async function refresh() {
    try {
        status = await api.get('/api/assistant');
        failed = false;
    } catch {
        failed = !status;
    }
    renderKeepingFocus();
}

async function save(patch) {
    try {
        status = await api.put('/api/assistant', patch);
    } catch (e) {
        showToast(errMsg(e), 'error');
    }
    renderKeepingFocus();
}

function chooseLocal() {
    const root = document.createElement('div');
    const hints = { small: i18nT('ai.small', 'For most computers.'), better: i18nT('ai.better', 'Better answers, about half as fast.') };
    root.innerHTML = `
        <p class="cd-help">${escapeHtml(i18nT('ai.local_sheet', 'The model is downloaded once and is in memory only while it answers. Without a graphics card an answer takes from ten seconds to a few minutes.'))}</p>
        <div class="st-list">${status.models
            .map((m) => {
                const facts = i18nTf('ai.model_facts', { size: gigabytes(m.size), memory: gigabytes(m.memory) }, `Download ${gigabytes(m.size)}, needs ${gigabytes(m.memory)} of free memory.`);
                return actionRow(m.name, escapeHtml(`${hints[m.pack] || ''} ${facts}`), m.pack === status.local ? `<span class="ai-now">${escapeHtml(i18nT('ai.in_use', 'In use'))}</span>` : button(`data-ai-pick="${m.pack}"`, i18nT('ai.use', 'Use')));
            })
            .join('')}</div>
        ${status.local ? `<p class="ai-remove">${button('data-ai-pick=""', i18nT('ai.remove_local', 'Remove from this server'))}</p>` : ''}
        <p class="st-foot">${escapeHtml(i18nT('ai.local_credits', 'Gemma by Google (Apache 2.0), run by llama.cpp (MIT).'))}</p>`;
    const sheet = openSheet({ title: i18nT('ai.local_title', 'Model on this server'), content: root, size: 'md' });
    root.addEventListener('click', (e) => {
        const pick = e.target.closest('[data-ai-pick]');
        if (!pick) return;
        sheet.close();
        save({ local: pick.dataset.aiPick });
    });
}

function connect(id) {
    const service = status.services.find((s) => s.id === id);
    const custom = id === 'custom';
    const root = document.createElement('form');
    const field = (name, label, attrs, help = '') => `<label class="ai-field"><span>${escapeHtml(label)}</span><input name="${name}" class="tg-input" ${attrs}>${help ? `<small>${help}</small>` : ''}</label>`;
    const keyHelp = custom
        ? escapeHtml(i18nT('ai.key_optional', 'Leave empty when the server asks for none.'))
        : `<a href="${KEY_PAGE[id]}" target="_blank" rel="noopener noreferrer" class="sp-link">${escapeHtml(i18nTf('ai.get_key', { name: service.name }, `Make a key at ${service.name}`))}</a>`;
    root.innerHTML = `
        <p class="cd-help">${escapeHtml(about(id))}</p>
        ${custom ? field('url', i18nT('ai.address', 'Address'), `type="text" inputmode="url" required placeholder="http://192.168.1.10:11434" value="${escapeHtml(service.url || '')}"`) : ''}
        ${id === 'cloudflare' ? field('account', i18nT('ai.account', 'Account ID'), `type="text" required value="${escapeHtml(service.account || '')}"`) : ''}
        ${field('key', i18nT('ai.key', 'Key'), `type="password" autocomplete="off" ${custom || service.connected ? '' : 'required'} placeholder="${service.connected ? escapeHtml(i18nT('ai.key_kept', 'Saved. Leave empty to keep it.')) : ''}"`, keyHelp)}
        ${field('model', i18nT('ai.model', 'Model'), `type="text" list="ai-models" autocomplete="off" value="${escapeHtml(service.chosen ? service.model : '')}" placeholder="${escapeHtml(custom ? '' : i18nT('ai.model_auto', 'Chosen for you'))}"`)}
        <datalist id="ai-models"></datalist>
        <p class="ai-problem" role="alert" hidden></p>
        <div class="ai-buttons">${service.connected ? `<button type="button" class="tg-btn-secondary text-sm px-4 py-2" data-ai-remove>${escapeHtml(i18nT('ai.disconnect', 'Disconnect'))}</button>` : ''}<button type="submit" class="tg-btn text-sm px-4 py-2">${escapeHtml(i18nT('ai.try_save', 'Try and save'))}</button></div>`;
    const sheet = openSheet({ title: nameOf(service), content: root, size: 'md' });
    const problem = root.querySelector('.ai-problem');
    const submit = root.querySelector('[type="submit"]');
    root.addEventListener('submit', async (e) => {
        e.preventDefault();
        const body = Object.fromEntries(new FormData(root));
        if (!body.key) delete body.key; // keeps the saved one
        problem.hidden = true;
        submit.disabled = true;
        submit.textContent = i18nT('ai.trying', 'Trying…');
        try {
            status = await api.put(`/api/assistant/services/${id}`, body);
            sheet.close();
            showToast(i18nTf('ai.connected', { name: nameOf(service) }, `${nameOf(service)} is connected.`), 'success');
            renderKeepingFocus();
            return;
        } catch (err) {
            const models = err?.data?.models;
            if (models) {
                root.querySelector('#ai-models').innerHTML = models.map((m) => `<option value="${escapeHtml(m)}">`).join('');
                root.elements.model.focus();
            }
            problem.textContent = models ? i18nTf('ai.choose_model', { models: models.slice(0, 8).join(', ') }, `Choose one of its models: ${models.slice(0, 8).join(', ')}`) : errMsg(err);
            problem.hidden = false;
        }
        submit.disabled = false;
        submit.textContent = i18nT('ai.try_save', 'Try and save');
    });
    root.querySelector('[data-ai-remove]')?.addEventListener('click', async () => {
        const ok = await confirmSheet({ title: i18nTf('ai.disconnect_title', { name: nameOf(service) }, `Disconnect ${nameOf(service)}?`), message: i18nT('ai.disconnect_body', 'The saved key is deleted here.'), confirmLabel: i18nT('ai.disconnect', 'Disconnect'), danger: true });
        if (!ok) return;
        try {
            status = await api.delete(`/api/assistant/services/${id}`);
            sheet.close();
        } catch (e) {
            showToast(errMsg(e), 'error');
        }
        renderKeepingFocus();
    });
}

function onProgress(m) {
    if (!status) return;
    const over = status.download && !m.download;
    status.download = m.download || null;
    const line = card?.querySelector('[data-ai-progress]');
    if (line && m.download) line.textContent = progress();
    if (over || !line) refresh();
}

export async function init() {
    card = document.getElementById('settings-card-assistant');
    if (!card) return;
    if (!card.dataset.wired) {
        card.dataset.wired = '1';
        card.addEventListener('click', (e) => {
            const pressed = e.target.closest('button');
            if (!pressed) return;
            if ('aiReload' in pressed.dataset) refresh();
            else if ('aiLocal' in pressed.dataset) chooseLocal();
            else if (pressed.dataset.aiConnect) connect(pressed.dataset.aiConnect);
        });
        card.addEventListener('change', (e) => 'aiPrivate' in e.target.dataset && save({ private: e.target.checked }));
        ws.on('assistant_status', onProgress);
        onLanguageChange(() => render());
        render();
    }
    await refresh();
}
