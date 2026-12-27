// Chats exported by Telegram Desktop (#/telegram-export): choose the export,
// see what is in it, bring in the chats. Server: app/telegram_export_api.go.

import { api } from './api.js';
import { createAvatar, escapeHtml, formatBytes, showToast } from './utils.js';
import { t as i18nT, tf as i18nTf, onLanguageChange, ready } from './i18n.js';
import { navigate } from './router.js';
import { button, switchRow } from './setting-rows.js';
import { openSheet } from './sheet.js';
import { getGroupName, state } from './store.js';

const PAGE = 'telegram-export';
const root = () => document.getElementById('page-telegram-export');
const num = (n) => Number(n || 0).toLocaleString();
const canPickFolder = 'webkitdirectory' in HTMLInputElement.prototype;

let job = null;
let upload = null; // { done, total, stop }
let off = new Set(); // chats not to bring in
let files = true;
let move = false;
let timer = 0;
let typed = '';
let problem = '';

const PROBLEMS = {
    path: () => i18nT('export.err.path', 'Enter the full path of the folder, as the server sees it.'),
    no_folder: () => i18nT('export.err.no_folder', 'The server cannot find this folder.'),
    no_export: () => i18nT('export.err.no_export', 'There is no export in this folder. Choose the folder Telegram Desktop made, named ChatExport or DataExport.'),
    several: () => i18nT('export.err.several', 'There are several exports in this folder. Choose the folder of one of them.'),
    not_export: () => i18nT('export.err.not_export', 'These files were not made by Telegram Desktop.'),
    broken: () => i18nT('export.err.broken', 'The export is not complete. It may have been stopped too early: export again.'),
    other_chat: () => i18nT('export.err.other_chat', 'That is another chat: its messages are different ones.'),
    taken: () => i18nT('export.err.taken', 'Another chat of this export goes there already.'),
    no_space: () => i18nT('export.err.no_space', 'The server does not have enough free space for these files.'),
};
const why = (e) => PROBLEMS[e?.data?.code || e?.code]?.() || e?.data?.error || e?.error || e?.message || i18nT('export.err.other', 'That did not work.');

const running = () => job?.state === 'scanning' || job?.state === 'importing';

function progress(title, share, detail, stop) {
    return `<div class="tx-work" role="status">
        <b>${escapeHtml(title)}</b>
        <div class="tx-bar${share == null ? ' is-open' : ''}"><div style="width:${share == null ? 30 : Math.min(100, share * 100).toFixed(1)}%"></div></div>
        <span>${escapeHtml(detail)}</span>
        ${button(stop, i18nT('common.cancel', 'Cancel'))}
    </div>`;
}

function startHtml() {
    const steps = [
        i18nT('export.step1', 'In Telegram Desktop, open the chat and choose Export chat history in its ⋮ menu.'),
        i18nT('export.step2', 'Choose the photos and files you want. Both formats work; JSON brings along a little more.'),
        i18nT('export.step3', 'Then choose the folder it made here.'),
    ];
    return `
        ${problem ? `<p class="tx-problem" role="alert">${escapeHtml(problem)}</p>` : ''}
        <ol class="tx-steps">${steps.map((s) => `<li>${escapeHtml(s)}</li>`).join('')}</ol>
        ${canPickFolder ? `<label class="tg-btn tx-pick"><i class="ri-folder-upload-line" aria-hidden="true"></i><span>${escapeHtml(i18nT('export.pick', 'Choose the export folder'))}</span><input type="file" class="sr-only" webkitdirectory multiple data-tx-pick></label>` : ''}
        <form class="tx-path" data-tx-folder>
            <label for="tx-folder">${escapeHtml(i18nT('export.on_server', 'Or, if it is on the server already'))}</label>
            <div><input id="tx-folder" class="tg-input" name="folder" autocomplete="off" spellcheck="false" placeholder="/data/ChatExport_2026-12-28" value="${escapeHtml(typed)}">
            <button type="submit" class="tg-btn-secondary st-button">${escapeHtml(i18nT('export.look', 'Look inside'))}</button></div>
        </form>`;
}

function chatFacts(c) {
    const years = [c.first, c.last].filter(Boolean).map((s) => new Date(s * 1000).getFullYear());
    return [
        i18nTf('export.messages', { n: num(c.messages) }, `${num(c.messages)} messages`),
        c.files ? i18nTf('export.files', { n: num(c.files) }, `${num(c.files)} files`) : '',
        years.length ? [...new Set(years)].join('–') : '',
    ].filter(Boolean).join(' · ');
}

