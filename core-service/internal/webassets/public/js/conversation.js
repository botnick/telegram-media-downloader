// Conversation view of the message archive (#126): a read-only,
// chronological page per chat (#/messages/<groupId>) built from
// GET /api/chats/:id/messages. Works without a Telegram connection: it
// reads only the local archive and the media catalog.

import { api } from './api.js';
import { escapeHtml, showToast } from './utils.js';
import { t as i18nT, tf as i18nTf } from './i18n.js';
import { navigate } from './router.js';
import { getThumbUrl } from './media-url.js';

let cur = null; // { groupId, name, messages, hasOlder, total, deleted, enabled, topics, q, topic }

function root() {
    let el = document.getElementById('page-messages');
    if (!el) {
        el = document.createElement('div');
        el.id = 'page-messages';
        el.className = 'hidden';
        document.getElementById('content-area')?.appendChild(el);
    }
    return el;
}

export function ensureContainer() {
    root();
}

const SAFE_URL = /^(https?:|tg:|mailto:)/i;

// Telegram entity offsets count UTF-16 code units, like JS strings, so the
// text is cut at every entity boundary and each piece wrapped in the
// entities covering it. Always valid HTML, even for overlapping entities.
export function renderText(text, entities) {
    if (!text) return '';
    const list = Array.isArray(entities) ? entities.filter((e) => e && e.l > 0) : [];
    if (!list.length) return linkify(escapeHtml(text));
    const cuts = new Set([0, text.length]);
    for (const e of list) {
        cuts.add(Math.max(0, Math.min(text.length, e.o)));
        cuts.add(Math.max(0, Math.min(text.length, e.o + e.l)));
    }
    const points = [...cuts].sort((a, b) => a - b);
    let html = '';
    for (let i = 0; i < points.length - 1; i++) {
        const from = points[i];
        const to = points[i + 1];
        let piece = escapeHtml(text.slice(from, to));
        const covering = list.filter((e) => e.o <= from && e.o + e.l >= to);
        for (const e of covering) {
            const whole = text.slice(e.o, e.o + e.l);
            switch (e.t) {
                case 'bold':
                    piece = `<strong>${piece}</strong>`;
                    break;
                case 'italic':
                    piece = `<em>${piece}</em>`;
                    break;
                case 'underline':
                    piece = `<u>${piece}</u>`;
                    break;
                case 'strike':
                    piece = `<s>${piece}</s>`;
                    break;
                case 'spoiler':
                    piece = `<span class="cv-spoiler" tabindex="0">${piece}</span>`;
                    break;
                case 'code':
                    piece = `<code>${piece}</code>`;
                    break;
                case 'pre':
                    piece = `<code class="cv-pre">${piece}</code>`;
                    break;
                case 'blockquote':
                    piece = `<span class="cv-quote">${piece}</span>`;
                    break;
                case 'text_url':
                    if (SAFE_URL.test(e.u || '')) {
                        piece = `<a href="${escapeHtml(e.u)}" target="_blank" rel="noopener noreferrer">${piece}</a>`;
                    }
                    break;
                case 'url': {
                    const href = /^[a-z]+:/i.test(whole) ? whole : `https://${whole}`;
                    if (SAFE_URL.test(href)) {
                        piece = `<a href="${escapeHtml(href)}" target="_blank" rel="noopener noreferrer">${piece}</a>`;
                    }
                    break;
                }
                case 'email':
                    piece = `<a href="mailto:${escapeHtml(whole)}">${piece}</a>`;
                    break;
                case 'mention':
                case 'mention_name':
                case 'hashtag':
                    piece = `<span class="cv-mention">${piece}</span>`;
                    break;
                default:
                    break;
            }
        }
        html += piece;
    }
    return html;
}

function linkify(escaped) {
    return escaped.replace(/https?:\/\/[^\s<]+/g, (u) => `<a href="${u}" target="_blank" rel="noopener noreferrer">${u}</a>`);
}

