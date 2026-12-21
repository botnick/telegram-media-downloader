// Import an existing collection into a chat (#129): #/import/<groupId>.
// Scan a server folder against the chat's history (metadata only), review
// the matches, then register the files so backfills do not download them
// again. Talks to GET/POST/DELETE /api/import*.

import { api } from './api.js';
import { escapeHtml, showToast } from './utils.js';
import { t as i18nT, tf as i18nTf } from './i18n.js';
import { navigate } from './router.js';

let cur = null; // { groupId, name, status, folder, mode, skip:Set, picks:Map }
let timer = null;

function root() {
    let el = document.getElementById('page-import');
    if (!el) {
        el = document.createElement('div');
        el.id = 'page-import';
        el.className = 'hidden';
        document.getElementById('content-area')?.appendChild(el);
    }
    return el;
}

function fmtSize(n) {
    if (!Number.isFinite(n)) return '';
    const u = ['B', 'KB', 'MB', 'GB', 'TB'];
    let i = 0;
    while (n >= 1024 && i < u.length - 1) {
        n /= 1024;
        i++;
    }
    return `${n >= 10 || i === 0 ? Math.round(n) : n.toFixed(1)} ${u[i]}`;
}

function fmtDate(sec) {
    return sec ? new Date(sec * 1000).toLocaleDateString([], { year: 'numeric', month: 'short', day: 'numeric' }) : '';
}

const METHOD = {
    message_id: () => i18nT('import.method.message_id', 'message ID in the name'),
    name_size: () => i18nT('import.method.name_size', 'same name and size'),
    normalized_name: () => i18nT('import.method.normalized_name', 'similar name, same size'),
    size_only: () => i18nT('import.method.size_only', 'same size only'),
};

function messageLabel(m) {
    return [m.name || `#${m.messageId}`, fmtDate(m.date), fmtSize(m.size)].filter(Boolean).join(' · ');
}

function job() {
    return cur?.status?.job || null;
}

function ownJob() {
    const j = job();
    return j && String(j.groupId) === String(cur.groupId) ? j : null;
}

function running(j) {
    return j && (j.state === 'scanning' || j.state === 'applying');
}

function formHtml(disabled) {
    return `
        <form class="im-card im-form" data-im-scan>
            <label class="im-label" for="im-folder">${escapeHtml(i18nT('import.folder.label', 'Folder on the server'))}</label>
            <div class="im-row">
                <input id="im-folder" name="folder" class="tg-input im-input" required autocomplete="off" spellcheck="false"
                    placeholder="/data/old-downloads/My chat" value="${escapeHtml(cur.folder || '')}" ${disabled ? 'disabled' : ''}>
                <button type="submit" class="tg-btn im-btn" ${disabled ? 'disabled' : ''}><i class="ri-search-line" aria-hidden="true"></i><span>${escapeHtml(i18nT('import.scan', 'Scan'))}</span></button>
            </div>
            <p class="im-help">${escapeHtml(i18nT('import.folder.help', 'The full path as the server sees it (with Docker, a path inside the container). Use the folder of this one chat; subfolders are included. The scan reads the chat\'s history from Telegram without downloading anything.'))}</p>
        </form>`;
}

function progressHtml(j) {
    const stage =
        j.state === 'applying'
            ? i18nTf('import.progress.apply', { done: j.applied.done + j.applied.skipped + j.applied.failed, total: j.applied.total }, `Importing ${j.applied.done} of ${j.applied.total}`)
            : j.stage === 'files'
              ? i18nTf('import.progress.files', { n: j.filesFound.toLocaleString() }, `Looking at files: ${j.filesFound}`)
              : j.stage === 'history'
                ? i18nTf('import.progress.history', { n: j.messagesScanned.toLocaleString(), media: j.mediaFound.toLocaleString() }, `Reading chat history: ${j.messagesScanned} messages, ${j.mediaFound} with media`)
                : i18nT('import.progress.match', 'Matching…');
    return `<div class="im-card im-progress" role="status">
        <i class="ri-loader-4-line im-spin" aria-hidden="true"></i><span>${escapeHtml(stage)}</span>
        <button type="button" class="tg-btn-secondary im-btn" data-im-cancel>${escapeHtml(i18nT('import.cancel', 'Cancel'))}</button>
    </div>`;
}