function chatNews(c) {
    if (c.done) return i18nT('export.is_done', 'Brought in');
    if (!c.newMessages && !c.newFiles) return i18nT('export.nothing_new', 'All of it is here already');
    const parts = [];
    if (c.here && c.newMessages < c.messages) parts.push(i18nTf('export.new_messages', { n: num(c.newMessages) }, `${num(c.newMessages)} new messages`));
    if (c.here && c.newFiles < c.files) parts.push(i18nTf('export.new_files', { n: num(c.newFiles) }, `${num(c.newFiles)} new files`));
    if (c.left) parts.push(i18nTf('export.left_out', { n: num(c.left) }, `${num(c.left)} files were left out of the export`));
    return parts.join(' · ');
}

/** Where a chat goes whose export does not say which one it is. */
function intoHtml(c) {
    const where = c.own ? i18nT('export.own', 'Becomes a chat of its own') : i18nTf('export.into', { name: c.into }, `Goes to ${c.into}`);
    return `<div class="tx-into"><span>${escapeHtml(where)}</span><button type="button" data-tx-into="${escapeHtml(c.key)}" aria-label="${escapeHtml(`${i18nT('export.which', 'Which chat is this?')} ${c.name}`)}">${escapeHtml(i18nT('export.change', 'Change'))}</button></div>`;
}

const isNew = (c) => !c.done && (c.newMessages > 0 || c.newFiles > 0);
const chosen = () => (job?.chats || []).filter((c) => isNew(c) && !off.has(c.key));

function chatsHtml() {
    return `<ul class="tx-chats">${job.chats
        .map((c) => {
            const news = chatNews(c);
            const text = `<span class="tx-text"><b>${escapeHtml(c.name)}</b><small>${escapeHtml(chatFacts(c))}</small>${news ? `<small class="${c.done ? 'is-done' : ''}">${escapeHtml(news)}</small>` : ''}</span>`;
            if (isNew(c)) return `<li><label class="tx-chat"><input type="checkbox" data-tx-chat="${escapeHtml(c.key)}" ${off.has(c.key) ? '' : 'checked'}>${text}</label>${c.ask ? intoHtml(c) : ''}</li>`;
            return `<li><div class="tx-chat"><i class="ri-check-line" aria-hidden="true"></i>${text}${button(`data-tx-open="${escapeHtml(c.groupId)}"`, i18nT('export.open', 'Open'))}</div></li>`;
        })
        .join('')}</ul>`;
}

function foundHtml() {
    const list = chosen();
    const some = job.chats.some(isNew);
    const withFiles = list.reduce((n, c) => n + c.newFiles, 0);
    const size = list.reduce((n, c) => n + c.newBytes, 0);
    const done = job.state === 'done';
    return `
        ${done ? `<p class="tx-done" role="status"><i class="ri-checkbox-circle-fill" aria-hidden="true"></i><span>${escapeHtml(i18nTf('export.done', { messages: num(job.messages), files: num(job.files) }, `Brought in ${num(job.messages)} messages and ${num(job.files)} files.`))}</span></p>` : ''}
        ${job.state === 'cancelled' ? `<p class="tx-problem" role="status">${escapeHtml(i18nT('export.stopped', 'Stopped. What was brought in stays; you can go on from here.'))}</p>` : ''}
        ${job.state === 'error' ? `<p class="tx-problem" role="alert">${escapeHtml(why(job))}</p>` : ''}
        ${job.failed ? `<details class="tx-failed"><summary>${escapeHtml(i18nTf('export.failed', { n: num(job.failed) }, `${num(job.failed)} files could not be brought in`))}</summary><ul>${(job.problems || []).map((p) => `<li>${escapeHtml(p)}</li>`).join('')}</ul></details>` : ''}
        ${chatsHtml()}
        ${
            some
                ? `${switchRow('data-tx-files', files, i18nT('export.with_files', 'Photos and files too'), { help: withFiles ? i18nTf('export.with_files_help', { n: num(withFiles), size: formatBytes(size) }, `${num(withFiles)} files, ${formatBytes(size)}`) : i18nT('export.no_files', 'The chosen chats have no new files.'), disabled: !withFiles })}
                ${files && withFiles && !job.uploaded ? switchRow('data-tx-move', move, i18nT('export.move', 'Move them'), { help: i18nT('export.move_help', 'Off: the export stays as it is. On: its files go to the library, without needing room twice.') }) : ''}
                <p class="tx-note">${escapeHtml(i18nT('export.note', 'A chat that is not here yet is added without monitoring it. What you have already is not changed.'))}</p>`
                : ''
        }
        <div class="tx-actions">
            ${some ? `<button type="button" class="tg-btn" data-tx-import ${list.length ? '' : 'disabled'}>${escapeHtml(!list.length ? i18nT('export.import_none', 'Choose a chat') : list.length === 1 ? i18nT('export.import_one', 'Bring in 1 chat') : i18nTf('export.import', { n: num(list.length) }, `Bring in ${num(list.length)} chats`))}</button>` : ''}
            ${button('data-tx-clear', done || !some ? i18nT('export.another', 'Another export') : i18nT('export.discard', 'Choose another'))}
        </div>`;
}

