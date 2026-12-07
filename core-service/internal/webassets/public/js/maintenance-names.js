// Tools → Recovery: chat names and folder names (#136).
//
// "Refresh chat names" runs POST /api/maintenance/resync-dialogs and shows
// its progress (resync_dialogs_* events), the chats it named, the lists
// Telegram could not page through, and the chats it could not name.
//
// "Check folders" reads GET /api/maintenance/folder-names: for each chat,
// which of its folders move into the folder named after it. "Rename folders"
// runs POST /api/maintenance/folder-names for the ticked chats and shows its
// progress (folder_names_* events) and the files left where they were.
import { ws } from './ws.js';
import { api } from './api.js';
import { showToast, escapeHtml } from './utils.js';
import { confirmSheet } from './sheet.js';
import { t as i18nT, tf as i18nTf } from './i18n.js';

const $ = (id) => document.getElementById(id);
let _wired = false;
let _plan = [];
const MAX_LISTED = 50;

function progress(prefix, m) {
    const bar = $(`${prefix}-progress-bar`);
    const box = $(`${prefix}-progress`);
    const txt = $(`${prefix}-progress-text`);
    box?.classList.remove('hidden');
    txt?.classList.remove('hidden');
    const total = Number(m?.total || 0);
    const done = Number(m?.processed || 0);
    if (bar) bar.style.width = total > 0 ? `${Math.min(100, Math.round((done / total) * 100))}%` : '5%';
    if (txt) txt.textContent = i18nTf('maintenance.recovery.progress', { processed: done, total }, `${done} / ${total}`);
}

function hideProgress(prefix) {
    $(`${prefix}-progress`)?.classList.add('hidden');
    $(`${prefix}-progress-text`)?.classList.add('hidden');
}

function list(items, line) {
    const shown = items.slice(0, MAX_LISTED).map((it) => `<li class="break-all">${line(it)}</li>`);
    if (items.length > MAX_LISTED) {
        shown.push(`<li>${escapeHtml(i18nTf('maintenance.names.more', { n: items.length - MAX_LISTED }, `…and ${items.length - MAX_LISTED} more`))}</li>`);
    }
    return `<ul class="pl-4 space-y-1 text-tg-textSecondary" style="list-style:disc">${shown.join('')}</ul>`;
}

function showNamesResult(m) {
    const box = $('names-result');
    if (!box) return;
    box.classList.remove('hidden');
    if (m?.error) {
        box.innerHTML = `<p class="text-red-400">${escapeHtml(i18nTf('maintenance.failed', { msg: m.error }, `Failed: ${m.error}`))}</p>`;
        return;
    }
    const failed = Array.isArray(m?.failed) ? m.failed : [];
    const warnings = Array.isArray(m?.warnings) ? m.warnings : [];
    let html = `<p class="text-tg-text">${escapeHtml(
        i18nTf('maintenance.names.done', { updated: m?.updated || 0, scanned: m?.scanned || 0 }, `Named ${m?.updated || 0} of ${m?.scanned || 0} chats.`),
    )}</p>`;
    if (warnings.length) {
        html += `<p class="text-tg-text mt-2">${escapeHtml(i18nT('maintenance.names.warnings', 'Telegram did not return every chat list in full; chats missing from them were asked for one by one:'))}</p>`;
        html += list(warnings, (w) => escapeHtml(w));
    }
    if (failed.length) {
        html += `<p class="text-tg-text mt-2">${escapeHtml(i18nTf('maintenance.names.failed', { n: failed.length }, `${failed.length} chats could not be named:`))}</p>`;
        html += list(failed, (f) => `<span class="text-tg-text">${escapeHtml(String(f.id))}</span> — ${escapeHtml(f.error || '')}`);
    }
    box.innerHTML = html;
}

