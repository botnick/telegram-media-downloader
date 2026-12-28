// Download rules of one chat (groups[].rules): the fields under "What to
// download" on the chat page, and the test that shows what the rules do with
// the chat's latest messages (POST /api/groups/<id>/rules/test).

import { api } from './api.js';
import { escapeHtml, formatBytes, formatCount, formatDuration } from './utils.js';
import { openSheet } from './sheet.js';
import { t as i18nT, tf as i18nTf } from './i18n.js';

const MB = 1024 * 1024;
const list = (v) => (Array.isArray(v) ? v : []);
const round = (n) => String(Math.round(n * 100) / 100);

/** "a, b, /x{1,2}/" → ['a', 'b', '/x{1,2}/']: a comma inside /…/ stays. */
export function splitWords(text) {
    const out = [];
    const re = /\s*(\/(?:\\.|[^/\\\n])+\/(?=\s*(?:[,\n]|$))|[^,\n]*)[ \t]*(?:[,\n]|$)/gy;
    while (re.lastIndex < text.length) {
        const m = re.exec(text);
        if (!m) break;
        const word = m[1].trim();
        if (word && !out.includes(word)) out.push(word);
    }
    return out;
}

/** One line that says which rules are on, '' when none are. */
export function rulesSummary(rules) {
    const r = rules || {};
    const parts = [];
    const span = (from, to, unit) => (from && to ? `${from}–${to} ${unit}` : from ? `≥ ${from} ${unit}` : `≤ ${to} ${unit}`);
    if (list(r.words).length) parts.push(list(r.words).slice(0, 3).join(', '));
    if (list(r.notWords).length) parts.push(i18nTf('chat.rules.sum_not', { words: list(r.notWords).slice(0, 3).join(', ') }, `not ${list(r.notWords).slice(0, 3).join(', ')}`));
    if (list(r.extensions).length) {
        const types = list(r.extensions).slice(0, 4).join(', ');
        parts.push(r.extensionMode === 'skip' ? i18nTf('chat.rules.sum_not', { words: types }, `not ${types}`) : types);
    }
    if (r.minSize || r.maxSize) parts.push(span(r.minSize && round(r.minSize / MB), r.maxSize && round(r.maxSize / MB), 'MB'));
    if (r.minSeconds || r.maxSeconds) parts.push(span(r.minSeconds && round(r.minSeconds / 60), r.maxSeconds && round(r.maxSeconds / 60), i18nT('chat.rules.minutes', 'min')));
    if (r.minReactions) parts.push(i18nTf('chat.rules.sum_reactions', { n: r.minReactions }, `≥ ${r.minReactions} reactions`));
    return parts.join(' · ');
}

const hintText = (rules) => rulesSummary(rules) || i18nT('chat.rules.none', 'Words, file types, size, length, reactions');