function render() {
    const el = root();
    if (!el) return;
    el.classList.add('tx-page');
    const focus = document.activeElement?.id === 'tx-folder';
    if (upload) {
        el.innerHTML = progress(i18nT('export.uploading', 'Sending the export to your server'), upload.total ? upload.done / upload.total : 0, `${formatBytes(upload.done)} / ${formatBytes(upload.total)}`, 'data-tx-stop-upload');
    } else if (job?.state === 'scanning') {
        el.innerHTML = progress(i18nT('export.scanning', 'Looking through the export'), null, i18nTf('export.messages', { n: num(job.read) }, `${num(job.read)} messages`), 'data-tx-cancel');
    } else if (job?.state === 'importing') {
        el.innerHTML = progress(
            i18nT('export.importing', 'Bringing in the chats'),
            job.total ? job.read / job.total : 0,
            i18nTf('export.import_state', { read: num(job.read), total: num(job.total), files: num(job.files) }, `${num(job.read)} of ${num(job.total)} messages, ${num(job.files)} files`),
            'data-tx-cancel',
        );
    } else if (job?.chats?.length && (job.state !== 'error' || job.total)) {
        el.innerHTML = foundHtml();
    } else {
        if (job?.state === 'error') problem = why(job);
        el.innerHTML = startHtml();
        if (focus) document.getElementById('tx-folder')?.focus();
    }
}

async function refresh() {
    clearTimeout(timer);
    try {
        job = (await api.get('/api/telegram-export')).job;
    } catch (e) {
        problem = why(e);
    }
    render();
    if (running() && document.body.dataset.page === PAGE) timer = setTimeout(refresh, 1000);
}

async function act(call) {
    problem = '';
    try {
        job = (await call()).job;
    } catch (e) {
        problem = why(e);
        if (job) showToast(problem, 'error');
    }
    render();
    if (running()) timer = setTimeout(refresh, 400);
}

const scan = (body) => {
    off = new Set();
    return act(() => api.post('/api/telegram-export/scan', body));
};

// ─── Which chat it is ───────────────────────────────────────────────

const SHOWN = 40;

