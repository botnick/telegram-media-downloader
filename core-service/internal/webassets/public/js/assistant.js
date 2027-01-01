// Answers from a language model: read while they are written, shown with a
// link for every message they come from. Used by the search page (Ask) and by
// a conversation (Catch up). Settings → AI connects the models.

import { api } from './api.js';
import { escapeHtml, showToast } from './utils.js';
import { switchRow } from './setting-rows.js';
import { openSheet } from './sheet.js';
import { state } from './store.js';
import { navigate } from './router.js';
import { t as i18nT, tf as i18nTf } from './i18n.js';

export const zoneName = () => Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';

// Small models know a language better by its name than by its code.
export const languageName = (code = document.documentElement.lang || 'en') => {
    try {
        return new Intl.DisplayNames(['en'], { type: 'language' }).of(code);
    } catch {
        return 'English';
    }
};

/**
 * Asks and hands every event of the answer to `on`. Resolves when it is over;
 * rejects with a text for the person.
 */
export async function stream(url, body, on, signal) {
    let res;
    try {
        res = await fetch(url, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body), signal });
    } catch (e) {
        if (signal.aborted) return;
        throw new Error(i18nT('ai.err.lost', 'The connection to the server was lost.'));
    }
    if (!res.ok || !res.body) throw new Error((await res.json().catch(() => ({}))).error || i18nT('alerts.err.failed', 'Something went wrong.'));
    const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
    let held = '';
    let over = false;
    try {
        for (;;) {
            const { done, value } = await reader.read();
            if (done) break;
            held += value;
            const events = held.split('\n\n');
            held = events.pop();
            for (const line of events) {
                if (!line.startsWith('data: ')) continue;
                const event = JSON.parse(line.slice(6));
                if (event.type === 'error') throw new Error(problem(event.code));
                over ||= event.type === 'done';
                on(event);
            }
        }
    } catch (e) {
        if (signal.aborted) return;
        throw e;
    }
    if (!over && !signal.aborted) throw new Error(i18nT('ai.err.lost', 'The connection to the server was lost.'));
}

const problem = (code) =>
    ({
        NO_MODEL: i18nT('ai.err.none', 'No model is connected yet.'),
        BUSY: i18nT('ai.err.busy', 'No model can answer right now. The free allowance may be used up: try again later, or add another service in Settings → AI.'),
    })[code] || i18nT('alerts.err.failed', 'Something went wrong.');

/** The numbers an answer names, in order, each once. */
export const cited = (text) => [...new Set([...text.matchAll(/\[(\d+(?:\s*,\s*\d+)*)\]/g)].flatMap((m) => m[1].split(',').map(Number)))];

/**
 * An answer as HTML. Lines that start with a dash become a list; a number in
 * brackets becomes a link to its message, one that names nothing goes away.
 */
export function answerHtml(text, sources, hrefOf) {
    const order = cited(text).filter((n) => sources[n - 1]); // shown as 1, 2, 3…
    const inline = (line) =>
        escapeHtml(line)
            .replace(/\*\*(.+?)\*\*/g, '<strong>$1</strong>')
            .replace(/\s*\[(\d+(?:\s*,\s*\d+)*)\]/g, (_, list) =>
                list
                    .split(',')
                    .map(Number)
                    .filter((n) => sources[n - 1])
                    .map((n) => ` <a class="ai-ref" href="${escapeHtml(hrefOf(sources[n - 1]))}" data-ai-ref aria-label="${escapeHtml(i18nTf('ai.message_n', { n: order.indexOf(n) + 1 }, `Message ${order.indexOf(n) + 1}`))}">${order.indexOf(n) + 1}</a>`)
                    .join(''),
            );
    let html = '';
    let list = false;
    for (const line of text.split('\n')) {
        const item = line.match(/^\s*(?:[-*•]|\d+[.)])\s+(.*)$/);
        if (!!item !== list) html += item ? '<ul>' : '</ul>';
        list = !!item;
        if (item) html += `<li>${inline(item[1])}</li>`;
        else if (line.trim()) html += `<p>${inline(line)}</p>`;
    }
    return html + (list ? '</ul>' : '');
}