function countsHtml(c) {
    const tile = (key, icon, label, help) => `<div class="im-tile im-tile--${key}" title="${escapeHtml(help)}">
        <i class="${icon}" aria-hidden="true"></i><strong>${(c[key] || 0).toLocaleString()}</strong><span>${escapeHtml(label)}</span></div>`;
    return `<div class="im-tiles">
        ${tile('matched', 'ri-checkbox-circle-line', i18nT('import.count.matched', 'Matched'), i18nT('import.count.matched_help', 'Files matched to one message with confidence.'))}
        ${tile('review', 'ri-question-line', i18nT('import.count.review', 'To review'), i18nT('import.count.review_help', 'Files that could belong to more than one message, or match on size only. Pick the message or skip.'))}
        ${tile('unmatched', 'ri-file-unknow-line', i18nT('import.count.unmatched', 'No match'), i18nT('import.count.unmatched_help', 'Local files with no message of the same size in this chat.'))}
        ${tile('missing', 'ri-download-cloud-2-line', i18nT('import.count.missing', 'Not in the folder'), i18nT('import.count.missing_help', 'Media in the chat that this folder does not have and the library does not have yet.'))}
        ${tile('already', 'ri-archive-line', i18nT('import.count.already', 'Already in library'), i18nT('import.count.already_help', 'Files whose message is already in the library.'))}
    </div>`;
}

function modeHtml(j) {
    const opts = [
        ['copy', i18nT('import.mode.copy', 'Copy into the downloads folder'), i18nT('import.mode.copy_help', 'The original folder stays as it is.')],
        ['move', i18nT('import.mode.move', 'Move into the downloads folder'), i18nT('import.mode.move_help', 'Files leave the original folder.')],
    ];
    if (j.inDownloads) opts.push(['in_place', i18nT('import.mode.in_place', 'Keep them where they are'), i18nT('import.mode.in_place_help', 'The folder is inside the downloads folder: files are registered in place.')]);
    if (j.archiveLocation)
        opts.push([
            'archive',
            i18nTf('import.mode.archive', { name: j.archiveName || '' }, `Register at the archive location “${j.archiveName || ''}”`),
            i18nT('import.mode.archive_help', 'Files stay on the archive drive and are never downloaded again.'),
        ]);
    if (!opts.some(([v]) => v === cur.mode)) cur.mode = j.inDownloads ? 'in_place' : j.archiveLocation ? 'archive' : 'copy';
    return `<fieldset class="im-card im-modes"><legend class="im-label">${escapeHtml(i18nT('import.mode.title', 'What to do with matched files'))}</legend>
        ${opts
            .map(
                ([v, label, help]) => `<label class="im-mode">
            <input type="radio" name="im-mode" value="${v}" ${cur.mode === v ? 'checked' : ''}>
            <span><strong>${escapeHtml(label)}</strong><small>${escapeHtml(help)}</small></span></label>`,
            )
            .join('')}
    </fieldset>`;
}

function more(total, shown) {
    return total > shown ? `<p class="im-help">${escapeHtml(i18nTf('import.list.more', { shown, total }, `Showing ${shown} of ${total}.`))}</p>` : '';
}

function matchedHtml(list, total) {
    if (!list.length) return '';
    return `<details class="im-card im-list" open>
        <summary>${escapeHtml(i18nT('import.list.matched', 'Matched files'))} (${total.toLocaleString()})</summary>
        <p class="im-help">${escapeHtml(i18nT('import.list.matched_help', 'Untick a file to leave it out.'))}</p>
        <ul>${list
            .map(
                (m) => `<li class="im-item">
            <label><input type="checkbox" data-im-skip="${escapeHtml(m.file.rel)}" ${cur.skip.has(m.file.rel) ? '' : 'checked'}>
            <span class="im-file">${escapeHtml(m.file.rel)}</span></label>
            <span class="im-arrow" aria-hidden="true">→</span>
            <span class="im-msg">${escapeHtml(messageLabel(m.message))} <em>${escapeHtml(METHOD[m.method]?.() || m.method)}</em></span></li>`,
            )
            .join('')}</ul>${more(total, list.length)}
    </details>`;
}

