// Search over the saved messages of every chat (#/search, admin only)
// and over what is said in their videos and voice messages and shown in their
// pictures.
// GET /api/messages/search answers newest first; a written result opens its
// conversation centred on the message, a spoken or shown one the file at that second. The search lives in the address
// (?q=&chat=&from=&to=&show=), so Back returns to the same results.
// show=edited and show=deleted list what changed on Telegram, also without a
// word to look for.

import { api } from './api.js';
import { escapeHtml, createAvatar, formatBytes, formatDuration } from './utils.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';
import { getActiveRoute } from './router.js';
import { getGroupName, state } from './store.js';
import { getThumbUrl } from './media-url.js';
import { answerInto, cited, connectHtml, openAISettings, messageHref, zoneName } from './assistant.js';

const TYPE_DELAY_MS = 350;
const DAY = /^\d{4}-\d{2}-\d{2}$/;
const MIN_CHARS = 2;
const KIND_ICON = {
    photo: 'ri-image-line',
    video: 'ri-film-line',
    audio: 'ri-music-2-line',
    voice: 'ri-mic-line',
    document: 'ri-file-line',
    poll: 'ri-bar-chart-horizontal-line',
    location: 'ri-map-pin-line',
    contact: 'ri-contacts-line',
};

const SHOWS = ['', 'edited', 'deleted'];

let form = { q: '', chat: '', from: '', to: '', show: '' };
let result = null; // { key, messages, chats, total, terms, next, archived }
let failed = '';
let loading = false;
let moreFailed = false;
let seq = 0;
let timer = 0;
let scrollTop = 0;
let asking = null; // of the question under way: its AbortController
let asked = ''; // the question the page shows an answer to

