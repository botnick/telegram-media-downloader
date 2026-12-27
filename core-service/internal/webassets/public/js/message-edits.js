// The texts a saved message had before it was edited on Telegram
// (GET /api/chats/<id>/messages/<message>/edits), newest first, with what
// each edit took away and added.

import { api } from './api.js';
import { escapeHtml } from './utils.js';
import { openSheet } from './sheet.js';
import { t as i18nT, tf as i18nTf } from './i18n.js';

const MOST_WORDS = 1500; // comparing longer texts would hold up the page

function words(text) {
    if (typeof Intl.Segmenter === 'function') return [...new Intl.Segmenter(undefined, { granularity: 'word' }).segment(text)].map((s) => s.segment);
    return text.split(/(\s+)/).filter(Boolean);
}

/**
 * What changed between two texts: [{ kind: 'same' | 'gone' | 'new', text }].
 * null when they are too long to compare.
 */
export function diffWords(before, after) {
    const a = words(before);
    const b = words(after);
    let start = 0;
    while (start < a.length && start < b.length && a[start] === b[start]) start++;
    let end = 0;
    while (end < a.length - start && end < b.length - start && a[a.length - 1 - end] === b[b.length - 1 - end]) end++;
    const x = a.slice(start, a.length - end);
    const y = b.slice(start, b.length - end);
    if (x.length > MOST_WORDS || y.length > MOST_WORDS) return null;
    // Longest common run of words, from the back.
    const width = y.length + 1;
    const best = new Uint16Array((x.length + 1) * width);
    for (let i = x.length - 1; i >= 0; i--) {
        for (let j = y.length - 1; j >= 0; j--) {
            best[i * width + j] = x[i] === y[j] ? best[(i + 1) * width + j + 1] + 1 : Math.max(best[(i + 1) * width + j], best[i * width + j + 1]);
        }
    }
    const out = [];
    const put = (kind, text) => {
        if (!text) return;
        const last = out[out.length - 1];
        if (last?.kind === kind) last.text += text;
        else out.push({ kind, text });
    };
    put('same', a.slice(0, start).join(''));
    let i = 0;
    let j = 0;
    while (i < x.length || j < y.length) {
        if (i < x.length && j < y.length && x[i] === y[j]) {
            put('same', x[i++]);
            j++;
        } else if (i < x.length && (j >= y.length || best[(i + 1) * width + j] >= best[i * width + j + 1])) put('gone', x[i++]);
        else put('new', y[j++]);
    }
    put('same', end ? a.slice(-end).join('') : '');
    return out;
}

function changeHtml(before, after) {
    const parts = before == null ? null : diffWords(before, after);
    if (!parts) return escapeHtml(after);
    return parts.map(({ kind, text }) => (kind === 'same' ? escapeHtml(text) : kind === 'gone' ? `<del>${escapeHtml(text)}</del>` : `<ins>${escapeHtml(text)}</ins>`)).join('');
}

const when = (sec) => new Date(sec * 1000).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' });

export async function showEdits(groupId, messageId) {
    const box = document.createElement('div');
    box.className = 'me-box';
    box.innerHTML = `<p class="cd-help">${escapeHtml(i18nT('common.loading', 'Loading…'))}</p>`;
    openSheet({ title: i18nT('edits.title', 'Earlier texts'), content: box, size: 'md' });
    try {
        const { texts } = await api.get(`/api/chats/${encodeURIComponent(groupId)}/messages/${encodeURIComponent(messageId)}/edits`);
        const label = (i) => (i === texts.length - 1 ? i18nT('edits.now', 'Now') : i ? i18nTf('edits.version', { n: i + 1 }, `Version ${i + 1}`) : i18nT('edits.first', 'First saved text'));
        box.innerHTML = `<ol class="me-list">${texts
            .map((v, i) => `<li><p class="me-head"><strong>${escapeHtml(label(i))}</strong> <time datetime="${new Date(v.date * 1000).toISOString()}">${escapeHtml(when(v.date))}</time></p>
                <p class="me-text" dir="auto">${v.text ? changeHtml(texts[i - 1]?.text, v.text) : `<em>${escapeHtml(i18nT('edits.empty', 'The text was removed.'))}</em>`}</p></li>`)
            .reverse()
            .join('')}</ol>`;
    } catch (e) {
        box.innerHTML = `<p class="cd-help" role="alert">${escapeHtml(e?.data?.error || i18nT('messages.load_failed', 'Could not load messages'))}</p>`;
    }
}