function reviewHtml(list, total) {
    if (!list.length) return '';
    return `<details class="im-card im-list" open>
        <summary>${escapeHtml(i18nT('import.list.review', 'To review'))} (${total.toLocaleString()})</summary>
        <p class="im-help">${escapeHtml(i18nT('import.list.review_help', 'Pick the message each file belongs to. Left on “Skip”, the file is not imported.'))}</p>
        <ul>${list
            .map((r) => {
                const chosen = cur.picks.get(r.file.rel) || '';
                return `<li class="im-item">
            <span class="im-file">${escapeHtml(r.file.rel)} <small>${escapeHtml(fmtSize(r.file.size))}</small></span>
            <select class="tg-input im-select" data-im-pick="${escapeHtml(r.file.rel)}" aria-label="${escapeHtml(i18nT('import.list.pick', 'Message for this file'))}">
                <option value="">${escapeHtml(i18nT('import.list.skip', 'Skip'))}</option>
                ${r.candidates.map((c) => `<option value="${c.messageId}" ${String(chosen) === String(c.messageId) ? 'selected' : ''}>${escapeHtml(messageLabel(c))}</option>`).join('')}
            </select>
            <em class="im-method">${escapeHtml(METHOD[r.method]?.() || r.method)}</em></li>`;
            })
            .join('')}</ul>${more(total, list.length)}
    </details>`;
}

function plainListHtml(key, title, items, total, render) {
    if (!items.length) return '';
    return `<details class="im-card im-list" data-im-list="${key}">
        <summary>${escapeHtml(title)} (${total.toLocaleString()})</summary>
        <ul>${items.map((x) => `<li class="im-item im-item--plain">${render(x)}</li>`).join('')}</ul>${more(total, items.length)}
    </details>`;
}

function selectedCount() {
    const matched = cur.status?.counts?.matched || 0;
    return Math.max(0, matched - cur.skip.size) + [...cur.picks.values()].filter(Boolean).length;
}

// Only the button changes when a box is ticked: re-rendering would close
// the lists and lose the scroll position.
function updateApply() {
    const btn = root().querySelector('[data-im-apply]');
    if (!btn) return;
    const n = selectedCount();
    btn.disabled = !n;
    btn.querySelector('span').textContent = i18nTf('import.apply', { n: n.toLocaleString() }, `Import ${n} files`);
}