async function refreshNames() {
    const btn = $('names-refresh-btn');
    if (btn) btn.disabled = true;
    $('names-result')?.classList.add('hidden');
    try {
        await api.post('/api/maintenance/resync-dialogs', { renamed: $('names-renamed')?.checked === true });
        progress('names', { processed: 0, total: 0 });
    } catch (e) {
        if (btn) btn.disabled = false;
        showToast(i18nTf('maintenance.failed', { msg: e.message }, `Failed: ${e.message}`), 'error');
    }
}

function statusText(c) {
    if (c.status === 'name_unknown') return i18nT('maintenance.folders.name_unknown', 'Name not known yet: refresh chat names first.');
    if (c.status === 'shared') {
        return i18nTf('maintenance.folders.shared', { folders: (c.shared || []).join(', ') }, `Other chats also use ${(c.shared || []).join(', ')}, so it stays.`);
    }
    let text = i18nTf(
        'maintenance.folders.move',
        { from: (c.from || []).join(', '), to: c.to, n: c.files },
        `${(c.from || []).join(', ')} → ${c.to} (${c.files} files)`,
    );
    if (c.archived) text += ' · ' + i18nTf('maintenance.folders.archived', { n: c.archived }, `${c.archived} archived`);
    if (c.shared?.length) {
        text += ' · ' + i18nTf('maintenance.folders.shared', { folders: c.shared.join(', ') }, `Other chats also use ${c.shared.join(', ')}, so it stays.`);
    }
    return text;
}

function renderPlan() {
    const box = $('folders-list');
    if (!box) return;
    const movable = _plan.filter((c) => c.status === 'move');
    $('folders-select-all-wrap')?.classList.toggle('hidden', movable.length === 0);
    $('folders-apply-btn')?.classList.toggle('hidden', movable.length === 0);
    if (!_plan.length) {
        box.innerHTML = `<p class="text-xs text-tg-textSecondary">${escapeHtml(i18nT('maintenance.folders.none', 'Every chat folder already has the chat name.'))}</p>`;
        return;
    }
    box.innerHTML = _plan
        .map((c) => {
            const name = escapeHtml(c.name || c.id);
            const check =
                c.status === 'move'
                    ? `<input type="checkbox" data-folder-id="${escapeHtml(c.id)}" class="mt-0.5 rounded border-tg-border bg-tg-bg accent-tg-blue" checked>`
                    : '<span class="w-4 shrink-0"></span>';
            return `<label class="flex items-start gap-2 bg-tg-bg/30 rounded-lg p-2 cursor-pointer">
                ${check}
                <span class="min-w-0">
                    <span class="block text-sm text-tg-text truncate">${name}</span>
                    <span class="block text-xs text-tg-textSecondary break-all">${escapeHtml(statusText(c))}</span>
                </span>
            </label>`;
        })
        .join('');
}

async function checkFolders() {
    const btn = $('folders-check-btn');
    if (btn) btn.disabled = true;
    try {
        const r = await api.get('/api/maintenance/folder-names');
        _plan = Array.isArray(r?.chats) ? r.chats : [];
        renderPlan();
    } catch (e) {
        showToast(i18nTf('maintenance.failed', { msg: e.message }, `Failed: ${e.message}`), 'error');
    } finally {
        if (btn) btn.disabled = false;
    }
}

function selectedFolderIds() {
    return [...document.querySelectorAll('#folders-list input[data-folder-id]:checked')].map((el) => el.dataset.folderId);
}

async function renameFolders() {
    const ids = selectedFolderIds();
    if (!ids.length) return;
    const files = _plan.filter((c) => ids.includes(c.id)).reduce((n, c) => n + (c.files || 0), 0);
    const ok = await confirmSheet({
        title: i18nT('maintenance.folders.confirm_title', 'Rename folders?'),
        message: i18nTf(
            'maintenance.folders.confirm_body',
            { chats: ids.length, files },
            `Move ${files} files of ${ids.length} chats into folders with the chat names. Downloads pause until the files are moved.`,
        ),
        confirmLabel: i18nT('maintenance.folders.apply', 'Rename folders'),
    });
    if (!ok) return;
    const btn = $('folders-apply-btn');
    if (btn) btn.disabled = true;
    $('folders-result')?.classList.add('hidden');
    try {
        await api.post('/api/maintenance/folder-names', { ids, confirm: true });
        progress('folders', { processed: 0, total: files });
    } catch (e) {
        if (btn) btn.disabled = false;
        showToast(i18nTf('maintenance.failed', { msg: e.message }, `Failed: ${e.message}`), 'error');
    }
}