async function openChooser(chat) {
    const box = document.createElement('div');
    box.className = 'tx-choose';
    const label = i18nT('export.find', 'Find a chat');
    box.innerHTML = `
        <p class="cd-help">${escapeHtml(
            chat.key.startsWith('page:')
                ? i18nT('export.which_help', 'This export does not say which chat it is from. Choose it, and its messages join the ones you have.')
                : i18nT('export.other_account', 'The chat of this number here has other messages, so this export was made by another account. It can stay a chat of its own.'),
        )}</p>
        <div class="as-search" role="search"><i class="ri-search-line as-search-icon" aria-hidden="true"></i>
            <input type="search" class="tg-input as-input" autocomplete="off" spellcheck="false" placeholder="${escapeHtml(label)}" aria-label="${escapeHtml(label)}"></div>
        <p class="tx-problem hidden" role="alert"></p>
        <div class="tx-options"></div>
        <p class="tx-note" role="status"></p>`;
    const [input, bad, list, note] = ['input', '.tx-problem', '.tx-options', '.tx-note'].map((s) => box.querySelector(s));
    const chats = new Map();
    const add = (c) => {
        const id = String(c.id);
        if (!chats.has(id)) chats.set(id, { id, name: getGroupName(id, { fallback: c.name || c.title || id }), type: c.type || '', username: c.username || '' });
    };
    (state.groups || []).forEach(add);
    const option = (id, icon, name, sub, on) =>
        `<button type="button" class="tx-option" data-id="${escapeHtml(id)}" aria-pressed="${on}">${icon}<span class="tx-text"><b>${escapeHtml(name)}</b>${sub ? `<small>${escapeHtml(sub)}</small>` : ''}</span>${on ? '<i class="ri-check-line" aria-hidden="true"></i>' : ''}</button>`;
    let more = '';
    const draw = () => {
        const q = input.value.trim().toLowerCase().replace(/^@/, '');
        const rank = (c) => (c.id === chat.groupId ? 0 : c.name.trim() === chat.name.trim() ? 1 : 2);
        const found = [...chats.values()].filter((c) => !q || `${c.name}\n${c.username}\n${c.id}`.toLowerCase().includes(q)).sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name));
        list.innerHTML =
            (q ? '' : option('', '<span class="tx-new"><i class="ri-add-line" aria-hidden="true"></i></span>', i18nT('export.own_option', 'A chat of its own'), i18nT('export.own_help', 'For a chat that is gone from Telegram'), !!chat.own)) +
            found
                .slice(0, SHOWN)
                .map((c) => option(c.id, createAvatar(c.id, c.name, c.type), c.name, c.username ? `@${c.username}` : '', c.id === chat.groupId))
                .join('');
        note.textContent = !found.length && q ? i18nT('export.no_match', 'No chat of that name.') : found.length > SHOWN ? i18nT('export.more_chats', 'Search to see more chats.') : more;
    };
    const handle = openSheet({ title: chat.name, content: box, size: 'md' });
    input.addEventListener('input', draw);
    list.addEventListener('click', async (e) => {
        const id = e.target.closest('.tx-option')?.dataset.id;
        if (id === undefined) return;
        list.inert = true;
        try {
            const c = chats.get(id);
            job = (await api.put('/api/telegram-export/chat', { key: chat.key, groupId: id, name: c?.name, type: c?.type })).job;
            handle.close();
            render();
        } catch (err) {
            bad.textContent = why(err);
            bad.classList.remove('hidden');
            bad.scrollIntoView({ block: 'nearest' });
        }
        list.inert = false;
    });
    more = i18nT('export.loading_chats', 'Getting your chats from Telegram…');
    draw();
    try {
        ((await api.get('/api/dialogs?private=1', { timeoutMs: 120_000 })).dialogs || []).forEach(add);
        more = '';
    } catch {
        more = i18nT('export.only_here', 'Telegram is not connected: these are the chats on this server.');
    }
    if (box.isConnected) draw();
}

// ─── Upload ─────────────────────────────────────────────────────────

