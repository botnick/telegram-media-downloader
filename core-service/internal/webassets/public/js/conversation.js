// Conversation view of the message archive (#126): a read-only,
// chronological page per chat (#/messages/<groupId>) built from
// GET /api/chats/:id/messages. Works without a Telegram connection: it
// reads only the local archive and the media catalog.

import { api } from './api.js';
import { escapeHtml, showToast, formatBytes } from './utils.js';
import { state, getGroupName } from './store.js';
import { t as i18nT, tf as i18nTf } from './i18n.js';
import { navigate, getActiveRoute } from './router.js';
import { getThumbUrl } from './media-url.js';
import { showEdits } from './message-edits.js';
import { telegramTarget, telegramMenuItems, queueTelegramDownload } from './media-actions.js';
import { openActionMenu, closeTileMenu, actionMenuOwner } from './gallery-tile-menu.js';
import { assistantReady } from './assistant.js';
import { getOpenAt, getMarkSeen, loadDashboardPrefs } from './dashboard-prefs.js';
import { unseenCount, markReadTo, markUnseen, markChatSeen, keptUnseen } from './sidebar-unseen.js';
import { chatTranslated, setChatTranslated, targetLang, setTargetLang, languageChoices, translationOf, translateOne, screenTranslator } from './translate.js';

let cur = null; // { groupId, name, messages, hasOlder, hasNewer, total, deleted, enabled, topics, q, topic, firstDate, lastDate }
let busy = false; // a page fetch (older / newer / jump) is in flight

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

// A stable colour per sender from a few clearly different ones, like
// Telegram's name colours.
const SENDER_HUES = [205, 28, 145, 330, 265, 175, 4, 48];
function senderHue(id) {
    let h = 0;
    for (const c of String(id || '')) h = (h * 31 + c.charCodeAt(0)) >>> 0;
    return SENDER_HUES[h % SENDER_HUES.length];
}