function resultHtml(j, s) {
    const c = s.counts || {};
    const l = s.lists || {};
    const done = j.state === 'done';
    const a = j.applied || {};
    const selected = selectedCount();
    return `
        ${done ? `<div class="im-card im-done" role="status"><i class="ri-checkbox-circle-fill" aria-hidden="true"></i><span>${escapeHtml(i18nTf('import.done', { done: a.done, skipped: a.skipped, failed: a.failed }, `Imported ${a.done}, already there ${a.skipped}, failed ${a.failed}.`))}</span></div>` : ''}
        ${a.errors?.length ? `<details class="im-card im-errors" open><summary>${escapeHtml(i18nT('import.errors', 'Problems'))}</summary><ul>${a.errors.map((e) => `<li>${escapeHtml(e)}</li>`).join('')}</ul></details>` : ''}
        <p class="im-help">${escapeHtml(i18nTf('import.summary', { files: j.filesFound.toLocaleString(), messages: j.messagesScanned.toLocaleString(), media: j.mediaFound.toLocaleString() }, `${j.filesFound} files in the folder, ${j.messagesScanned} messages read, ${j.mediaFound} with media.`))}</p>
        ${countsHtml(c)}
        ${(c.matched || 0) + (c.review || 0) > 0 ? modeHtml(j) : ''}
        ${matchedHtml(l.matched || [], c.matched || 0)}
        ${reviewHtml(l.review || [], c.review || 0)}
        ${(c.matched || 0) + (c.review || 0) > 0 ? `<div class="im-actions"><button type="button" class="tg-btn im-btn" data-im-apply ${selected ? '' : 'disabled'}><i class="ri-folder-download-line" aria-hidden="true"></i><span>${escapeHtml(i18nTf('import.apply', { n: selected.toLocaleString() }, `Import ${selected} files`))}</span></button></div>` : ''}
        ${plainListHtml('unmatched', i18nT('import.list.unmatched', 'Files with no match'), l.unmatched || [], c.unmatched || 0, (f) => `<span class="im-file">${escapeHtml(f.rel)}</span> <small>${escapeHtml(fmtSize(f.size))}</small>`)}
        ${plainListHtml('missing', i18nT('import.list.missing', 'Media not in the folder'), l.missing || [], c.missing || 0, (m) => `<span class="im-msg">${escapeHtml(messageLabel(m))}</span>`)}
        ${plainListHtml('already', i18nT('import.list.already', 'Already in the library'), l.already || [], c.already || 0, (f) => `<span class="im-file">${escapeHtml(f.rel)}</span>`)}
        ${
            c.missing
                ? `<div class="im-card im-next"><p>${escapeHtml(i18nT('import.missing_help', 'To download what the folder does not have, run a full history backfill: files imported here are recognised and not downloaded again.'))}</p>
            <button type="button" class="tg-btn-secondary im-btn" data-im-backfill><i class="ri-history-line" aria-hidden="true"></i><span>${escapeHtml(i18nT('import.backfill', 'Download the missing media'))}</span></button></div>`
                : ''
        }
        <div class="im-actions"><button type="button" class="tg-btn-secondary im-btn" data-im-clear>${escapeHtml(i18nT('import.new_scan', 'New scan'))}</button></div>`;
}

function render() {
    const el = root();
    if (!cur) return;
    el.classList.add('im-page');
    const j = job();
    const other = j && !ownJob();
    let body;
    if (other) {
        body = `<div class="im-card im-note"><i class="ri-information-line" aria-hidden="true"></i><span>${escapeHtml(
            running(j)
                ? i18nTf('import.other_running', { name: j.groupName || j.groupId }, `An import for “${j.groupName || j.groupId}” is running. One import at a time.`)
                : i18nTf('import.other_open', { name: j.groupName || j.groupId }, `The import for “${j.groupName || j.groupId}” is still open. One import at a time.`),
        )}</span>
            ${running(j) ? `<button type="button" class="tg-btn-secondary im-btn" data-im-cancel>${escapeHtml(i18nT('import.cancel', 'Cancel'))}</button>` : `<button type="button" class="tg-btn-secondary im-btn" data-im-clear>${escapeHtml(i18nT('import.discard', 'Discard it'))}</button>`}
            <button type="button" class="tg-btn-secondary im-btn" data-im-goto="${escapeHtml(j.groupId)}">${escapeHtml(i18nT('import.open_other', 'Open it'))}</button></div>`;
    } else if (!j) {
        body = formHtml(false);
    } else if (running(j)) {
        body = `<p class="im-help im-folder-line"><i class="ri-folder-line" aria-hidden="true"></i> ${escapeHtml(j.folder)}</p>${progressHtml(j)}`;
    } else if (j.state === 'error' || j.state === 'cancelled') {
        body = `<div class="im-card im-note im-note--error" role="alert"><i class="ri-error-warning-line" aria-hidden="true"></i><span>${escapeHtml(
            j.state === 'cancelled' ? i18nT('import.cancelled', 'The import was cancelled.') : j.error || i18nT('import.failed', 'The import failed.'),
        )}</span></div>`;
        if (cur.status.counts) body += resultHtml(j, cur.status);
        else {
            cur.folder = cur.folder || j.folder;
            body += formHtml(false);
        }
    } else {
        body = `<p class="im-help im-folder-line"><i class="ri-folder-line" aria-hidden="true"></i> ${escapeHtml(j.folder)}</p>${resultHtml(j, cur.status)}`;
    }
    el.innerHTML = `<div class="im-intro"><p>${escapeHtml(
        i18nT('import.intro', 'Match files you already downloaded (with this app or another one) to their messages in this chat, so they are registered in the library and never downloaded again.'),
    )}</p></div>${body}`;
}