export const messageHref = (m) => `#/messages/${encodeURIComponent(m.groupId)}?msg=${m.id}`;

/** What to do when no model is connected. */
export const connectHtml = () =>
    `<div class="ai-off"><i class="ri-sparkling-2-line" aria-hidden="true"></i><p>${escapeHtml(i18nT('ai.off', 'Connect a model first. There is one that runs on this server, and services with a free allowance.'))}</p><button type="button" class="tg-btn text-sm px-4 py-2" data-ai-settings>${escapeHtml(i18nT('ai.open_settings', 'Open settings'))}</button></div>`;

export const openAISettings = () => navigate('#/settings/card-assistant');

/** Says so in a sheet when no model is connected; true when one is. */
export function assistantReady(title) {
    if (state.assistant) return true;
    const root = document.createElement('div');
    root.innerHTML = connectHtml();
    const sheet = openSheet({ title, content: root, size: 'lg' });
    root.querySelector('[data-ai-settings]').addEventListener('click', () => {
        sheet.close();
        openAISettings();
    });
    return false;
}

const waiting = (text) => `<p class="ai-wait"><span class="ai-dots" aria-hidden="true"><i></i><i></i><i></i></span>${escapeHtml(text)}</p>`;

/**
 * Asks and keeps `el` up to date while the answer is written. Returns
 * { text, sources, by, none } or null when it was stopped.
 */
export async function answerInto(el, url, body, signal, { hrefOf = messageHref, wait = '' } = {}) {
    const answer = { text: '', sources: [], by: '', none: false, from: 0, words: [] };
    let step = wait || i18nT('ai.searching', 'Looking through your messages…');
    let frame = 0;
    const paint = () => {
        frame = 0;
        el.innerHTML = answer.text ? `<div class="ai-text">${answerHtml(answer.text, answer.sources, hrefOf)}</div>` : waiting(step);
    };
    const soon = () => (frame ||= requestAnimationFrame(paint));
    paint();
    el.setAttribute('aria-busy', 'true');
    try {
        await stream(
            url,
            body,
            (event) => {
                if (event.type === 'step' && event.step === 'read') step = i18nTf('ai.reading', { part: event.part, of: event.of }, `Reading part ${event.part} of ${event.of}…`);
                else if (event.type === 'sources') {
                    answer.sources = event.sources;
                    answer.words = event.words || [];
                    step = i18nT('ai.writing', 'Writing the answer…');
                } else if (event.type === 'text') answer.text += event.text;
                else if (event.type === 'again') answer.text = '';
                else if (event.type === 'from') answer.from = event.date;
                else if (event.type === 'done') Object.assign(answer, { by: event.by || '', none: !!event.none });
                soon();
            },
            signal,
        );
    } finally {
        cancelAnimationFrame(frame);
        el.removeAttribute('aria-busy');
    }
    if (signal.aborted) return null;
    paint();
    return answer;
}

// ---- Catch up: what a chat said since a time -----------------------------

const SINCE = [
    ['today', () => i18nT('ai.since.today', 'Today'), () => ({ from: new Date().setHours(0, 0, 0, 0) / 1000 })],
    ['day', () => i18nT('ai.since.day', '24 hours'), () => ({ from: Math.floor(Date.now() / 1000) - 86400 })],
    ['week', () => i18nT('ai.since.week', '7 days'), () => ({ from: Math.floor(Date.now() / 1000) - 7 * 86400 })],
    ['last', () => i18nT('ai.since.last', 'Last 200 messages'), () => ({ last: 200 })],
];