/** The files of the one export in a folder, with their paths inside it. */
export function exportFiles(list) {
    const all = [...list].map((file) => ({ file, path: file.webkitRelativePath || file.name }));
    const opens = /(^|\/)(result\.json|messages\.html|export_results\.html)$/;
    const roots = new Set(all.filter((f) => opens.test(f.path)).map((f) => f.path.replace(/[^/]+$/, '')));
    const top = [...roots].filter((r) => ![...roots].some((o) => o !== r && r.startsWith(o)));
    if (!top.length) return { code: 'no_export' };
    if (top.length > 1) return { code: 'several' };
    const files = all.filter((f) => f.path.startsWith(top[0])).map((f) => ({ file: f.file, path: f.path.slice(top[0].length) }));
    // With result.json its web pages are not needed, and never what only
    // makes them look nice.
    const pages = files.some((f) => f.path === 'result.json') ? /^(export_results\.html|lists\/.*|(chats\/[^/]+\/)?messages\d*\.html)$/ : /^$/;
    const paths = new Set(files.map((f) => f.path));
    // photo_1_thumb.jpg belongs to photo_1.jpg, clip.mp4_thumb.jpg to clip.mp4.
    const thumb = (path) => path.endsWith('_thumb.jpg') && (paths.has(path.slice(0, -10)) || paths.has(`${path.slice(0, -10)}.jpg`));
    return { files: files.filter((f) => !/^(css|js|images)\//.test(f.path) && !thumb(f.path) && !pages.test(f.path)) };
}

function send(url, file, state) {
    return new Promise((resolve, reject) => {
        const xhr = new XMLHttpRequest();
        let sent = 0;
        const at = (n) => {
            state.done += n - sent;
            sent = n;
        };
        state.open.add(xhr);
        xhr.open('PUT', url);
        xhr.upload.onprogress = (e) => at(Math.min(e.loaded, file.size));
        xhr.onloadend = () => {
            state.open.delete(xhr);
            if (xhr.status === 200) {
                at(file.size);
                return resolve();
            }
            at(0);
            let data = {};
            try {
                data = JSON.parse(xhr.responseText);
            } catch {
                /* the connection was lost */
            }
            reject({ status: xhr.status, data, message: i18nT('export.err.upload', 'The connection was lost while sending the export.') });
        };
        xhr.send(file);
    });
}

async function sendAll(list) {
    const found = exportFiles(list);
    if (found.code) {
        problem = PROBLEMS[found.code]();
        return render();
    }
    problem = '';
    const state = { done: 0, total: found.files.reduce((n, f) => n + f.file.size, 0), open: new Set(), stopped: false };
    upload = state;
    render();
    const drawing = setInterval(render, 500);
    let id = '';
    try {
        id = (await api.post('/api/telegram-export/uploads', { bytes: state.total })).id;
        const queue = found.files[Symbol.iterator]();
        await Promise.all(
            [1, 2, 3].map(async () => {
                for (const f of queue) {
                    const url = `/api/telegram-export/uploads/${id}?path=${encodeURIComponent(f.path)}`;
                    for (let tries = 0; !state.stopped; tries++) {
                        try {
                            await send(url, f.file, state);
                            break;
                        } catch (e) {
                            if (tries >= 3 || (e.status >= 400 && e.status < 500) || state.stopped) throw e;
                            await new Promise((done) => setTimeout(done, 1000 * 3 ** tries));
                        }
                    }
                    if (state.stopped) return;
                }
            }),
        );
    } catch (e) {
        if (!state.stopped) problem = why(e);
        state.stopped = true;
        for (const xhr of state.open) xhr.abort();
    }
    clearInterval(drawing);
    upload = null;
    if (!state.stopped) return scan({ upload: id });
    await api.delete('/api/telegram-export').catch(() => {});
    render();
}

let wired = null;
function wire(el) {
    if (wired === el) return;
    wired = el;
    el.addEventListener('submit', (e) => {
        if (!e.target.matches('[data-tx-folder]')) return;
        e.preventDefault();
        typed = e.target.folder.value.trim();
        if (typed) scan({ folder: typed });
    });
    el.addEventListener('change', (e) => {
        const t = e.target;
        if (t.matches('[data-tx-pick]')) {
            if (t.files.length) sendAll(t.files);
        } else if (t.matches('[data-tx-chat]')) {
            if (t.checked) off.delete(t.dataset.txChat);
            else off.add(t.dataset.txChat);
            const id = t.dataset.txChat;
            render();
            el.querySelector(`[data-tx-chat="${CSS.escape(id)}"]`)?.focus();
        } else if (t.matches('[data-tx-files], [data-tx-move]')) {
            const which = t.matches('[data-tx-files]') ? '[data-tx-files]' : '[data-tx-move]';
            if (which === '[data-tx-files]') files = t.checked;
            else move = t.checked;
            render();
            el.querySelector(which)?.focus();
        }
    });
    el.addEventListener('click', (e) => {
        const t = e.target;
        if (t.closest('[data-tx-stop-upload]') && upload) {
            upload.stopped = true;
            for (const xhr of upload.open) xhr.abort();
        } else if (t.closest('[data-tx-cancel]')) act(() => api.post('/api/telegram-export/cancel', {}));
        else if (t.closest('[data-tx-clear]')) act(() => api.delete('/api/telegram-export'));
        else if (t.closest('[data-tx-import]')) {
            const mode = files ? (move && !job.uploaded ? 'move' : 'copy') : 'none';
            act(() => api.post('/api/telegram-export/import', { chats: chosen().map((c) => c.key), files: mode }));
        } else if (t.closest('[data-tx-into]')) {
            const chat = job.chats.find((c) => c.key === t.closest('[data-tx-into]').dataset.txInto);
            if (chat) openChooser(chat);
        } else if (t.closest('[data-tx-open]')) navigate(`#/messages/${encodeURIComponent(t.closest('[data-tx-open]').dataset.txOpen)}`);
    });
}

onLanguageChange(() => document.body.dataset.page === PAGE && render());

export async function showTelegramExport() {
    await ready; // the address may be the first page opened
    wire(root());
    render();
    await refresh();
}