async function refresh() {
    try {
        cur.status = await api.get('/api/import');
    } catch (e) {
        showToast(e?.data?.error || e?.message || i18nT('import.load_failed', 'Could not load the import'), 'error');
        cur.status = { job: null };
    }
    render();
    clearTimeout(timer);
    if (running(job()) && document.body.dataset.page === 'import') timer = setTimeout(refresh, 1200);
}

async function scan(folder) {
    cur.folder = folder;
    try {
        cur.status = await api.post('/api/import/scan', { groupId: cur.groupId, folder });
        cur.skip = new Set();
        cur.picks = new Map();
    } catch (e) {
        showToast(e?.data?.error || e?.message || i18nT('import.scan_failed', 'Could not start the scan'), 'error');
        return;
    }
    refresh();
}

async function apply() {
    const picks = [...cur.picks.entries()].filter(([, id]) => id).map(([file, id]) => ({ file, messageId: Number(id) }));
    try {
        await api.post('/api/import/apply', { mode: cur.mode, matched: true, skip: [...cur.skip], picks });
        cur.picks = new Map();
        cur.skip = new Set();
    } catch (e) {
        showToast(e?.data?.error || e?.message || i18nT('import.apply_failed', 'Could not import'), 'error');
        return;
    }
    refresh();
}

async function startBackfill() {
    try {
        const { startHistory } = await import('./backfill.js');
        await startHistory({ groupId: cur.groupId, mode: 'rescan' });
        showToast(i18nT('import.backfill_started', 'Backfill started: files already imported are skipped.'), 'success');
        navigate('#/backfill');
    } catch (e) {
        if (e?.userCancelled) return;
        showToast(e?.data?.error || e?.message || i18nT('import.backfill_failed', 'Could not start the backfill'), 'error');
    }
}

let wired = false;
function wire() {
    if (wired) return;
    wired = true;
    const el = root();
    el.addEventListener('submit', (e) => {
        const form = e.target.closest('[data-im-scan]');
        if (!form || !cur) return;
        e.preventDefault();
        const folder = form.folder.value.trim();
        if (folder) scan(folder);
    });
    el.addEventListener('click', async (e) => {
        if (!cur) return;
        const t = e.target;
        if (t.closest('[data-im-cancel]')) {
            await api.post('/api/import/cancel', {}).catch(() => {});
            return void refresh();
        }
        if (t.closest('[data-im-clear]')) {
            await api.delete('/api/import').catch((err) => showToast(err?.data?.error || err?.message, 'error'));
            return void refresh();
        }
        if (t.closest('[data-im-apply]')) return void apply();
        if (t.closest('[data-im-backfill]')) return void startBackfill();
        const go = t.closest('[data-im-goto]');
        if (go) return void navigate(`#/import/${encodeURIComponent(go.dataset.imGoto)}`);
    });
    el.addEventListener('change', (e) => {
        if (!cur) return;
        const t = e.target;
        if (t.name === 'im-mode') cur.mode = t.value;
        else if (t.matches('[data-im-skip]')) {
            if (t.checked) cur.skip.delete(t.dataset.imSkip);
            else cur.skip.add(t.dataset.imSkip);
            updateApply();
        } else if (t.matches('[data-im-pick]')) {
            cur.picks.set(t.dataset.imPick, t.value);
            updateApply();
        }
    });
}

export async function showImport({ groupId, name }) {
    root();
    wire();
    if (!cur || cur.groupId !== String(groupId)) {
        cur = { groupId: String(groupId), name, status: { job: null }, folder: '', mode: '', skip: new Set(), picks: new Map() };
    }
    render();
    await refresh();
}