// The switch below a summary: the bot sends one of this chat every day.
async function dailyRow(box, groupId) {
    let bot;
    const show = () => {
        const help = bot.linked && bot.enabled ? i18nTf('digest.at', { time: bot.dailyTime }, `Your bot writes at ${bot.dailyTime} when something was said`) : i18nT('digest.no_bot', 'Connect a Telegram bot in the settings first.');
        box.innerHTML = switchRow('data-ai-daily', bot.digests.includes(groupId), i18nT('digest.every_day', 'Send me this every day'), { help, disabled: !bot.linked || !bot.enabled });
    };
    try {
        bot = await api.get('/api/alerts');
    } catch {
        return; // the summary itself works without it
    }
    show();
    box.addEventListener('change', async (e) => {
        try {
            bot = await api.put('/api/alerts', { digests: { [groupId]: e.target.checked } });
        } catch (err) {
            showToast(err?.data?.error || err.message, 'error');
        }
        show();
        box.querySelector('input').focus({ preventScroll: true });
    });
}

/** `kept`: the chat keeps its messages, so there will be some tomorrow. */
export function openCatchUp({ groupId, name, topic = 0, kept = false }) {
    if (!assistantReady(i18nT('ai.catch_up', 'Catch up'))) return;
    const root = document.createElement('div');
    let stop = new AbortController();
    const sheet = openSheet({ title: i18nT('ai.catch_up', 'Catch up'), content: root, size: 'lg', onClose: () => stop.abort() });
    root.innerHTML = `
        <p class="ai-chat">${escapeHtml(name)}</p>
        <div class="ai-since" role="group" aria-label="${escapeHtml(i18nT('ai.since', 'Since'))}">${SINCE.map(([id, label]) => `<button type="button" class="ai-chip" data-ai-since="${id}" aria-pressed="false">${escapeHtml(label())}</button>`).join('')}</div>
        <div class="ai-answer" aria-live="polite"></div>
        <p class="ai-foot"></p>
        <div class="st-list ai-daily"></div>`;
    if (kept && !topic) dailyRow(root.querySelector('.ai-daily'), groupId);
    const box = root.querySelector('.ai-answer');
    const foot = root.querySelector('.ai-foot');
    const run = async (id) => {
        stop.abort();
        const mine = (stop = new AbortController());
        for (const b of root.querySelectorAll('[data-ai-since]')) b.setAttribute('aria-pressed', String(b.dataset.aiSince === id));
        foot.textContent = '';
        const range = SINCE.find(([one]) => one === id)[2]();
        try {
            const answer = await answerInto(box, '/api/assistant/summary', { chat: groupId, topic, ...range, lang: languageName(), timezone: zoneName() }, mine.signal, { wait: i18nT('ai.reading_all', 'Reading the messages…') });
            if (!answer) return;
            if (answer.none) box.innerHTML = `<p class="ai-wait">${escapeHtml(i18nT('ai.nothing_since', 'No saved messages since then.'))}</p>`;
            foot.textContent = [answer.from ? i18nTf('ai.only_from', { date: new Date(answer.from * 1000).toLocaleString() }, `Many messages: only those from ${new Date(answer.from * 1000).toLocaleString()} on were read.`) : '', answer.by ? i18nTf('ai.by', { model: answer.by }, `By ${answer.by}. Check what matters: models make mistakes.`) : ''].filter(Boolean).join(' ');
        } catch (e) {
            box.innerHTML = `<p class="ai-problem" role="alert">${escapeHtml(e.message)}</p>`;
        }
    };
    root.addEventListener('click', (e) => {
        const since = e.target.closest('[data-ai-since]');
        if (since) return void run(since.dataset.aiSince);
        const ref = e.target.closest('[data-ai-ref]');
        if (!ref || e.ctrlKey || e.metaKey) return;
        e.preventDefault(); // closing the sheet steps back, which would undo the link
        sheet.close();
        navigate(ref.getAttribute('href'));
    });
    run('day');
}