const area = () => document.getElementById('content-area');
const root = () => document.getElementById('page-search');
const visible = () => !!root() && !root().classList.contains('hidden');
const keyOf = (f) => JSON.stringify([f.q, f.chat, f.from, f.to, f.show]);
// A word or a phrase long enough to look for.
const longEnough = (q) => q.split(/[\s"]+/).some((w) => Array.from(w).length >= MIN_CHARS);
const searchable = (f) => longEnough(f.q) || (!!f.show && !f.q);

/** The address of a search, for links from elsewhere. */
export function searchHref(f) {
    const params = new URLSearchParams();
    for (const [k, v] of Object.entries(f)) if (v) params.set(k, v);
    const query = params.toString();
    return `#/search${query ? `?${query}` : ''}`;
}

function daySeconds(value, plusDays = 0) {
    if (!DAY.test(value)) return '';
    const [y, m, d] = value.split('-').map(Number);
    return String(Math.floor(new Date(y, m - 1, d + plusDays).getTime() / 1000));
}

function requestUrl(before = '') {
    const params = new URLSearchParams({ q: form.q });
    if (form.chat) params.set('chat', form.chat);
    if (form.from) params.set('from', daySeconds(form.from));
    if (form.to) params.set('to', daySeconds(form.to, 1)); // that day included
    if (form.show) params.set('show', form.show);
    if (before) params.set('before', before);
    return `/api/messages/search?${params}`;
}

function when(sec) {
    const date = new Date(sec * 1000);
    const today = date.toDateString() === new Date().toDateString();
    return today
        ? date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
        : date.toLocaleDateString([], { year: 'numeric', month: 'short', day: 'numeric' });
}

/** Escaped text with every search term marked. */
export function highlight(text, terms) {
    const words = (terms || []).filter(Boolean).sort((a, b) => b.length - a.length);
    if (!words.length) return escapeHtml(text);
    const re = new RegExp(`(${words.map((w) => w.replace(/[.*+?^${}()|[\]\\/-]/g, '\\$&')).join('|')})`, 'gi');
    return String(text)
        .split(re)
        .map((part, i) => (i % 2 ? `<mark>${escapeHtml(part)}</mark>` : escapeHtml(part)))
        .join('');
}

// Where a row leads without the viewer: its message, or its chat's media.
const rowHref = (m) => ((m.speech || m.picture) && !m.archive ? `#/viewer/${encodeURIComponent(m.groupId)}` : `#/messages/${encodeURIComponent(m.groupId)}?msg=${m.id}`);

function rowHtml(m, index) {
    const chat = getGroupName(m.groupId);
    const sender = m.senderId === 'self' ? i18nT('messages.you', 'You') : m.senderName || '';
    const file = m.speech
        ? `<span class="ms-kind"><i class="ri-closed-captioning-line" aria-hidden="true"></i>${escapeHtml(i18nTf('search.spoken', { time: formatDuration(m.at / 1000 || 0) || '0:00' }, `Spoken at ${formatDuration(m.at / 1000 || 0) || '0:00'}`))} · ${escapeHtml(m.mediaName)}</span>`
        : m.picture
        ? `<span class="ms-kind"><i class="ri-character-recognition-line" aria-hidden="true"></i>${escapeHtml(m.fileType === 'videos' ? i18nTf('search.shown_at', { time: formatDuration(m.at / 1000 || 0) || '0:00' }, `On screen at ${formatDuration(m.at / 1000 || 0) || '0:00'}`) : i18nT('search.shown', 'In the picture'))} · ${escapeHtml(m.mediaName)}</span>`
        : m.mediaKind
        ? `<span class="ms-kind"><i class="${KIND_ICON[m.mediaKind] || 'ri-attachment-2'}" aria-hidden="true"></i>${escapeHtml(m.mediaName || (m.mediaKind === 'photo' ? i18nT('messages.kind.photo', 'Photo') : m.mediaKind === 'video' ? i18nT('messages.kind.video', 'Video') : i18nT('messages.kind.file', 'File')))}</span>`
        : '';
    return `<li><a class="ms-row" href="${rowHref(m)}"${(m.speech || m.picture) && m.path ? ` data-ms-file="${index}"` : ''}>
        ${createAvatar({ id: m.groupId, name: chat, size: 'md' })}
        <span class="ms-main">
            <span class="ms-head"><span class="ms-chat">${escapeHtml(chat)}</span><time datetime="${new Date((m.changedAt || m.date) * 1000).toISOString()}" title="${escapeHtml(new Date((m.changedAt || m.date) * 1000).toLocaleString())}">${escapeHtml(when(m.changedAt || m.date))}</time></span>
            ${m.earlier ? `<span class="ms-text ms-was"><del>${highlight(m.earlier, result.terms)}</del></span>` : ''}
            <span class="ms-text">${sender && sender !== chat ? `<span class="ms-sender">${highlight(sender, result.terms)}:</span> ` : ''}${highlight(m.snippet, result.terms)}</span>
            ${file || m.deleted ? `<span class="ms-foot">${file}${m.deleted ? `<span class="cv-deleted"><i class="ri-delete-bin-line" aria-hidden="true"></i> ${escapeHtml(i18nT('messages.deleted', 'deleted on Telegram'))}</span>` : ''}</span>` : ''}
        </span>
        ${m.fileId && m.fileType !== 'audio' ? `<span class="ms-thumb"><img src="${escapeHtml(getThumbUrl({ id: m.fileId }, 160))}" alt="" loading="lazy" onerror="this.parentNode.remove()">${m.fileType === 'videos' ? '<i class="ri-play-fill" aria-hidden="true"></i>' : ''}</span>` : ''}
    </a></li>`;
}

function note(icon, text) {
    return `<div class="ms-note"><i class="${icon}" aria-hidden="true"></i><p>${escapeHtml(text)}</p></div>`;
}

function resultsHtml() {
    if (asked) return result ? `<h3 class="ai-from">${escapeHtml(i18nT('ai.sources', 'Where it comes from'))}</h3><ol class="ms-list">${result.messages.map(rowHtml).join('')}</ol>` : '';
    if (failed) {
        return `${note('ri-error-warning-line', failed)}<div class="ms-more"><button type="button" class="tg-btn-secondary text-sm px-4 py-2" data-ms-retry>${escapeHtml(i18nT('tools.run.retry', 'Retry'))}</button></div>`;
    }
    if (!searchable(form)) {
        return note('ri-search-line', i18nT('search.hint', 'Type at least 2 characters. Words match in any order; put a phrase in "quotes" to match it exactly.'));
    }
    if (!result) return `<p class="ms-loading">${escapeHtml(i18nT('common.loading', 'Loading…'))}</p>`;
    if (!result.messages.length) {
        if (form.show && !form.q && result.archived !== false) {
            return form.show === 'edited'
                ? note('ri-history-line', i18nT('search.no_edited', 'No edits are saved here. From version 3.31 on, the text from before an edit is kept in chats with “Save all messages” on.'))
                : note('ri-delete-bin-line', i18nT('search.no_deleted', 'None of the saved messages was deleted on Telegram.'));
        }
        return result.archived === false
            ? note('ri-chat-off-line', i18nT('search.no_archive', 'No messages are saved yet. Turn on “Save all messages” in a chat’s settings; a history backfill adds its older messages.'))
            : note('ri-search-eye-line', i18nT('messages.no_results', 'No messages match.'));
    }
    return `<ol class="ms-list">${result.messages.map(rowHtml).join('')}</ol>
        ${result.next ? `<div class="ms-more">${moreFailed ? `<p class="ms-loading" role="alert">${escapeHtml(i18nT('messages.load_failed', 'Could not load messages'))}</p>` : ''}<button type="button" class="tg-btn-secondary text-sm px-4 py-2" data-ms-more ${loading ? 'disabled' : ''}>${escapeHtml(loading ? i18nT('common.loading', 'Loading…') : i18nT('search.more', 'Show more'))}</button></div>` : ''}`;
}

function chatOptions() {
    const chats = [...(result?.chats || [])];
    if (form.chat && !chats.some((c) => c.groupId === form.chat)) chats.push({ groupId: form.chat, count: 0 });
    return `<option value="">${escapeHtml(i18nT('search.all_chats', 'All chats'))}</option>${chats
        .map((c) => `<option value="${escapeHtml(c.groupId)}" ${c.groupId === form.chat ? 'selected' : ''}>${escapeHtml(getGroupName(c.groupId))} (${c.count.toLocaleString()})</option>`)
        .join('')}`;
}

// Only the parts that changed, so typing never loses the caret.
function paint() {
    const el = root();
    if (!el?.dataset.built) return;
    el.querySelector('[data-ms-results]').innerHTML = resultsHtml();
    el.querySelector('[data-ms-results]').setAttribute('aria-busy', String(loading));
    el.querySelector('[data-ms-chat]').innerHTML = chatOptions();
    el.querySelector('[data-ms-clear]').hidden = !form.q;
    let count = '';
    if (result && !failed && !asked && searchable(form)) {
        const n = form.chat ? (result.chats || []).find((c) => c.groupId === form.chat)?.count || 0 : result.total;
        count = n ? i18nTf('search.count', { n: n.toLocaleString() }, `Messages found: ${n}`) : '';
    }
    el.querySelector('[data-ms-count]').textContent = count;
}

function build() {
    const el = root();
    el.dataset.built = '1';
    el.className = `ms-page max-w-3xl mx-auto${el.classList.contains('hidden') ? ' hidden' : ''}`;
    const label = i18nT('search.placeholder', 'Search every saved message');
    el.innerHTML = `
        <form class="ms-bar" role="search">
            <div class="cv-search">
                <i class="ri-search-line" aria-hidden="true"></i>
                <input type="search" name="q" enterkeyhint="search" autocomplete="off" maxlength="300" placeholder="${escapeHtml(label)}" aria-label="${escapeHtml(label)}">
                <button type="button" class="cv-icon-btn" data-ms-clear hidden title="${escapeHtml(i18nT('messages.clear_search', 'Clear search'))}" aria-label="${escapeHtml(i18nT('messages.clear_search', 'Clear search'))}"><i class="ri-close-line" aria-hidden="true"></i></button>
                <button type="button" class="ai-ask" data-ms-ask title="${escapeHtml(i18nT('ai.ask_help', 'Ask in your own words and get an answer from your messages'))}"><i class="ri-sparkling-2-line" aria-hidden="true"></i><span>${escapeHtml(i18nT('ai.ask', 'Ask'))}</span></button>
            </div>
            <div class="ms-filters">
                <label class="ms-filter ms-filter-chat"><span>${escapeHtml(i18nT('search.chat', 'Chat'))}</span><select name="chat" class="tg-input" data-ms-chat></select></label>
                <label class="ms-filter ms-filter-show"><span>${escapeHtml(i18nT('search.show', 'Show'))}</span><select name="show" class="tg-input">
                    <option value="">${escapeHtml(i18nT('search.show_all', 'Every message'))}</option>
                    <option value="edited">${escapeHtml(i18nT('search.show_edited', 'Edited'))}</option>
                    <option value="deleted">${escapeHtml(i18nT('search.show_deleted', 'Deleted on Telegram'))}</option>
                </select></label>
                <label class="ms-filter"><span>${escapeHtml(i18nT('search.from', 'From'))}</span><input type="date" name="from" class="tg-input"></label>
                <label class="ms-filter"><span>${escapeHtml(i18nT('search.to', 'To'))}</span><input type="date" name="to" class="tg-input"></label>
            </div>
        </form>
        <div class="ai-answer" data-ms-answer aria-live="polite" hidden></div>
        <p class="ms-count" role="status" data-ms-count></p>
        <div data-ms-results></div>`;
    for (const name of ['q', 'from', 'to', 'show']) el.querySelector(`[name="${name}"]`).value = form[name];
}

// Ask: the words of the box are a question for a language model, which
// answers from the messages the server finds for it.
async function ask() {
    const box = root().querySelector('[data-ms-answer]');
    box.hidden = false;
    if (!state.assistant) {
        box.innerHTML = connectHtml();
        return;
    }
    if (!longEnough(form.q)) {
        box.innerHTML = `<p class="ai-wait">${escapeHtml(i18nT('ai.ask_hint', 'Write a question in the box, like “what is the Wi-Fi password of the beach house?”'))}</p>`;
        root().querySelector('[name="q"]').focus();
        return;
    }
    clearTimeout(timer);
    stopAsking();
    const mine = (asking = new AbortController());
    seq++;
    asked = form.q;
    box.hidden = false;
    result = null;
    failed = '';
    loading = false;
    paint();
    let problem = '';
    let answer = null;
    try {
        answer = await answerInto(box, '/api/assistant/ask', { q: asked, chat: form.chat, timezone: zoneName() }, mine.signal, { hrefOf: messageHref });
    } catch (e) {
        problem = e.message;
    }
    if (mine.signal.aborted) return;
    if (problem) box.innerHTML = `<p class="ai-problem" role="alert">${escapeHtml(problem)}</p>`;
    else if (answer.none) box.innerHTML = `<p class="ai-wait">${escapeHtml(i18nT('ai.nothing_found', 'Nothing in your saved messages and files fits this question.'))}</p>`;
    else {
        box.insertAdjacentHTML('beforeend', `<p class="ai-foot">${escapeHtml(i18nTf('ai.by', { model: answer.by }, `By ${answer.by}. Check what matters: models make mistakes.`))}</p>`);
        const used = cited(answer.text).map((n) => answer.sources[n - 1]).filter(Boolean);
        result = used.length ? { messages: used, terms: [], chats: [], key: '' } : null;
    }
    paint();
}

function stopAsking() {
    asking?.abort();
    asking = null;
    asked = '';
    const box = root()?.querySelector('[data-ms-answer]');
    if (box) {
        box.hidden = true;
        box.innerHTML = '';
    }
}

async function run() {
    clearTimeout(timer);
    stopAsking();
    const id = ++seq;
    failed = '';
    moreFailed = false;
    if (!searchable(form)) {
        result = null;
        loading = false;
        return paint();
    }
    loading = true;
    root()?.querySelector('[data-ms-results]')?.setAttribute('aria-busy', 'true');
    if (!result) paint();
    const key = keyOf(form);
    try {
        const r = await api.get(requestUrl());
        if (id !== seq) return;
        result = { ...r, key };
    } catch (e) {
        if (id !== seq) return;
        result = null;
        failed = e?.data?.error || e?.message || i18nT('messages.load_failed', 'Could not load messages');
    }
    loading = false;
    paint();
}

async function openFile(m) {
    const file = {
        id: m.fileId,
        name: m.mediaName,
        fullPath: m.path,
        type: m.fileType,
        size: m.size,
        sizeFormatted: m.size ? formatBytes(m.size) : '',
        modified: m.date * 1000,
        peer_id: 'self',
        groupId: m.groupId,
        groupName: getGroupName(m.groupId),
        messageId: m.archive ? m.id : 0,
        startAt: m.picture && m.fileType !== 'videos' ? undefined : (m.at || 0) / 1000,
        showText: m.picture ? 'shown' : 'said',
    };
    const Viewer = await import('./viewer.js');
    Viewer.openMediaViewerList([file], 0);
}

async function more() {
    if (loading || !result?.next) return;
    const id = ++seq;
    const count = result.messages.length;
    loading = true;
    moreFailed = false;
    paint();
    try {
        const r = await api.get(requestUrl(result.next));
        if (id !== seq) return;
        result.messages.push(...(r.messages || []));
        result.next = r.next;
    } catch {
        if (id !== seq) return;
        moreFailed = true;
    }
    loading = false;
    paint();
    // The button moved away: the keyboard goes on with the first new row.
    const rows = root().querySelectorAll('.ms-row');
    (moreFailed ? root().querySelector('[data-ms-more]') : rows[count])?.focus({ preventScroll: true });
}

function changed({ wait = 0 } = {}) {
    // Replaces the address in place: one history entry per visit, not per letter.
    history.replaceState(history.state, '', searchHref(form));
    clearTimeout(timer);
    if (wait) timer = setTimeout(run, wait);
    else run();
}

function wire() {
    const el = root();
    if (el.dataset.wired) return;
    el.dataset.wired = '1';
    area()?.addEventListener('scroll', () => visible() && (scrollTop = area().scrollTop), { passive: true });
    el.addEventListener('input', (e) => {
        if (e.target.name !== 'q') return;
        form.q = e.target.value.trim();
        el.querySelector('[data-ms-clear]').hidden = !e.target.value;
        if (result?.key !== keyOf(form) || failed) changed({ wait: TYPE_DELAY_MS });
    });
    el.addEventListener('change', (e) => {
        if (!['chat', 'from', 'to', 'show'].includes(e.target.name)) return;
        form[e.target.name] = e.target.value;
        changed();
    });
    el.addEventListener('submit', (e) => {
        e.preventDefault();
        changed();
        if (matchMedia('(pointer: coarse)').matches) document.activeElement?.blur(); // hides the keyboard
    });
    el.addEventListener('click', (e) => {
        const spoken = e.target.closest('[data-ms-file]');
        if (spoken && !e.ctrlKey && !e.metaKey && !e.shiftKey) {
            e.preventDefault();
            return void openFile(result.messages[Number(spoken.dataset.msFile)]);
        }
        if (e.target.closest('[data-ms-ask]')) return void ask();
        if (e.target.closest('[data-ai-settings]')) return void openAISettings();
        if (e.target.closest('[data-ms-more]')) return void more();
        if (e.target.closest('[data-ms-retry]')) return void run();
        if (e.target.closest('[data-ms-clear]')) {
            const input = el.querySelector('[name="q"]');
            input.value = '';
            form.q = '';
            changed();
            input.focus();
        }
    });
    onLanguageChange(() => {
        build();
        paint();
    });
}

export function showMessageSearch() {
    const query = getActiveRoute()?.query || {};
    const next = {
        q: String(query.q || '').trim(),
        chat: String(query.chat || ''),
        from: DAY.test(query.from || '') ? query.from : '',
        to: DAY.test(query.to || '') ? query.to : '',
        show: SHOWS.includes(query.show) ? query.show : '',
    };
    const same = result?.key === keyOf(next);
    form = next;
    wire();
    build();
    if (same) {
        const top = scrollTop;
        paint();
        requestAnimationFrame(() => visible() && area() && (area().scrollTop = top));
        return;
    }
    result = null;
    scrollTop = 0;
    paint();
    run();
    if (matchMedia('(pointer: fine)').matches || !form.q) root().querySelector('[name="q"]').focus({ preventScroll: true });
}