function fmtTime(sec) {
    return new Date(sec * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
}

function fmtDay(sec) {
    return new Date(sec * 1000).toLocaleDateString([], { year: 'numeric', month: 'long', day: 'numeric' });
}

function senderLabel(m) {
    if (m.senderId === 'self') return i18nT('messages.you', 'You');
    return m.senderName || m.postAuthor || m.senderId || '';
}

// A stable colour per sender, like Telegram's name colours.
function senderHue(id) {
    let h = 0;
    for (const c of String(id || '')) h = (h * 31 + c.charCodeAt(0)) % 360;
    return h;
}

function serviceLabel(m) {
    const s = m.service || {};
    const who = senderLabel(m);
    const title = s.title || '';
    const users = Array.isArray(s.users) ? s.users.filter(Boolean).join(', ') : '';
    switch (s.a) {
        case 'create':
            return i18nTf('messages.svc.create', { name: who, title }, `${who} created “${title}”`);
        case 'title':
            return i18nTf('messages.svc.title', { name: who, title }, `${who} changed the title to “${title}”`);
        case 'photo':
            return i18nTf('messages.svc.photo', { name: who }, `${who} changed the chat photo`);
        case 'photo_removed':
            return i18nTf('messages.svc.photo_removed', { name: who }, `${who} removed the chat photo`);
        case 'join':
            return users
                ? i18nTf('messages.svc.added', { name: who, users }, `${who} added ${users}`)
                : i18nTf('messages.svc.join', { name: who }, `${who} joined`);
        case 'leave':
            return i18nTf('messages.svc.leave', { name: users || who }, `${users || who} left`);
        case 'pin':
            return i18nTf('messages.svc.pin', { name: who }, `${who} pinned a message`);
        case 'topic_create':
            return i18nTf('messages.svc.topic_create', { name: who, title }, `${who} created the topic “${title}”`);
        case 'topic_edit':
            return i18nTf('messages.svc.topic_edit', { name: who, title }, `${who} edited the topic “${title}”`);
        case 'migrate':
            return i18nT('messages.svc.migrate', 'The group was upgraded to a supergroup');
        case 'call':
            return i18nT('messages.svc.call', 'Voice chat');
        case 'history_clear':
            return i18nT('messages.svc.history_clear', 'History was cleared');
        default:
            return i18nTf('messages.svc.other', { name: s.raw || '' }, `Service message ${s.raw || ''}`);
    }
}

const KIND_ICON = {
    images: 'ri-image-line',
    videos: 'ri-film-line',
    audio: 'ri-music-2-line',
    documents: 'ri-file-line',
    stickers: 'ri-emotion-line',
    gifs: 'ri-file-gif-line',
    photo: 'ri-image-line',
    video: 'ri-film-line',
    voice: 'ri-mic-line',
    document: 'ri-file-line',
    poll: 'ri-bar-chart-horizontal-line',
    location: 'ri-map-pin-line',
    contact: 'ri-contacts-line',
    dice: 'ri-dice-line',
};

function mediaHtml(m) {
    const parts = [];
    for (const f of m.media || []) {
        const visual = f.type === 'images' || f.type === 'videos' || f.type === 'gifs' || f.type === 'stickers';
        const offline = f.storage === 'missing';
        if (visual && !offline) {
            const thumb = getThumbUrl({ id: f.id }, 320);
            parts.push(`<button type="button" class="cv-thumb" data-cv-open="${f.id}" title="${escapeHtml(f.name)}">
                <img src="${escapeHtml(thumb)}" alt="" loading="lazy" onerror="this.closest('.cv-thumb').classList.add('is-broken')">
                ${f.type === 'videos' ? '<i class="ri-play-circle-fill cv-play" aria-hidden="true"></i>' : ''}
            </button>`);
        } else {
            parts.push(`<button type="button" class="cv-file" data-cv-open="${f.id}" ${offline ? 'disabled' : ''}>
                <i class="${KIND_ICON[f.type] || 'ri-file-line'}" aria-hidden="true"></i>
                <span class="cv-file-name">${escapeHtml(f.name || '')}</span>
                ${offline ? `<span class="cv-muted">${escapeHtml(i18nT('messages.file_missing', 'file removed'))}</span>` : ''}
            </button>`);
        }
    }
    if (!parts.length && m.mediaKind && m.mediaKind !== 'poll') {
        const label = {
            photo: i18nT('messages.kind.photo', 'Photo'),
            video: i18nT('messages.kind.video', 'Video'),
            location: i18nT('messages.kind.location', 'Location'),
            contact: i18nT('messages.kind.contact', 'Contact'),
            dice: i18nT('messages.kind.dice', 'Dice'),
        }[m.mediaKind] || i18nT('messages.kind.file', 'File');
        parts.push(`<span class="cv-file is-placeholder" title="${escapeHtml(i18nT('messages.not_downloaded_help', 'This media was not downloaded (filtered out, or the download is still pending).'))}">
            <i class="${KIND_ICON[m.mediaKind] || 'ri-attachment-2'}" aria-hidden="true"></i>
            <span class="cv-file-name">${escapeHtml(m.mediaName || label)}</span>
            <span class="cv-muted">${escapeHtml(i18nT('messages.not_downloaded', 'not downloaded'))}</span>
        </span>`);
    }
    return parts.length ? `<div class="cv-media">${parts.join('')}</div>` : '';
}

function bubbleHtml(m, showTopic) {
    const name = senderLabel(m);
    const hue = senderHue(m.senderId);
    const fwd = m.forward
        ? `<div class="cv-fwd"><i class="ri-share-forward-line" aria-hidden="true"></i> ${escapeHtml(
              i18nTf('messages.forwarded_from', { name: m.forward.name || m.forward.author || m.forward.id || '?' }, `Forwarded from ${m.forward.name || m.forward.id || '?'}`),
          )}</div>`
        : '';
    const reply = m.replyTo
        ? `<button type="button" class="cv-reply" data-cv-jump="${m.replyTo}">
              <span class="cv-reply-name">${escapeHtml(m.reply?.senderName || i18nT('messages.reply', 'Reply'))}</span>
              <span class="cv-reply-text">${escapeHtml(m.reply?.text || (m.reply ? `[${m.reply.mediaKind || '…'}]` : i18nT('messages.reply_unknown', 'a message not in the archive')))}</span>
           </button>`
        : '';
    const topic = showTopic && m.topicId ? `<span class="cv-topic">#${escapeHtml(topicName(m.topicId))}</span>` : '';
    const meta = [
        m.editDate ? escapeHtml(i18nT('messages.edited', 'edited')) : '',
        `<a class="cv-time" href="#m${m.id}" title="${escapeHtml(new Date(m.date * 1000).toLocaleString())} · #${m.id}">${fmtTime(m.date)}</a>`,
    ]
        .filter(Boolean)
        .join(' · ');
    return `<div class="cv-msg${m.deleted ? ' is-deleted' : ''}${m.senderId === 'self' ? ' is-out' : ''}" id="cv-m${m.id}" data-id="${m.id}">
        <div class="cv-bubble">
            <div class="cv-head"><span class="cv-name" style="--cv-hue:${hue}">${escapeHtml(name)}</span>${topic}</div>
            ${fwd}${reply}
            ${mediaHtml(m)}
            ${m.text ? `<div class="cv-text">${renderText(m.text, m.entities)}</div>` : ''}
            <div class="cv-meta">${
                m.deleted
                    ? `<span class="cv-deleted" title="${escapeHtml(i18nT('messages.deleted_help', 'Deleted on Telegram; kept in your archive.'))}"><i class="ri-delete-bin-line" aria-hidden="true"></i> ${escapeHtml(i18nT('messages.deleted', 'deleted on Telegram'))}</span> · `
                    : ''
            }${meta}</div>
        </div>
    </div>`;
}

function topicName(id) {
    const t = (cur?.topics || []).find((x) => Number(x.id) === Number(id));
    return t?.name || (Number(id) === 1 ? 'General' : String(id));
}

// Album parts (same groupedId) are shown as one bubble.
function mergeAlbums(list) {
    const out = [];
    for (const m of list) {
        const prev = out[out.length - 1];
        if (prev && m.groupedId && prev.groupedId === m.groupedId && !m.service && !prev.service) {
            prev.media = [...(prev.media || []), ...(m.media || [])];
            if (m.text && !prev.text) {
                prev.text = m.text;
                prev.entities = m.entities;
            }
            prev.deleted = prev.deleted || m.deleted;
            continue;
        }
        out.push({ ...m, media: [...(m.media || [])] });
    }
    return out;
}

function listHtml(messages) {
    const showTopic = !cur.topic && (cur.topics || []).length > 1;
    let day = '';
    let html = '';
    for (const m of mergeAlbums(messages)) {
        const d = fmtDay(m.date);
        if (d !== day) {
            day = d;
            html += `<div class="cv-day"><span>${escapeHtml(d)}</span></div>`;
        }
        html += m.service
            ? `<div class="cv-svc${m.deleted ? ' is-deleted' : ''}" id="cv-m${m.id}" data-id="${m.id}"><span>${escapeHtml(serviceLabel(m))}</span></div>`
            : bubbleHtml(m, showTopic);
    }
    return html;
}

function exportUrl(format) {
    return `/api/chats/${encodeURIComponent(cur.groupId)}/messages/export?format=${format}`;
}

function render() {
    const el = root();
    if (!cur) return;
    const summary = cur.total
        ? i18nTf(
              'messages.summary',
              { n: cur.total.toLocaleString(), deleted: (cur.deleted || 0).toLocaleString() },
              `${cur.total} messages · ${cur.deleted || 0} deleted on Telegram`,
          )
        : '';
    const topics = cur.topics || [];
    el.classList.add('cv-page');
    el.innerHTML = `
        <div class="cv-toolbar">
            <button type="button" class="cv-btn" data-cv-gallery><i class="ri-gallery-line" aria-hidden="true"></i><span>${escapeHtml(i18nT('messages.gallery', 'Gallery'))}</span></button>
            <form class="cv-search" data-cv-search role="search">
                <i class="ri-search-line" aria-hidden="true"></i>
                <input type="search" class="tg-input" name="q" value="${escapeHtml(cur.q || '')}" placeholder="${escapeHtml(i18nT('messages.search', 'Search messages'))}" aria-label="${escapeHtml(i18nT('messages.search', 'Search messages'))}">
            </form>
            ${
                topics.length > 1
                    ? `<select class="tg-input cv-topic-select" data-cv-topic aria-label="${escapeHtml(i18nT('messages.topic', 'Topic'))}">
                        <option value="">${escapeHtml(i18nT('messages.all_topics', 'All topics'))}</option>
                        ${topics.map((t) => `<option value="${t.id}" ${Number(cur.topic) === Number(t.id) ? 'selected' : ''}>${escapeHtml(t.name || (Number(t.id) === 1 ? 'General' : `#${t.id}`))}</option>`).join('')}
                       </select>`
                    : ''
            }
            <div class="cv-export">
                <a class="cv-btn" href="${exportUrl('html')}" download><i class="ri-file-code-line" aria-hidden="true"></i><span>HTML</span></a>
                <a class="cv-btn" href="${exportUrl('json')}" download><i class="ri-braces-line" aria-hidden="true"></i><span>JSON</span></a>
            </div>
        </div>
        ${summary ? `<p class="cv-summary">${escapeHtml(summary)}${cur.q ? ` · <button type="button" class="cr-link" data-cv-clear>${escapeHtml(i18nT('messages.clear_search', 'Clear search'))}</button>` : ''}</p>` : ''}
        ${
            !cur.enabled
                ? `<div class="cv-note"><i class="ri-information-line" aria-hidden="true"></i><span>${escapeHtml(i18nT('messages.off', 'Message archive is off for this chat. Turn on “Save all messages” in the chat settings to keep every message from now on; a history backfill fills in older ones.'))}</span>
                    <button type="button" class="cv-btn" data-cv-settings>${escapeHtml(i18nT('messages.open_settings', 'Chat settings'))}</button></div>`
                : ''
        }
        <div class="cv-list" data-cv-list>
            ${cur.hasOlder ? `<div class="cv-more"><button type="button" class="cv-btn" data-cv-older>${escapeHtml(i18nT('messages.older', 'Load older messages'))}</button></div>` : ''}
            ${
                cur.messages.length
                    ? listHtml(cur.messages)
                    : `<p class="cv-empty">${escapeHtml(
                          cur.q
                              ? i18nT('messages.no_results', 'No messages match.')
                              : cur.enabled
                                ? i18nT('messages.empty_on', 'No messages saved yet. New messages are saved while monitoring runs; run a history backfill for older ones.')
                                : i18nT('messages.empty_off', 'No saved messages.'),
                      )}</p>`
            }
        </div>`;
}

async function load({ before = 0 } = {}) {
    const params = new URLSearchParams({ limit: '80' });
    if (before) params.set('before', String(before));
    if (cur.q) params.set('q', cur.q);
    if (cur.topic) params.set('topic', String(cur.topic));
    const r = await api.get(`/api/chats/${encodeURIComponent(cur.groupId)}/messages?${params}`);
    return r;
}

async function refresh({ keepBottom = true } = {}) {
    try {
        const r = await load();
        Object.assign(cur, {
            messages: r.messages || [],
            hasOlder: !!r.hasOlder,
            total: r.total || 0,
            deleted: r.deleted || 0,
            enabled: !!r.enabled,
            topics: r.topics || [],
        });
    } catch (e) {
        showToast(e?.data?.error || e?.message || i18nT('messages.load_failed', 'Could not load messages'), 'error');
        cur.messages = [];
    }
    render();
    if (keepBottom) {
        const area = document.getElementById('content-area');
        if (area) area.scrollTop = area.scrollHeight;
    }
}

async function loadOlder() {
    const first = cur.messages[0];
    if (!first) return;
    const area = document.getElementById('content-area');
    const before = area ? area.scrollHeight - area.scrollTop : 0;
    try {
        const r = await load({ before: first.id });
        cur.messages = [...(r.messages || []), ...cur.messages];
        cur.hasOlder = !!r.hasOlder;
    } catch (e) {
        showToast(e?.data?.error || e?.message || i18nT('messages.load_failed', 'Could not load messages'), 'error');
        return;
    }
    render();
    if (area) area.scrollTop = area.scrollHeight - before;
}

async function openMedia(id) {
    const all = cur.messages.flatMap((m) => m.media || []);
    const f = all.find((x) => String(x.id) === String(id));
    if (!f) return;
    const Viewer = await import('./viewer.js');
    Viewer.openMediaViewerSingle({ id: f.id, name: f.name, fullPath: f.fullPath, type: f.type, size: f.size, peer_id: 'self' });
}

function jumpTo(id) {
    const el = document.getElementById(`cv-m${id}`);
    if (!el) {
        showToast(i18nT('messages.jump_unloaded', 'That message is further up: load older messages to reach it.'), 'info');
        return;
    }
    el.scrollIntoView({ block: 'center', behavior: 'smooth' });
    el.classList.add('is-flash');
    setTimeout(() => el.classList.remove('is-flash'), 1400);
}

let wired = false;
function wire() {
    if (wired) return;
    wired = true;
    const el = root();
    el.addEventListener('click', (e) => {
        if (!cur) return;
        const t = e.target;
        if (t.closest('[data-cv-older]')) return void loadOlder();
        if (t.closest('[data-cv-gallery]')) return void navigate(`#/viewer/${encodeURIComponent(cur.groupId)}`);
        if (t.closest('[data-cv-settings]')) return void navigate(`#/groups/${encodeURIComponent(cur.groupId)}`);
        if (t.closest('[data-cv-clear]')) {
            cur.q = '';
            return void refresh();
        }
        const open = t.closest('[data-cv-open]');
        if (open && !open.disabled) return void openMedia(open.dataset.cvOpen);
        const jump = t.closest('[data-cv-jump]');
        if (jump) return void jumpTo(jump.dataset.cvJump);
        const spoiler = t.closest('.cv-spoiler');
        if (spoiler) spoiler.classList.add('is-shown');
        const time = t.closest('.cv-time');
        if (time) {
            e.preventDefault();
            jumpTo(time.closest('[data-id]')?.dataset.id);
        }
    });
    el.addEventListener('submit', (e) => {
        const form = e.target.closest('[data-cv-search]');
        if (!form || !cur) return;
        e.preventDefault();
        cur.q = form.q.value.trim();
        refresh();
    });
    el.addEventListener('change', (e) => {
        if (!cur || !e.target.matches('[data-cv-topic]')) return;
        cur.topic = e.target.value ? Number(e.target.value) : 0;
        refresh();
    });
}

export async function showConversation({ groupId, name }) {
    root();
    wire();
    if (!cur || cur.groupId !== String(groupId)) {
        cur = { groupId: String(groupId), name, messages: [], hasOlder: false, total: 0, deleted: 0, enabled: false, topics: [], q: '', topic: 0 };
    }
    render();
    await refresh();
}