export function rulesHtml(rules) {
    const r = rules || {};
    const text = (id, label, value, placeholder, help) => `
        <div>
            <label class="cd-label" for="${id}">${escapeHtml(label)}</label>
            <input id="${id}" type="text" class="tg-input cd-input" autocomplete="off" autocapitalize="off" spellcheck="false" dir="auto" value="${escapeHtml(list(value).join(', '))}" placeholder="${escapeHtml(placeholder)}"${help ? ` aria-describedby="${help}"` : ''}>
        </div>`;
    const range = (id, label, low, high) => `
        <fieldset class="rulep-range">
            <legend class="cd-label">${escapeHtml(label)}</legend>
            <div>
                <input id="${id}-min" type="number" min="0" step="any" inputmode="decimal" class="tg-input cd-input" value="${low}" placeholder="${escapeHtml(i18nT('chat.rules.from', 'From'))}" aria-label="${escapeHtml(`${label}: ${i18nT('chat.rules.from', 'From')}`)}">
                <span aria-hidden="true">–</span>
                <input id="${id}-max" type="number" min="0" step="any" inputmode="decimal" class="tg-input cd-input" value="${high}" placeholder="${escapeHtml(i18nT('chat.rules.to', 'To'))}" aria-label="${escapeHtml(`${label}: ${i18nT('chat.rules.to', 'To')}`)}">
            </div>
        </fieldset>`;
    const shown = (v, unit) => (v ? round(v / unit) : '');
    return `
        <details class="cd-more" data-rules>
            <summary class="cd-more-summary">
                <span>${escapeHtml(i18nT('chat.rules.title', 'Rules'))}</span>
                <span class="cd-more-hint" data-rules-hint>${escapeHtml(hintText(r))}</span>
                <i class="ri-arrow-down-s-line cd-more-chevron" aria-hidden="true"></i>
            </summary>
            <div class="cd-more-body">
                ${text('rule-words', i18nT('chat.rules.words', 'Only with one of these words'), r.words, i18nT('chat.rules.words_example', 'episode, 1080p, #music'), 'rule-words-help')}
                ${text('rule-not-words', i18nT('chat.rules.not_words', 'Skip with one of these words'), r.notWords, i18nT('chat.rules.not_words_example', 'trailer, sample'), 'rule-words-help')}
                <p id="rule-words-help" class="cd-help">${escapeHtml(i18nT('chat.rules.words_help', 'Looks in the message and the file name. Put a comma between words. /…/ is a regular expression. An album is kept or skipped as a whole.'))}</p>
                <div>
                    <label class="cd-label" for="rule-types">${escapeHtml(i18nT('chat.rules.types', 'File types'))}</label>
                    <div class="rulep-types">
                        <select id="rule-types-mode" class="tg-input cd-input" aria-label="${escapeHtml(i18nT('chat.rules.types_mode', 'File type rule'))}">
                            <option value="only">${escapeHtml(i18nT('chat.rules.types_only', 'Only'))}</option>
                            <option value="skip" ${r.extensionMode === 'skip' ? 'selected' : ''}>${escapeHtml(i18nT('chat.rules.types_skip', 'All except'))}</option>
                        </select>
                        <input id="rule-types" type="text" class="tg-input cd-input" autocomplete="off" autocapitalize="off" spellcheck="false" value="${escapeHtml(list(r.extensions).join(', '))}" placeholder="mp4, mkv, zip">
                    </div>
                </div>
                <div class="rulep-ranges">
                    ${range('rule-size', i18nT('chat.rules.size', 'Size (MB)'), shown(r.minSize, MB), shown(r.maxSize, MB))}
                    ${range('rule-length', i18nT('chat.rules.length', 'Length (minutes)'), shown(r.minSeconds, 60), shown(r.maxSeconds, 60))}
                </div>
                <div>
                    <label class="cd-label" for="rule-reactions">${escapeHtml(i18nT('chat.rules.reactions', 'At least this many reactions'))}</label>
                    <input id="rule-reactions" type="number" min="0" step="1" inputmode="numeric" class="tg-input cd-input rulep-number" value="${r.minReactions || ''}" aria-describedby="rule-reactions-help">
                    <p id="rule-reactions-help" class="cd-help">${escapeHtml(i18nT('chat.rules.reactions_help', 'To take only the best of an older chat. Posts of the last two days always pass, because people are still reacting.'))}</p>
                </div>
                <p class="cd-fwd-warn hidden" data-rules-error role="alert"></p>
                <p class="cd-help">${escapeHtml(i18nT('chat.rules.scope', 'For new messages, backfills and forwarding. A link you send yourself is always downloaded.'))}</p>
                <div class="cd-actions">
                    <button type="button" class="tg-btn-secondary cd-action" data-rules-test>
                        <i class="ri-flask-line" aria-hidden="true"></i><span>${escapeHtml(i18nT('chat.rules.test', 'Test on the last 200 messages'))}</span>
                    </button>
                </div>
            </div>
        </details>`;
}

/**
 * The rules in the form, every key present so a later save replaces an
 * earlier one, or null while a range is upside down (the form says so).
 */
export function readRules() {
    const value = (id) => document.getElementById(id)?.value || '';
    const amount = (id, unit) => {
        const n = Number(value(id));
        return Number.isFinite(n) && n > 0 ? Math.round(n * unit) : null;
    };
    const rules = {
        words: splitWords(value('rule-words')),
        notWords: splitWords(value('rule-not-words')),
        extensions: value('rule-types').toLowerCase().split(/[\s,;]+/).map((x) => x.slice(x.lastIndexOf('.') + 1)).filter(Boolean),
        extensionMode: value('rule-types-mode') === 'skip' ? 'skip' : 'only',
        minSize: amount('rule-size-min', MB),
        maxSize: amount('rule-size-max', MB),
        minSeconds: amount('rule-length-min', 60),
        maxSeconds: amount('rule-length-max', 60),
        minReactions: amount('rule-reactions', 1),
    };
    let wrong = false;
    for (const [id, low, high] of [
        ['rule-size', rules.minSize, rules.maxSize],
        ['rule-length', rules.minSeconds, rules.maxSeconds],
    ]) {
        const bad = !!(low && high && low > high);
        wrong ||= bad;
        for (const end of ['min', 'max']) document.getElementById(`${id}-${end}`)?.setAttribute('aria-invalid', String(bad));
    }
    const error = document.querySelector('[data-rules-error]');
    if (error) {
        error.classList.toggle('hidden', !wrong);
        error.textContent = wrong ? i18nT('chat.rules.range_wrong', '"From" is larger than "To", so this is not saved yet.') : '';
    }
    if (wrong) return null;
    const hint = document.querySelector('[data-rules-hint]');
    if (hint) hint.textContent = hintText(rules);
    return rules;
}