const SKIP_REASONS = {
    name_taken: ['maintenance.folders.skip.name_taken', 'a file with that name is already in the new folder'],
    missing: ['maintenance.folders.skip.missing', 'the file is missing'],
    in_use: ['maintenance.folders.skip.in_use', 'another program has the file open'],
    being_saved: ['maintenance.folders.skip.being_saved', 'the file is still being saved'],
    archive_offline: ['maintenance.folders.skip.archive_offline', 'its archive drive is not connected'],
    symlink: ['maintenance.folders.skip.symlink', 'the new folder is a link'],
    not_a_file: ['maintenance.folders.skip.not_a_file', 'not a regular file'],
};

function showFoldersResult(m) {
    const box = $('folders-result');
    if (!box) return;
    box.classList.remove('hidden');
    if (m?.error) {
        box.innerHTML = `<p class="text-red-400">${escapeHtml(i18nTf('maintenance.failed', { msg: m.error }, `Failed: ${m.error}`))}</p>`;
        return;
    }
    let html = `<p class="text-tg-text">${escapeHtml(
        i18nTf('maintenance.folders.done', { moved: m?.moved || 0, skipped: m?.skipped || 0 }, `Moved ${m?.moved || 0} files; ${m?.skipped || 0} stayed where they were.`),
    )}</p>`;
    const left = [];
    for (const c of m?.chats || []) {
        for (const [reason, n] of Object.entries(c.skipped || {})) {
            const [key, fallback] = SKIP_REASONS[reason] || ['', reason];
            left.push({ name: c.name || c.id, n, why: key ? i18nT(key, fallback) : fallback });
        }
    }
    if (left.length) html += list(left, (x) => `${escapeHtml(x.name)}: ${x.n} — ${escapeHtml(x.why)}`);
    box.innerHTML = html;
}

function wireWs() {
    ws.on('resync_dialogs_progress', (m) => progress('names', m.progress || m));
    ws.on('resync_dialogs_done', (m) => {
        hideProgress('names');
        const btn = $('names-refresh-btn');
        if (btn) btn.disabled = false;
        showNamesResult(m);
    });
    ws.on('folder_names_progress', (m) => progress('folders', m.progress || m));
    ws.on('folder_names_done', async (m) => {
        hideProgress('folders');
        const btn = $('folders-apply-btn');
        if (btn) btn.disabled = false;
        showFoldersResult(m);
        if (!m?.error) await checkFolders();
    });
}

// A job started before the page opened keeps showing its progress.
async function resumeRunning() {
    for (const [prefix, url, btnId] of [
        ['names', '/api/maintenance/resync-dialogs/status', 'names-refresh-btn'],
        ['folders', '/api/maintenance/folder-names/status', 'folders-apply-btn'],
    ]) {
        try {
            const s = await api.get(url);
            if (s?.running) {
                progress(prefix, s.progress || {});
                const btn = $(btnId);
                if (btn) btn.disabled = true;
            }
        } catch {
            /* status is informational only */
        }
    }
}

export function init() {
    if (!_wired) {
        _wired = true;
        wireWs();
        $('names-refresh-btn')?.addEventListener('click', refreshNames);
        $('folders-check-btn')?.addEventListener('click', checkFolders);
        $('folders-apply-btn')?.addEventListener('click', renameFolders);
        $('folders-select-all')?.addEventListener('change', (e) => {
            document.querySelectorAll('#folders-list input[data-folder-id]').forEach((el) => {
                el.checked = e.target.checked;
            });
        });
    }
    resumeRunning();
}