// Thai and Lao write some vowels before the consonant: skip those.
function initial(name) {
    const chars = Array.from(String(name || '').trim());
    return (chars.find((c) => !/[\u0E40-\u0E44\u0EC0-\u0EC4]/.test(c)) || chars[0] || '?').toUpperCase();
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
            if (s.text) return s.text; // from an export made of web pages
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

// Media kinds the archive records that have no file to download.
const NO_FILE_KINDS = new Set(['poll', 'location', 'contact', 'dice', 'other']);
// Messages whose media was queued from this page and has not landed yet,
// as "groupId:messageId".
const queuedDownloads = new Set();
const qKey = (messageId, groupId = cur?.groupId) => `${groupId}:${Number(messageId)}`;

function dlButtonHtml(messageId, redownload = false) {
    const queued = queuedDownloads.has(qKey(messageId));
    const label = queued
        ? i18nT('media_actions.already_queued', 'Already waiting in the download queue')
        : redownload
          ? i18nT('media_actions.redownload', 'Redownload from Telegram')
          : i18nT('media_actions.download', 'Download from Telegram');
    return `<button type="button" class="cv-dl" data-cv-dl="${Number(messageId)}"${redownload ? ' data-cv-redl' : ''} title="${escapeHtml(label)}" aria-label="${escapeHtml(label)}">
        <i class="${queued ? 'ri-time-line' : 'ri-download-cloud-2-line'}" aria-hidden="true"></i></button>`;
}

function mediaHtml(m) {
    const parts = [];
    for (const f of m.media || []) {
        const visual = f.type === 'images' || f.type === 'videos' || f.type === 'gifs' || f.type === 'stickers';
        const offline = f.storage === 'missing';
        if (offline) {
            // The catalog entry lost its file: fetch it again from Telegram.
            parts.push(`<div class="cv-file is-placeholder">
                <i class="${KIND_ICON[f.type] || 'ri-file-line'}" aria-hidden="true"></i>
                <span class="cv-file-name">${escapeHtml(f.name || '')}</span>
                <span class="cv-muted">${escapeHtml(i18nT('messages.file_missing', 'file removed'))}</span>
                ${f.messageId > 0 ? dlButtonHtml(f.messageId, true) : ''}
            </div>`);
        } else if (visual) {
            const thumb = getThumbUrl({ id: f.id }, 320);
            parts.push(`<button type="button" class="cv-thumb" data-cv-open="${f.id}" title="${escapeHtml(f.name)}">
                <img src="${escapeHtml(thumb)}" alt="" loading="lazy" onerror="this.closest('.cv-thumb').classList.add('is-broken')">
                ${f.type === 'videos' ? '<i class="ri-play-fill cv-play" aria-hidden="true"></i>' : ''}
            </button>`);
        } else {
            parts.push(`<button type="button" class="cv-file" data-cv-open="${f.id}">
                <i class="${KIND_ICON[f.type] || 'ri-file-line'}" aria-hidden="true"></i>
                <span class="cv-file-name">${escapeHtml(f.name || '')}</span>
            </button>`);
        }
    }
    // Album parts whose media was never downloaded (#147).
    for (const p of m.pending || []) {
        parts.push(`<div class="cv-file is-placeholder" title="${escapeHtml(i18nT('messages.not_downloaded_help', 'This media was not downloaded (filtered out, or the download is still pending).'))}">
            <i class="${KIND_ICON[p.mediaKind] || 'ri-attachment-2'}" aria-hidden="true"></i>
            <span class="cv-file-name">${escapeHtml(p.mediaName || i18nT('messages.kind.file', 'File'))}</span>
            <span class="cv-muted">${escapeHtml(i18nT('messages.not_downloaded', 'not downloaded'))}</span>
            ${dlButtonHtml(p.messageId)}
        </div>`);
    }
    if (!parts.length && m.mediaKind) {
        const noFile = NO_FILE_KINDS.has(m.mediaKind);
        const label = {
            photo: i18nT('messages.kind.photo', 'Photo'),
            video: i18nT('messages.kind.video', 'Video'),
            location: i18nT('messages.kind.location', 'Location'),
            contact: i18nT('messages.kind.contact', 'Contact'),
            dice: i18nT('messages.kind.dice', 'Dice'),
            poll: i18nT('messages.kind.poll', 'Poll'),
        }[m.mediaKind] || i18nT('messages.kind.file', 'File');
        parts.push(`<div class="cv-file${noFile ? '' : ' is-placeholder'}"${noFile ? '' : ` title="${escapeHtml(i18nT('messages.not_downloaded_help', 'This media was not downloaded (filtered out, or the download is still pending).'))}"`}>
            <i class="${KIND_ICON[m.mediaKind] || 'ri-attachment-2'}" aria-hidden="true"></i>
            <span class="cv-file-name">${escapeHtml(m.mediaName || label)}</span>
            ${noFile ? '' : `<span class="cv-muted">${escapeHtml(i18nT('messages.not_downloaded', 'not downloaded'))}</span>${dlButtonHtml(m.id)}`}
        </div>`);
    }
    if (!parts.length) return '';
    // Only photos / videos: they fill the bubble edge to edge.
    const visual = parts.every((p) => p.startsWith('<button type="button" class="cv-thumb"'));
    return `<div class="cv-media${visual ? ' is-visual' : ''}" data-n="${Math.min(parts.length, 9)}">${parts.join('')}</div>`;
}

// The message whose text a bubble shows: in an album, the part that has one.
const textId = (m) => m.editsOf || m.id;

// Messages whose original a person asked to see again, and those translated
// one by one outside of a translated chat.
const flipped = new Set();
const single = new Set();

// The translation that belongs to a bubble now, also while its original shows.
function translationFor(m) {
    if (!m.text || !(cur.translated || single.has(textId(m)))) return null;
    const one = translationOf(cur.groupId, textId(m), m.text);
    return one && (one.busy || one.text) ? one : null;
}

function translatedHtml(m, text) {
    const html = linkify(escapeHtml(text));
    // Where the hidden words went is not known, so all of it stays hidden.
    return (Array.isArray(m.entities) ? m.entities : []).some((e) => e?.t === 'spoiler') ? `<span class="cv-spoiler" tabindex="0">${html}</span>` : html;
}

function bodyHtml(m) {
    const shown = translationFor(m);
    const text = shown?.text && !flipped.has(textId(m)) ? translatedHtml(m, shown.text) : renderText(m.text, m.entities);
    const meta = [
        m.edits
            ? `<button type="button" class="cv-edited" data-cv-edits="${m.editsOf || m.id}" title="${escapeHtml(i18nT('edits.title', 'Earlier texts'))}">${escapeHtml(i18nT('messages.edited', 'edited'))}</button>`
            : m.editDate
              ? escapeHtml(i18nT('messages.edited', 'edited'))
              : '',
        shown
            ? `<button type="button" class="cv-edited" data-cv-tr="${textId(m)}">${escapeHtml(shown.busy ? i18nT('tr.busy', 'translating…') : flipped.has(textId(m)) ? i18nT('tr.translation', 'translation') : i18nT('tr.original', 'original'))}</button>`
            : '',
        `<a class="cv-time" href="#m${m.id}" title="${escapeHtml(new Date(m.date * 1000).toLocaleString())} · #${m.id}">${fmtTime(m.date)}</a>`,
    ]
        .filter(Boolean)
        .join(' · ');
    return `<div class="cv-body">${m.text ? `<span class="cv-text" dir="auto">${text}</span>` : ''}<span class="cv-meta">${
        m.deleted
            ? `<span class="cv-deleted" title="${escapeHtml(i18nT('messages.deleted_help', 'Deleted on Telegram; kept in your archive.'))}"><i class="ri-delete-bin-line" aria-hidden="true"></i> ${escapeHtml(i18nT('messages.deleted', 'deleted on Telegram'))}</span> · `
            : ''
    }${meta}</span></div>`;
}

// ---- Translation (js/translate.js) ---------------------------------------

let translator = null; // of the chat, while it is translated
let viewObserver = null;
const inView = new Set(); // ids of the bubbles on screen

const bubbles = () => mergeAlbums(cur?.messages || []);

let repaint = new Set();
function translationChanged(id) {
    if (!repaint.size) requestAnimationFrame(paintTranslations);
    repaint.add(Number(id));
}
function paintTranslations() {
    const ids = repaint;
    repaint = new Set();
    if (!cur) return;
    const area = document.getElementById('content-area');
    const atEnd = area && area.scrollHeight - area.scrollTop - area.clientHeight < 40;
    for (const m of bubbles()) {
        if (!ids.has(textId(m))) continue;
        const body = msgEl(m.id)?.querySelector('.cv-body');
        if (body) body.outerHTML = bodyHtml(m);
    }
    if (atEnd) area.scrollTop = area.scrollHeight;
}

function stopTranslator() {
    translator?.stop();
    translator = null;
    viewObserver?.disconnect();
    viewObserver = null;
    inView.clear();
}

// Follows what is on screen while the chat is translated.
function watchView() {
    viewObserver?.disconnect();
    viewObserver = null;
    inView.clear();
    if (!cur.translated) return stopTranslator();
    const chat = cur.groupId;
    translator ||= screenTranslator(chat, {
        wanted: () =>
            cur?.groupId === chat
                ? bubbles()
                      .filter((m) => m.text && inView.has(String(m.id)))
                      .map((m) => ({ id: textId(m), text: m.text }))
                      .reverse()
                : [],
        changed: translationChanged,
        problem: (text) => {
            if (cur?.groupId !== chat) return;
            cur.trProblem = text;
            const bar = root().querySelector('[data-cv-tr-bar]');
            if (bar) bar.outerHTML = translateBarHtml();
        },
    });
    viewObserver = new IntersectionObserver(
        (entries) => {
            for (const e of entries) {
                if (e.isIntersecting) inView.add(e.target.dataset.id);
                else inView.delete(e.target.dataset.id);
            }
            translator?.poke();
        },
        { root: document.getElementById('content-area'), rootMargin: '200px 0px' },
    );
    for (const el of root().querySelectorAll('.cv-msg')) viewObserver.observe(el);
}

function translateChat(on) {
    if (on && !assistantReady(i18nT('tr.chat', 'Translate chat'))) return;
    setChatTranslated(cur.groupId, on);
    cur.translated = on;
    cur.trProblem = '';
    flipped.clear();
    single.clear();
    stopTranslator();
    render0();
}

function flipText(id) {
    if (!flipped.delete(id)) flipped.add(id);
    translationChanged(id);
}

async function translateMessage(id) {
    if (!assistantReady(i18nT('tr.message', 'Translate'))) return;
    const m = bubbles().find((one) => one.id === id);
    if (!m?.text) return;
    single.add(textId(m));
    flipped.delete(textId(m));
    await translateOne(cur.groupId, { id: textId(m), text: m.text }, translationChanged);
    translationChanged(textId(m));
}

function translateBarHtml() {
    if (!cur.translated) return '';
    const now = targetLang();
    return `<div class="cv-tr" data-cv-tr-bar>
        <i class="ri-translate-2" aria-hidden="true"></i>
        ${
            cur.trProblem
                ? `<span class="cv-tr-problem" role="alert">${escapeHtml(cur.trProblem)}</span><button type="button" class="cv-tr-btn" data-cv-tr-again>${escapeHtml(i18nT('tr.again', 'Try again'))}</button>`
                : `<select class="cv-tr-lang" data-cv-tr-lang aria-label="${escapeHtml(i18nT('tr.into', 'Translate into'))}">${languageChoices()
                      .map(([code, label]) => `<option value="${escapeHtml(code)}"${code === now ? ' selected' : ''}>${escapeHtml(label)}</option>`)
                      .join('')}</select>`
        }
        <button type="button" class="cv-tr-btn" data-cv-tr-off>${escapeHtml(i18nT('tr.off', 'Show originals'))}</button>
    </div>`;
}

// `run` places the message in a run of messages by one sender: {first, last,
// avatars}. The name opens the run and the avatar closes it.
function bubbleHtml(m, showTopic, run = { first: true, last: true, avatars: false }) {
    const name = senderLabel(m);
    const hue = senderHue(m.senderId || name);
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
    const topic = showTopic && m.topicId && run.first ? `<span class="cv-topic">#${escapeHtml(topicName(m.topicId))}</span>` : '';
    const more = `<button type="button" class="cv-more-btn" data-cv-actions="${m.id}" data-action-menu aria-haspopup="menu" aria-expanded="false" title="${escapeHtml(i18nT('media_actions.message_menu', 'Message actions'))}" aria-label="${escapeHtml(i18nT('media_actions.message_menu', 'Message actions'))}"><i class="ri-more-2-fill" aria-hidden="true"></i></button>`;
    // Album parts merged into this bubble stay reachable by their own id
    // (reply targets, jump anchors).
    const parts = m.parts?.length ? ` data-parts=" ${m.parts.join(' ')} "` : '';
    const media = mediaHtml(m);
    const visual = media.startsWith('<div class="cv-media is-visual"');
    const own = m.senderId === 'self';
    const head = (run.first && !own) || topic ? `<div class="cv-head">${run.first && !own ? `<span class="cv-name" style="--cv-hue:${hue}">${escapeHtml(name)}</span>` : ''}${topic}</div>` : '';
    const cls = [
        'cv-msg',
        m.deleted && 'is-deleted',
        own && 'is-out',
        run.first && 'is-first',
        run.last && 'is-last',
        visual && 'has-visual',
        visual && !m.text && 'is-bare',
    ]
        .filter(Boolean)
        .join(' ');
    const avatar =
        run.avatars && !own
            ? `<span class="cv-ava" style="--cv-hue:${hue}" aria-hidden="true">${run.last ? escapeHtml(initial(name)) : ''}</span>`
            : '';
    return `<div class="${cls}" id="cv-m${m.id}" data-id="${m.id}"${parts}>
        ${avatar}
        <div class="cv-bubble">
            ${head}${fwd}${reply}
            ${media}
            ${bodyHtml(m)}
        </div>
        ${more}
    </div>`;
}

function topicName(id) {
    const t = (cur?.topics || []).find((x) => Number(x.id) === Number(id));
    return t?.name || (Number(id) === 1 ? 'General' : String(id));
}

// Each file / not-downloaded part keeps the message it belongs to, so its
// Telegram actions (#147) target that message even inside an album.
function ownMedia(m) {
    return (m.media || []).map((f) => ({ ...f, messageId: m.id, telegramLink: m.telegramLink || '' }));
}
function ownPending(m) {
    return !(m.media || []).length && m.mediaKind && !NO_FILE_KINDS.has(m.mediaKind)
        ? [{ messageId: m.id, mediaKind: m.mediaKind, mediaName: m.mediaName, telegramLink: m.telegramLink || '' }]
        : [];
}

// Album parts (same groupedId) are shown as one bubble.
function mergeAlbums(list) {
    const out = [];
    for (const m of list) {
        const prev = out[out.length - 1];
        if (prev && m.groupedId && prev.groupedId === m.groupedId && !m.service && !prev.service) {
            if (!prev.album) {
                // The bubble's own placeholder becomes one pending part.
                prev.pending = ownPending(prev);
                prev.album = true;
            }
            prev.media = [...(prev.media || []), ...ownMedia(m)];
            prev.pending = [...prev.pending, ...ownPending(m)];
            if (m.text && !prev.text) {
                prev.text = m.text;
                prev.entities = m.entities;
                prev.editDate = m.editDate;
                prev.edits = m.edits;
                prev.editsOf = m.id;
            }
            prev.deleted = prev.deleted || m.deleted;
            prev.parts = [...(prev.parts || []), m.id];
            continue;
        }
        out.push({ ...m, media: ownMedia(m) });
    }
    return out;
}

// Messages by one sender less than this apart form one run.
const RUN_GAP_SEC = 10 * 60;

// The first new message when the chat was opened has a line above it, which
// stays while the page is read.
const opensNew = (m) => !!cur.newFrom && (m.id === cur.newFrom || !!m.parts?.includes(cur.newFrom));

function listHtml(messages) {
    const showTopic = !cur.topic && (cur.topics || []).length > 1;
    const list = mergeAlbums(messages);
    const days = list.map((m) => fmtDay(m.date));
    // Avatars tell people apart; a channel or a chat with one other person
    // does not need them.
    const avatars = new Set(list.filter((m) => !m.service && m.senderId !== 'self').map((m) => m.senderId || senderLabel(m))).size > 1;
    const sameRun = (i, j) => {
        const a = list[i];
        const b = list[j];
        return (
            !!a &&
            !!b &&
            !a.service &&
            !b.service &&
            days[i] === days[j] &&
            a.senderId === b.senderId &&
            senderLabel(a) === senderLabel(b) &&
            Math.abs(b.date - a.date) <= RUN_GAP_SEC &&
            (!showTopic || a.topicId === b.topicId) &&
            !opensNew(list[Math.max(i, j)])
        );
    };
    let html = '';
    list.forEach((m, i) => {
        // One section per day, so its label stays in view while the day's
        // messages scroll and the next day's pushes it away.
        if (i === 0 || days[i] !== days[i - 1]) {
            html += `${i ? '</section>' : ''}<section class="cv-daygroup"><div class="cv-day"><span>${escapeHtml(days[i])}</span></div>`;
        }
        if (opensNew(m)) html += `<div class="cv-new" data-cv-new role="separator"><span>${escapeHtml(i18nT('unseen.line', 'New messages'))}</span></div>`;
        html += m.service
            ? `<div class="cv-svc${m.deleted ? ' is-deleted' : ''}" id="cv-m${m.id}" data-id="${m.id}"><span>${escapeHtml(serviceLabel(m))}</span></div>`
            : bubbleHtml(m, showTopic, { first: !sameRun(i - 1, i), last: !sameRun(i, i + 1), avatars });
    });
    return list.length ? `${html}</section>` : '';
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
    cur.translated = chatTranslated(cur.groupId);
    el.classList.toggle('is-translated', cur.translated);
    el.innerHTML = `
        <div class="cv-toolbar">
            <form class="cv-search" data-cv-search role="search">
                <i class="ri-search-line" aria-hidden="true"></i>
                <input type="search" name="q" enterkeyhint="search" autocomplete="off" value="${escapeHtml(cur.q || '')}" placeholder="${escapeHtml(i18nT('messages.search', 'Search messages'))}" aria-label="${escapeHtml(i18nT('messages.search', 'Search messages'))}">
                ${cur.q ? `<button type="button" class="cv-icon-btn" data-cv-clear title="${escapeHtml(i18nT('messages.clear_search', 'Clear search'))}" aria-label="${escapeHtml(i18nT('messages.clear_search', 'Clear search'))}"><i class="ri-close-line" aria-hidden="true"></i></button>` : ''}
                <label class="cv-icon-btn cv-date" title="${escapeHtml(i18nT('messages.jump.date', 'Jump to date'))}">
                    <i class="ri-calendar-event-line" aria-hidden="true"></i>
                    <input type="date" data-cv-date value="${escapeHtml(cur.dateValue || '')}"${cur.firstDate ? ` min="${isoDay(cur.firstDate)}"` : ''}${cur.lastDate ? ` max="${isoDay(cur.lastDate)}"` : ''} aria-label="${escapeHtml(i18nT('messages.jump.date', 'Jump to date'))}">
                </label>
            </form>
            ${
                topics.length > 1
                    ? `<select class="cv-topic-select" data-cv-topic aria-label="${escapeHtml(i18nT('messages.topic', 'Topic'))}">
                        <option value="">${escapeHtml(i18nT('messages.all_topics', 'All topics'))}</option>
                        ${topics.map((t) => `<option value="${t.id}" ${Number(cur.topic) === Number(t.id) ? 'selected' : ''}>${escapeHtml(t.name || (Number(t.id) === 1 ? 'General' : `#${t.id}`))}</option>`).join('')}
                       </select>`
                    : ''
            }
            ${state.role === 'admin' ? `<button type="button" class="cv-icon-btn cv-menu-btn" data-cv-catch title="${escapeHtml(i18nT('ai.catch_up', 'Catch up'))}" aria-label="${escapeHtml(i18nT('ai.catch_up', 'Catch up'))}"><i class="ri-sparkling-2-line" aria-hidden="true"></i></button>` : ''}
            <button type="button" class="cv-icon-btn cv-menu-btn" data-cv-menu data-action-menu aria-haspopup="menu" aria-expanded="false" title="${escapeHtml(i18nT('messages.menu', 'Jump and export'))}" aria-label="${escapeHtml(i18nT('messages.menu', 'Jump and export'))}"><i class="ri-more-2-fill" aria-hidden="true"></i></button>
            ${translateBarHtml()}
        </div>
        ${summary ? `<p class="cv-summary"><span>${escapeHtml(summary)}</span></p>` : ''}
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
            ${cur.hasNewer && cur.messages.length ? `<div class="cv-more"><button type="button" class="cv-btn" data-cv-newer>${escapeHtml(i18nT('messages.newer', 'Load newer messages'))}</button></div>` : ''}
        </div>
        <div class="cv-bottom"><button type="button" class="cv-to-new" data-cv-to-new><i class="ri-arrow-up-line" aria-hidden="true"></i><span></span></button><button type="button" class="cv-newest" data-cv-newest title="${escapeHtml(i18nT('messages.jump.newest', 'Newest'))}" aria-label="${escapeHtml(i18nT('messages.jump.newest', 'Newest'))}"><i class="ri-arrow-down-s-line" aria-hidden="true"></i></button></div>`;
    watchNewer();
    watchView();
    syncNewestButton();
}

// The round "newest" button shows once the newest message is out of view.
function syncNewestButton() {
    const btn = root().querySelector('[data-cv-newest]');
    const area = document.getElementById('content-area');
    if (!btn || !area || !cur) return;
    const away = area.scrollHeight - area.scrollTop - area.clientHeight > 320;
    const show = cur.messages.length > 0 && (away || cur.hasNewer);
    btn.classList.toggle('is-shown', show);
    btn.tabIndex = show ? 0 : -1;
    // The way to the first new message, until its line was on screen.
    const line = root().querySelector('[data-cv-new]');
    if (line && line.getBoundingClientRect().bottom > area.getBoundingClientRect().top && line.getBoundingClientRect().top < area.getBoundingClientRect().bottom) cur.newShown = true;
    const toNew = root().querySelector('[data-cv-to-new]');
    const want = !!cur.newFrom && !cur.newShown;
    if (want) toNew.querySelector('span').textContent = i18nT('unseen.first', 'First new message');
    toNew.classList.toggle('is-shown', want);
    toNew.tabIndex = want ? 0 : -1;
}

// ---- What was read (#159) ---------------------------------------------

// Messages an export brought from before a group became a supergroup are
// numbered from here on, and were written before all others.
const OLD_IDS = 2e9;
const place = (id) => (id >= OLD_IDS ? id - 2 * OLD_IDS : id);

let readTimer = 0;
function noteReading() {
    if (!cur || readTimer || root().classList.contains('hidden')) return;
    readTimer = setTimeout(() => {
        readTimer = 0;
        void reading();
    }, 500);
}

// The last message whose end is on screen; of one taller than the screen,
// whose half is.
function lastOnScreen() {
    const area = document.getElementById('content-area');
    if (!area) return 0;
    const { top, bottom, height } = area.getBoundingClientRect();
    let id = 0;
    for (const el of root().querySelectorAll('.cv-list [data-id]')) {
        const r = el.getBoundingClientRect();
        if (r.top >= bottom) break;
        if (r.bottom <= bottom + 2 || (r.height > height && r.top < top + height / 2)) {
            id = Number(el.dataset.id);
            for (const part of (el.dataset.parts || '').split(' ')) if (place(Number(part)) > place(id)) id = Number(part);
        }
    }
    return id;
}

function firstOnScreen() {
    const area = document.getElementById('content-area');
    if (!area) return null;
    const { top } = area.getBoundingClientRect();
    for (const el of root().querySelectorAll('.cv-list [data-id]')) {
        const r = el.getBoundingClientRect();
        if (r.bottom > top + 70) return { id: Number(el.dataset.id), at: Math.round(r.top - top) };
    }
    return null;
}

async function reading() {
    if (!cur?.loaded || root().classList.contains('hidden') || document.visibilityState === 'hidden') return;
    const area = document.getElementById('content-area');
    const atEnd = !cur.hasNewer && area.scrollHeight - area.scrollTop - area.clientHeight < 40;
    if (!cur.q && !cur.topic) rememberPlace(cur.groupId, atEnd ? null : firstOnScreen());
    // In a search or one topic, what is before a message was not on screen.
    if (cur.q || cur.topic || getMarkSeen() !== 'scroll' || !unseenCount(cur.groupId) || keptUnseen(cur.groupId)) return;
    const id = lastOnScreen();
    if (!id || (cur.readTo && place(id) <= place(cur.readTo))) return;
    const now = cur;
    const before = now.readTo;
    now.readTo = id;
    try {
        await markReadTo(now.groupId, id, now.cursor);
    } catch {
        now.readTo = before; // the next scroll tries again
    }
}

// Where each conversation was left, in this browser; none: at its end.
const PLACES_KEY = 'tgdl.cv.places';
function places() {
    try {
        return JSON.parse(localStorage.getItem(PLACES_KEY)) || {};
    } catch {
        return {};
    }
}
function rememberPlace(gid, at) {
    const all = places();
    if (!at && !all[gid]) return;
    delete all[gid]; // the latest last
    if (at) all[gid] = [at.id, at.at];
    const keys = Object.keys(all);
    for (const k of keys.slice(0, Math.max(0, keys.length - 200))) delete all[k];
    try {
        localStorage.setItem(PLACES_KEY, JSON.stringify(all));
    } catch {
        /* private mode */
    }
}

function scrollToNew(smooth = false) {
    const line = root().querySelector('[data-cv-new]');
    const area = document.getElementById('content-area');
    if (!line || !area) return false;
    area.scrollTo({ top: area.scrollTop + line.getBoundingClientRect().top - area.getBoundingClientRect().top - 110, behavior: smooth ? 'smooth' : 'auto' });
    return true;
}

// Messages that arrive while the end of the conversation is open are added.
async function addArrived() {
    const last = cur?.messages[cur.messages.length - 1];
    if (!last || !cur.loaded || cur.hasNewer || cur.q || cur.topic || busy || !unseenCount(cur.groupId)) return;
    if (root().classList.contains('hidden') || root().contains(document.activeElement?.closest('input, select')) || actionMenuOwner()) return;
    const now = cur;
    busy = true;
    try {
        const r = await load({ after: last.id });
        if (cur !== now || !(r.messages || []).length) return;
        cur.messages = [...cur.messages, ...r.messages];
        cur.hasNewer = !!r.hasNewer;
        cur.cursor = r.cursor;
        if (!cur.newFrom && !keptUnseen(cur.groupId)) {
            cur.newFrom = r.messages.find((m) => !m.service)?.id || 0;
            cur.newShown = true; // right below: no button needed
        }
        render0();
    } catch {
        /* the next arrival tries again */
    } finally {
        busy = false;
        noteReading();
    }
}

function download(format) {
    const a = document.createElement('a');
    a.href = exportUrl(format);
    a.download = '';
    document.body.appendChild(a);
    a.click();
    a.remove();
}

function pageMenuItems() {
    return [
        {
            icon: 'ri-skip-up-line',
            label: i18nT('messages.jump.first', 'Go to the first message'),
            run: () => {
                cur.dateValue = '';
                return jumpLoad({ oldest: true });
            },
        },
        {
            icon: 'ri-search-eye-line',
            label: i18nT('messages.search_all', 'Search all chats'),
            run: () => navigate(`#/search${cur.q ? `?q=${encodeURIComponent(cur.q)}` : ''}`),
        },
        {
            icon: 'ri-history-line',
            label: i18nT('messages.changes', 'Edited and deleted messages'),
            run: () => navigate(`#/search?show=edited&chat=${encodeURIComponent(cur.groupId)}`),
        },
        ...(state.role === 'admin'
            ? [
                  {
                      icon: 'ri-translate-2',
                      label: cur.translated ? i18nT('tr.off', 'Show originals') : i18nT('tr.chat', 'Translate chat'),
                      run: () => translateChat(!cur.translated),
                  },
              ]
            : []),
        ...(state.role === 'admin' ? [{ icon: 'ri-archive-line', label: i18nT('ar.chat', 'Archive the files of this chat'), run: () => import('./archive-locations.js').then((m) => m.openMoveToArchive({ groupId: String(cur.groupId) })) }] : []),
        { icon: 'ri-file-code-line', label: i18nT('messages.export.html', 'Export as a web page (HTML)'), run: () => download('html') },
        { icon: 'ri-braces-line', label: i18nT('messages.export.json', 'Export as JSON'), run: () => download('json') },
    ];
}

function isoDay(sec) {
    const d = new Date(sec * 1000);
    const pad = (n) => String(n).padStart(2, '0');
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

// Auto-load newer messages when the "Load newer" row scrolls into view
// (after a jump the page can sit mid-archive).
let newerObserver = null;
function watchNewer() {
    newerObserver?.disconnect();
    newerObserver = null;
    const btn = root().querySelector('[data-cv-newer]');
    if (!btn || typeof IntersectionObserver === 'undefined') return;
    newerObserver = new IntersectionObserver(
        (entries) => {
            if (entries.some((e) => e.isIntersecting)) loadNewer();
        },
        { root: document.getElementById('content-area'), rootMargin: '0px 0px 200px 0px' },
    );
    newerObserver.observe(btn);
}

// One page of the archive. At most one of before / after / around / date /
// oldest is set; with none the newest page comes back.
async function load({ before = 0, after = 0, around = 0, date = 0, oldest = false, unseen = false } = {}) {
    const params = new URLSearchParams({ limit: '80' });
    if (before) params.set('before', String(before));
    else if (after) params.set('after', String(after));
    else if (around) params.set('around', String(around));
    else if (date) params.set('date', String(date));
    else if (oldest) params.set('oldest', '1');
    else if (unseen) params.set('unseen', '1');
    if (cur.q) params.set('q', cur.q);
    if (cur.topic) params.set('topic', String(cur.topic));
    const r = await api.get(`/api/chats/${encodeURIComponent(cur.groupId)}/messages?${params}`);
    return r;
}

async function refresh({ keepBottom = true, unseen = false } = {}) {
    try {
        const r = await load({ unseen });
        applyPage(r);
    } catch (e) {
        showToast(e?.data?.error || e?.message || i18nT('messages.load_failed', 'Could not load messages'), 'error');
        cur.messages = [];
    }
    render();
    if (unseen && scrollToNew()) return;
    if (keepBottom) {
        const area = document.getElementById('content-area');
        if (area) area.scrollTop = area.scrollHeight;
    }
}

function applyPage(r) {
    Object.assign(cur, {
        messages: r.messages || [],
        hasOlder: !!r.hasOlder,
        hasNewer: !!r.hasNewer,
        total: r.total || 0,
        deleted: r.deleted || 0,
        enabled: !!r.enabled,
        topics: r.topics || [],
        firstDate: r.firstDate || 0,
        lastDate: r.lastDate || 0,
        cursor: r.cursor,
        loaded: true,
    });
    // Once per visit: reading on does not move the line.
    if (cur.newFrom == null) cur.newFrom = r.firstUnseen || 0;
}

function loadFailed(e) {
    showToast(e?.data?.error || e?.message || i18nT('messages.load_failed', 'Could not load messages'), 'error');
}

// Replaces the list with the page around a message / date / the start of
// the archive, then scrolls to and flashes the anchor. Returns the jump
// result ({anchor, found}) or null on a failed request.
async function jumpLoad(opts) {
    let r;
    busy = true;
    try {
        r = await load(opts);
    } catch (e) {
        loadFailed(e);
        return null;
    } finally {
        busy = false;
    }
    const jump = r.jump || { anchor: 0, found: true };
    if (jump.found === false) return jump;
    // around= under a search / topic filter: the message exists but is
    // outside the filter, so the page does not contain it.
    if (opts.around && !(r.messages || []).some((m) => m.id === jump.anchor)) return { ...jump, filtered: true };
    applyPage(r);
    render();
    if (jump.anchor) flash(jump.anchor, { smooth: false });
    else if (opts.oldest) {
        const area = document.getElementById('content-area');
        if (area) area.scrollTop = 0;
    }
    return jump;
}

function msgEl(id) {
    if (id == null || id === '') return null;
    return document.getElementById(`cv-m${id}`) || root().querySelector(`[data-parts~="${Number(id)}"]`);
}

function flash(id, { smooth = true } = {}) {
    const el = msgEl(id);
    if (!el) return false;
    el.scrollIntoView({ block: 'center', behavior: smooth ? 'smooth' : 'auto' });
    el.classList.remove('is-flash');
    void el.offsetWidth;
    el.classList.add('is-flash');
    setTimeout(() => el.classList.remove('is-flash'), 1800);
    return true;
}

async function loadNewer() {
    const last = cur?.messages[cur.messages.length - 1];
    if (!last || !cur.hasNewer || busy) return;
    busy = true;
    const area = document.getElementById('content-area');
    const top = area ? area.scrollTop : 0;
    try {
        const r = await load({ after: last.id });
        const have = new Set(cur.messages.map((m) => m.id));
        cur.messages = [...cur.messages, ...(r.messages || []).filter((m) => !have.has(m.id))];
        cur.hasNewer = !!r.hasNewer;
        cur.cursor = r.cursor;
    } catch (e) {
        loadFailed(e);
        return;
    } finally {
        busy = false;
    }
    render();
    if (area) area.scrollTop = top;
}

async function loadOlder() {
    const first = cur.messages[0];
    if (!first || busy) return;
    const area = document.getElementById('content-area');
    const before = area ? area.scrollHeight - area.scrollTop : 0;
    try {
        busy = true;
        const r = await load({ before: first.id });
        const have = new Set(cur.messages.map((m) => m.id));
        cur.messages = [...(r.messages || []).filter((m) => !have.has(m.id)), ...cur.messages];
        cur.hasOlder = !!r.hasOlder;
    } catch (e) {
        loadFailed(e);
        return;
    } finally {
        busy = false;
    }
    render();
    if (area) area.scrollTop = area.scrollHeight - before;
}

// Photos / videos step through each other in the viewer, other files
// (documents, audio) through each other, like Telegram's media viewer.
const VISUAL_TYPES = new Set(['images', 'videos', 'gifs', 'stickers']);

// The openable files of a list of messages, oldest first, in the viewer's
// shape. `visual` picks photos / videos or the other files.
function viewerFiles(messages, groupId, visual) {
    const out = [];
    for (const m of messages || []) {
        for (const f of m.media || []) {
            if (f.storage === 'missing' || VISUAL_TYPES.has(f.type) !== visual) continue;
            out.push({ id: f.id, name: f.name, fullPath: f.fullPath, type: f.type, size: f.size, sizeFormatted: f.size ? formatBytes(f.size) : '', modified: m.date ? m.date * 1000 : 0, peer_id: 'self', messageId: m.id, groupId, telegramLink: m.telegramLink || '', messageLink: 'linked' });
        }
    }
    return out;
}

// Opens the viewer on one file of the conversation with prev / next over
// the chat's media (#144). Past the loaded page it pages through the
// archive on its own (same chat, topic and search as the page), so the
// conversation itself is left exactly as it is.
async function openMedia(id) {
    const visual = (() => {
        for (const m of cur.messages) for (const f of m.media || []) if (String(f.id) === String(id)) return VISUAL_TYPES.has(f.type);
        return null;
    })();
    if (visual == null) return;
    const files = viewerFiles(cur.messages, cur.groupId, visual);
    const index = files.findIndex((x) => String(x.id) === String(id));
    if (index < 0) return;
    const scope = { groupId: cur.groupId, q: cur.q, topic: cur.topic };
    const edge = {
        [-1]: { id: cur.messages[0]?.id || 0, more: !!cur.hasOlder },
        [1]: { id: cur.messages[cur.messages.length - 1]?.id || 0, more: !!cur.hasNewer },
    };
    const onEdge = async (dir) => {
        const e = edge[dir];
        // A few pages at most per step: long runs of text-only messages
        // shouldn't keep the viewer fetching forever.
        for (let i = 0; i < 5 && e.more && e.id; i++) {
            const params = new URLSearchParams({ limit: '200', [dir < 0 ? 'before' : 'after']: String(e.id) });
            if (scope.q) params.set('q', scope.q);
            if (scope.topic) params.set('topic', String(scope.topic));
            const r = await api.get(`/api/chats/${encodeURIComponent(scope.groupId)}/messages?${params}`);
            const msgs = r?.messages || [];
            if (!msgs.length) {
                e.more = false;
                break;
            }
            e.id = dir < 0 ? msgs[0].id : msgs[msgs.length - 1].id;
            e.more = dir < 0 ? !!r.hasOlder : !!r.hasNewer;
            const got = viewerFiles(msgs, scope.groupId, visual);
            if (got.length) return got;
        }
        return [];
    };
    const Viewer = await import('./viewer.js');
    Viewer.openMediaViewerList(files, index, { onEdge });
}

function notArchived() {
    showToast(i18nT('messages.jump.not_found', "That message isn't in the archive"), 'info');
}

// Opens the page centred on one message. Tries the active search / topic
// first; a message outside that filter is then looked up in the whole
// archive (the filter is cleared) rather than reported missing.
async function openAround(id) {
    let jump = await jumpLoad({ around: id });
    if ((jump?.found === false || jump?.filtered) && (cur.q || cur.topic)) {
        const saved = { q: cur.q, topic: cur.topic };
        cur.q = '';
        cur.topic = 0;
        jump = await jumpLoad({ around: id });
        if (jump?.found !== true || jump.filtered) Object.assign(cur, saved);
    }
    return jump;
}

async function jumpTo(id) {
    if (!id) return;
    if (flash(id)) return;
    const jump = await openAround(Number(id));
    if (jump && (jump.found === false || jump.filtered)) notArchived();
}

function jumpToDate(value) {
    const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(value || '');
    if (!m) return;
    cur.dateValue = value;
    // Local midnight of the chosen day.
    const sec = Math.floor(new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3])).getTime() / 1000);
    jumpLoad({ date: sec });
}

// ---- Telegram media actions (#147) ------------------------------------

// Re-reads the given messages after their media landed and swaps them into
// the page in place (scroll position kept).
async function refreshMessages(ids) {
    if (!cur || !ids.length) return;
    const gid = cur.groupId;
    const params = new URLSearchParams({ limit: '20', around: String(ids[0]) });
    if (cur.q) params.set('q', cur.q);
    if (cur.topic) params.set('topic', String(cur.topic));
    let r;
    try {
        r = await api.get(`/api/chats/${encodeURIComponent(gid)}/messages?${params}`);
    } catch {
        return;
    }
    if (!cur || cur.groupId !== gid) return;
    const fresh = new Map((r?.messages || []).map((m) => [m.id, m]));
    let changed = false;
    cur.messages = cur.messages.map((m) => {
        if (!fresh.has(m.id)) return m;
        changed = true;
        return fresh.get(m.id);
    });
    if (!changed) return;
    const area = document.getElementById('content-area');
    const top = area ? area.scrollTop : 0;
    render();
    if (area) area.scrollTop = top;
}

function messageTarget(messageId, extra = {}) {
    const m = cur?.messages.find((x) => x.id === Number(messageId));
    return telegramTarget(
        { messageId: Number(messageId), groupId: cur?.groupId, telegramLink: m?.telegramLink || '', messageLink: 'linked', peer_id: 'self', ...extra },
        { groupId: cur?.groupId, present: false },
    );
}

async function downloadMessage(messageId, redownload = false) {
    const mid = Number(messageId);
    const gid = cur?.groupId;
    const onChange = () => {
        queuedDownloads.delete(qKey(mid, gid));
        if (cur?.groupId === gid) refreshMessages([mid]);
    };
    const r = await queueTelegramDownload(messageTarget(mid), { redownload, onChange });
    if (r?.status === 'queued' || r?.status === 'already_queued') {
        queuedDownloads.add(qKey(mid, gid));
        render0();
    } else if (r?.status === 'present' || r?.status === 'intact') {
        refreshMessages([mid]);
    }
}

// Re-render keeping the scroll position.
function render0() {
    const area = document.getElementById('content-area');
    const top = area ? area.scrollTop : 0;
    render();
    if (area) area.scrollTop = top;
}

async function seenTo(id) {
    try {
        await api.post(`/api/chats/${encodeURIComponent(cur.groupId)}/seen`, { message: id, upTo: cur.cursor || {} });
        cur.readTo = id;
        showToast(i18nT('unseen.marked_one', 'Marked as seen'), 'success');
    } catch (e) {
        showToast(e?.data?.error || e?.message || 'Failed', 'error');
    }
}

async function newFrom(id) {
    if (!(await markUnseen(cur.groupId, id)) || !cur) return;
    Object.assign(cur, { newFrom: id, newShown: true, readTo: 0 });
    render0();
}

// The ⋮ menu of a bubble: open / copy the message link, then per file
// verify / redownload and per missing part download.
function messageMenuItems(bubbleId) {
    const bubble = mergeAlbums(cur.messages).find((m) => m.id === bubbleId);
    if (!bubble) return [];
    const head = telegramMenuItems(messageTarget(bubble.id)).filter((it) => it.icon === 'ri-telegram-line' || it.icon === 'ri-links-line');
    const items = [...head];
    if (state.role === 'admin' && bubble.text) {
        const id = textId(bubble);
        const shown = translationFor(bubble);
        if (!shown) items.push({ icon: 'ri-translate-2', label: i18nT('tr.message', 'Translate'), run: () => translateMessage(bubble.id) });
        else if (!shown.busy) items.push({ icon: 'ri-translate-2', label: flipped.has(id) ? i18nT('tr.show', 'Show translation') : i18nT('tr.show_original', 'Show original'), run: () => flipText(id) });
    }
    if (state.role === 'admin') {
        const last = [bubble.id, ...(bubble.parts || [])].reduce((a, b) => (place(b) > place(a) ? b : a));
        if (unseenCount(cur.groupId)) items.push({ icon: 'ri-check-double-line', label: i18nT('unseen.seen_to', 'Seen up to here'), run: () => seenTo(last) });
        items.push({ icon: 'ri-notification-badge-line', label: i18nT('unseen.new_from', 'New from here'), run: () => newFrom(bubble.id) });
    }
    const files = bubble.media || [];
    const many = files.length + (bubble.pending || []).length > 1;
    const gid = cur.groupId;
    const onChange = (mid) => () => {
        if (cur?.groupId === gid) refreshMessages([mid]);
    };
    for (const f of files) {
        const target = telegramTarget(
            { id: f.id, messageId: f.messageId, groupId: cur.groupId, telegramLink: f.telegramLink, messageLink: 'linked', storage: f.storage, peer_id: 'self', name: f.name },
            { groupId: cur.groupId },
        );
        for (const it of telegramMenuItems(target, { onChange: onChange(f.messageId) })) {
            if (it.icon === 'ri-telegram-line' || it.icon === 'ri-links-line') continue;
            items.push(many ? { ...it, label: `${it.label} · ${f.name || `#${f.messageId}`}` } : it);
        }
    }
    for (const p of bubble.pending || []) {
        const label = i18nT('media_actions.download', 'Download from Telegram');
        items.push({
            icon: 'ri-download-cloud-2-line',
            label: many ? `${label} · ${p.mediaName || `#${p.messageId}`}` : label,
            run: () => downloadMessage(p.messageId),
        });
    }
    if (!bubble.album && !(bubble.media || []).length && !(bubble.pending || []).length && bubble.mediaKind && !NO_FILE_KINDS.has(bubble.mediaKind)) {
        items.push({ icon: 'ri-download-cloud-2-line', label: i18nT('media_actions.download', 'Download from Telegram'), run: () => downloadMessage(bubble.id) });
    }
    return items;
}

let wired = false;
function wire() {
    if (wired) return;
    wired = true;
    const el = root();
    document.getElementById('content-area')?.addEventListener(
        'scroll',
        () => {
            if (!cur || el.classList.contains('hidden')) return;
            syncNewestButton();
            noteReading();
        },
        { passive: true },
    );
    document.addEventListener('visibilitychange', noteReading);
    window.addEventListener('tgdl:unseen', () => {
        noteReading();
        void addArrived();
    });
    el.addEventListener('click', (e) => {
        if (!cur) return;
        const t = e.target;
        const dateBtn = t.closest('.cv-date');
        if (dateBtn && !t.matches('input')) {
            try {
                dateBtn.querySelector('input')?.showPicker?.();
            } catch {
                /* not allowed here: the label still focuses the input */
            }
            return;
        }
        if (t.closest('[data-cv-older]')) return void loadOlder();
        if (t.closest('[data-cv-newer]')) return void loadNewer();
        if (t.closest('[data-cv-catch]')) {
            const topic = (cur.topics || []).find((one) => Number(one.id) === Number(cur.topic))?.name;
            const chat = getGroupName(cur.groupId);
            return void import('./assistant.js').then((m) => m.openCatchUp({ groupId: String(cur.groupId), name: topic ? `${chat} · ${topic}` : chat, topic: Number(cur.topic) || 0, kept: cur.enabled }));
        }
        const menu = t.closest('[data-cv-menu]');
        if (menu) {
            e.stopPropagation();
            if (actionMenuOwner() === menu) return void closeTileMenu();
            return void openActionMenu(pageMenuItems(), { anchor: menu, label: i18nT('messages.menu', 'Jump and export') });
        }
        if (t.closest('[data-cv-to-new]')) {
            if (scrollToNew(true)) return;
            Object.assign(cur, { q: '', topic: 0, dateValue: '' });
            return void jumpLoad({ around: cur.newFrom }).then(() => scrollToNew());
        }
        if (t.closest('[data-cv-newest]')) {
            cur.dateValue = '';
            return void refresh();
        }
        if (t.closest('[data-cv-settings]')) return void navigate(`#/groups/${encodeURIComponent(cur.groupId)}`);
        if (t.closest('[data-cv-clear]')) {
            cur.q = '';
            return void refresh();
        }
        const dl = t.closest('[data-cv-dl]');
        if (dl) {
            // Still enabled while queued: a failed download can be retried.
            downloadMessage(Number(dl.dataset.cvDl), dl.hasAttribute('data-cv-redl'));
            return;
        }
        const more = t.closest('[data-cv-actions]');
        if (more) {
            e.stopPropagation();
            if (actionMenuOwner() === more) return void closeTileMenu();
            return void openActionMenu(messageMenuItems(Number(more.dataset.cvActions)), { anchor: more, label: i18nT('media_actions.message_menu', 'Message actions') });
        }
        const open = t.closest('[data-cv-open]');
        if (open && !open.disabled) return void openMedia(open.dataset.cvOpen);
        const tr = t.closest('[data-cv-tr]');
        if (tr) return void flipText(Number(tr.dataset.cvTr));
        if (t.closest('[data-cv-tr-off]')) return void translateChat(false);
        if (t.closest('[data-cv-tr-again]')) return void translator?.again();
        const edits = t.closest('[data-cv-edits]');
        if (edits) return void showEdits(cur.groupId, edits.dataset.cvEdits);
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
        if (cur && e.target.matches('[data-cv-date]')) return void jumpToDate(e.target.value);
        if (cur && e.target.matches('[data-cv-tr-lang]')) {
            setTargetLang(e.target.value);
            return void translateChat(true);
        }
        if (!cur || !e.target.matches('[data-cv-topic]')) return;
        cur.topic = e.target.value ? Number(e.target.value) : 0;
        refresh();
    });
}

export async function showConversation({ groupId, name }) {
    root();
    wire();
    if (!cur || cur.groupId !== String(groupId)) {
        cur = { groupId: String(groupId), name, messages: [], hasOlder: false, hasNewer: false, total: 0, deleted: 0, enabled: false, topics: [], q: '', topic: 0, firstDate: 0, lastDate: 0, dateValue: '' };
        flipped.clear();
        single.clear();
        stopTranslator();
    }
    Object.assign(cur, { newFrom: null, newShown: false, readTo: 0, loaded: false });
    // Deep link: #/messages/<groupId>?msg=<messageId> opens centred on it.
    const msg = Number(getActiveRoute()?.query?.msg || 0);
    render();
    if (msg > 0) {
        cur.q = '';
        cur.topic = 0;
        cur.dateValue = '';
        const jump = await jumpLoad({ around: msg });
        if (jump?.found === true && !jump.filtered) return void opened();
        if (jump) notArchived();
    }
    const now = cur;
    await loadDashboardPrefs();
    if (cur !== now) return;
    const at = getOpenAt();
    const left = at === 'last' && !cur.q && !cur.topic ? places()[cur.groupId] : null;
    if (at === 'unseen' && !cur.q && !cur.topic) {
        await refresh({ unseen: true });
    } else if (left && (await jumpLoad({ around: left[0] }))?.found) {
        const area = document.getElementById('content-area');
        const el = msgEl(left[0]);
        el?.classList.remove('is-flash');
        if (el) area.scrollTop += el.getBoundingClientRect().top - area.getBoundingClientRect().top - left[1];
    } else await refresh();
    if (cur === now) opened();
}

// The page is there. New content becomes seen as the settings say.
function opened() {
    if (getMarkSeen() === 'open' && unseenCount(cur.groupId) && !keptUnseen(cur.groupId)) void markChatSeen(cur.groupId, 'all');
    syncNewestButton();
    noteReading();
}