const REASONS = {
    type: () => i18nT('chat.rules.why.type', 'This kind of file is switched off'),
    size_limit: () => i18nT('chat.rules.why.size_limit', 'Above the size limit in Settings'),
    sender: () => i18nT('chat.rules.why.sender', 'Sender is not included'),
    topic: () => i18nT('chat.rules.why.topic', 'Topic is not included'),
    comments: () => i18nT('chat.rules.why.comments', 'Copy of a channel post'),
    words: () => i18nT('chat.rules.why.words', 'None of the words'),
    not_words: () => i18nT('chat.rules.why.not_words', 'Has a word to skip'),
    extension: () => i18nT('chat.rules.why.extension', 'File type'),
    size: () => i18nT('chat.rules.why.size', 'Size'),
    length: () => i18nT('chat.rules.why.length', 'Length'),
    reactions: () => i18nT('chat.rules.why.reactions', 'Too few reactions'),
    peer: () => i18nT('chat.rules.why.peer', 'Another of your servers has it'),
};
const KINDS = {
    photos: () => i18nT('group.filter.photos', 'Photos'),
    videos: () => i18nT('group.filter.videos', 'Videos'),
    audio: () => i18nT('group.filter.audio', 'Audio / Music'),
    voice: () => i18nT('group.filter.voice', 'Voice Messages'),
    gifs: () => i18nT('group.filter.gifs', 'GIFs'),
    stickers: () => i18nT('group.filter.stickers', 'Stickers'),
    files: () => i18nT('group.filter.files', 'Files / Documents'),
};

function itemHtml(item) {
    const date = new Date(item.date * 1000).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' });
    const facts = [formatBytes(item.size), item.durationMs ? formatDuration(item.durationMs / 1000) : '', item.reactions ? i18nTf('viewer.reactions', { n: formatCount(item.reactions) }, `${formatCount(item.reactions)} reactions`) : '', date].filter(Boolean).join(' · ');
    const verdict = item.pass ? i18nT('chat.rules.passes', 'Downloads') : REASONS[item.reason]?.() || i18nT('chat.rules.skips', 'Skipped');
    return `
        <li class="rulep-item" data-pass="${item.pass}">
            <i class="${item.pass ? 'ri-check-line' : 'ri-close-line'}" aria-hidden="true"></i>
            <div>
                <p class="rulep-name" dir="auto">${escapeHtml(item.name || KINDS[item.type]?.() || item.type)}</p>
                ${item.text ? `<p class="rulep-text" dir="auto">${escapeHtml(item.text)}</p>` : ''}
                <p class="rulep-facts">${escapeHtml(facts)}</p>
                <p class="rulep-why">${escapeHtml(verdict)}</p>
            </div>
        </li>`;
}

export async function openRulesTest(groupId, rules, filters) {
    const box = document.createElement('div');
    box.className = 'rulep-test';
    box.innerHTML = `<p class="cd-help" role="status">${escapeHtml(i18nT('chat.rules.testing', 'Reading the last 200 messages. Nothing is downloaded.'))}</p>`;
    openSheet({ title: i18nT('chat.rules.test_title', 'What these rules do'), content: box, size: 'lg' });
    let result;
    try {
        result = await api.post(`/api/groups/${encodeURIComponent(groupId)}/rules/test`, { rules, filters });
    } catch (e) {
        box.innerHTML = `<p class="cd-help" role="alert">${escapeHtml(e?.data?.error || e?.message || i18nT('messages.load_failed', 'Could not load messages'))}</p>`;
        return;
    }
    if (!result.media) {
        box.innerHTML = `<p class="cd-help" role="status">${escapeHtml(i18nTf('chat.rules.no_media', { scanned: result.scanned }, `No files in the last ${result.scanned} messages.`))}</p>`;
        return;
    }
    const skipped = result.media - result.passed;
    const views = [
        ['all', i18nTf('chat.rules.tab_all', { n: result.media }, `All ${result.media}`)],
        ['true', i18nTf('chat.rules.tab_pass', { n: result.passed }, `Downloads ${result.passed}`)],
        ['false', i18nTf('chat.rules.tab_skip', { n: skipped }, `Skipped ${skipped}`)],
    ];
    box.innerHTML = `
        <p class="rulep-sum" role="status">${escapeHtml(i18nTf('chat.rules.result', { passed: result.passed, media: result.media, scanned: result.scanned }, `${result.passed} of ${result.media} files in the last ${result.scanned} messages would be downloaded.`))}</p>
        <div class="gf-seg cd-seg" role="radiogroup" aria-label="${escapeHtml(i18nT('chat.rules.show', 'Show'))}">
            ${views.map(([v, label], i) => `<button type="button" role="radio" class="gf-seg-btn${i ? '' : ' active'}" aria-checked="${!i}" data-show="${v}">${escapeHtml(label)}</button>`).join('')}
        </div>
        <ul class="rulep-list">${result.items.map(itemHtml).join('')}</ul>`;
    box.addEventListener('click', (e) => {
        const tab = e.target.closest('[data-show]');
        if (!tab) return;
        for (const b of box.querySelectorAll('[data-show]')) {
            b.setAttribute('aria-checked', String(b === tab));
            b.classList.toggle('active', b === tab);
        }
        for (const li of box.querySelectorAll('.rulep-item')) li.hidden = tab.dataset.show !== 'all' && li.dataset.pass !== tab.dataset.show;
    });
}
