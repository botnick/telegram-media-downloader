// Archive locations (#127) — Maintenance → Backup card, plus the
// "Move to archive" / "Restore from archive" actions the library calls.
//
// An archive location is a folder on the server (external drive, second
// disk, NAS mount). Moving a file there copies it, verifies its SHA-256 and
// only then removes the original; the library entry stays, marked archived.
// GET/POST /api/archive-locations, DELETE /api/archive-locations/:id,
// POST /api/archive-locations/:id/move|scan, POST /api/archived/restore.
// Job progress arrives over WS `archive_job`.

import { ws } from './ws.js';
import { api } from './api.js';
import { showToast, escapeHtml, formatBytes } from './utils.js';
import { openSheet, confirmSheet } from './sheet.js';
import { t as i18nT, tf as i18nTf } from './i18n.js';
import { loadRules, rulesHtml, waitingAt, wireRules } from './archive-rules.js';

let card = null;
let locations = [];
let job = null;
let wsWired = false;

function errText(e) {
    return e?.data?.error || e?.error || e?.message || i18nT('archive.err.failed', 'Something went wrong.');
}

function jobLine(j) {
    if (!j || !j.kind) return '';
    const kind = {
        move: i18nT('archive.job.move', 'Moving to archive'),
        auto: i18nT('archive.job.move', 'Moving to archive'),
        restore: i18nT('archive.job.restore', 'Restoring from archive'),
        scan: i18nT('archive.job.scan', 'Scanning for moved files'),
    }[j.kind] || j.kind;
    const counts = i18nTf(
        'archive.job.counts',
        { done: j.done || 0, total: j.total || 0, skipped: j.skipped || 0, failed: j.failed || 0 },
        `${j.done || 0}/${j.total || 0} done · ${j.skipped || 0} skipped · ${j.failed || 0} failed`,
    );
    const state = j.running
        ? i18nT('archive.job.running', 'running')
        : j.error
          ? i18nT('archive.job.stopped', 'stopped')
          : i18nT('archive.job.finished', 'finished');
    const errors = (j.errors || []).slice(0, 5).map((e) => `<li>${escapeHtml(e)}</li>`).join('');
    return `<div class="fb-banner ${j.failed || j.error ? 'fb-banner--error' : j.running ? 'fb-banner--pending' : 'fb-banner--ok'} mt-3" role="status">
        <i class="${j.running ? 'ri-loader-4-line animate-spin' : 'ri-archive-line'}" aria-hidden="true"></i>
        <div class="min-w-0 text-xs">
            <div class="font-semibold">${escapeHtml(kind)} — ${escapeHtml(state)}</div>
            <div>${escapeHtml(counts)}</div>
            ${j.error ? `<div>${escapeHtml(j.error)}</div>` : ''}
            ${errors ? `<ul class="list-disc ml-4 mt-1">${errors}</ul>` : ''}
        </div>
        ${j.running && j.kind !== 'auto' ? `<button type="button" class="cr-link text-xs ml-auto" data-ar-stop>${escapeHtml(i18nT('ar.stop', 'Stop'))}</button>` : ''}
    </div>`;
}

function render() {
    if (!card) return;
    const rows = locations
        .map(
            (l) => `<div class="flex items-center justify-between gap-3 py-2 border-t border-tg-border/40 first:border-t-0">
            <div class="min-w-0">
                <div class="text-sm text-tg-text font-medium flex items-center gap-2">
                    <span class="truncate">${escapeHtml(l.name)}</span>
                    <span class="text-[11px] px-1.5 py-0.5 rounded ${l.online ? 'bg-tg-green/15 text-tg-green' : 'bg-tg-orange/15 text-tg-orange'}">${escapeHtml(l.online ? i18nT('archive.online', 'Connected') : i18nT('archive.offline', 'Not connected'))}</span>
                </div>
                <div class="text-xs text-tg-textSecondary truncate font-mono">${escapeHtml(l.path)}</div>
                <div class="text-xs text-tg-textSecondary">${escapeHtml(i18nTf('archive.files', { n: l.files || 0, size: formatBytes(l.bytes || 0) }, `${l.files || 0} files · ${formatBytes(l.bytes || 0)}`))}${l.free != null ? ` · ${escapeHtml(i18nTf('ar.free', { size: formatBytes(l.free) }, `Free: ${formatBytes(l.free)}`))}` : ''}</div>
                ${waitingAt(l.id) ? `<div class="text-xs text-tg-textSecondary">${escapeHtml(waitingAt(l.id))}</div>` : ''}
            </div>
            <div class="flex items-center gap-2 shrink-0">
                <button type="button" class="tg-btn-secondary text-xs px-2.5 py-1" data-ar-scan="${escapeHtml(l.id)}" ${l.online ? '' : 'disabled'} title="${escapeHtml(i18nT('archive.scan_help', 'Find files you moved here yourself and keep their library entries'))}">${escapeHtml(i18nT('archive.scan', 'Scan'))}</button>
                <button type="button" class="cr-link text-xs" data-ar-remove="${escapeHtml(l.id)}">${escapeHtml(i18nT('archive.remove', 'Remove'))}</button>
            </div>
        </div>`,
        )
        .join('');
    card.innerHTML = `
        <div class="flex items-start justify-between gap-3 flex-wrap">
            <div class="min-w-0">
                <h2 class="text-tg-text text-base font-semibold">${escapeHtml(i18nT('archive.title', 'Archive locations'))}</h2>
                <p class="text-xs text-tg-textSecondary mt-0.5">${escapeHtml(i18nT('archive.subtitle', 'Move older downloads to another drive or a NAS folder and keep them in the library. Archived files are never removed from the catalog or downloaded again; select files or a chat in the library and choose Move to archive.'))}</p>
            </div>
            <button type="button" class="tg-btn text-xs px-3 py-1.5 inline-flex items-center gap-1.5" data-ar-add>
                <i class="ri-add-line" aria-hidden="true"></i><span>${escapeHtml(i18nT('archive.add', 'Add location'))}</span>
            </button>
        </div>
        <div class="mt-3">${rows || `<p class="text-xs text-tg-textSecondary">${escapeHtml(i18nT('archive.empty', 'No archive locations yet.'))}</p>`}</div>
        ${jobLine(job)}
        ${rulesHtml(locations)}`;
}

export async function loadLocations() {
    try {
        const r = await api.get('/api/archive-locations');
        locations = r?.locations || [];
        job = r?.job || null;
        if (card?.isConnected) await loadRules();
    } catch {
        locations = [];
    }
    render();
    return locations;
}

export function openAdd(added = loadLocations) {
    const box = document.createElement('form');
    box.className = 'aw-form';
    box.noValidate = true;
    box.innerHTML = `
        <label class="cd-label" for="ar-name">${escapeHtml(i18nT('archive.name', 'Name'))}</label>
        <input id="ar-name" class="tg-input aw-input" maxlength="80" placeholder="${escapeHtml(i18nT('archive.name_placeholder', 'External drive'))}">
        <label class="cd-label" for="ar-path">${escapeHtml(i18nT('archive.path', 'Folder on the server'))}</label>
        <input id="ar-path" class="tg-input aw-input font-mono" placeholder="/mnt/archive">
        <p class="cd-help">${escapeHtml(i18nT('archive.path_help', 'The full path as the server sees it. In Docker, mount the drive into the container first (for example - /mnt/usb:/archive) and enter /archive.'))}</p>
        <div class="aw-error hidden" role="alert" data-ar-error></div>
        <div class="aw-footer">
            <button type="button" class="aw-cancel" data-ar-close>${escapeHtml(i18nT('common.cancel', 'Cancel'))}</button>
            <button type="submit" class="tg-btn aw-primary">${escapeHtml(i18nT('archive.add', 'Add location'))}</button>
        </div>`;
    const handle = openSheet({ title: i18nT('archive.add', 'Add location'), content: box, size: 'sm' });
    box.querySelector('[data-ar-close]').addEventListener('click', () => handle.close());
    box.addEventListener('submit', async (e) => {
        e.preventDefault();
        const err = box.querySelector('[data-ar-error]');
        try {
            await api.post('/api/archive-locations', {
                name: box.querySelector('#ar-name').value,
                path: box.querySelector('#ar-path').value,
            });
            handle.close();
            showToast(i18nT('archive.added', 'Archive location added'), 'success');
            added();
        } catch (ex) {
            err.textContent = errText(ex);
            err.classList.remove('hidden');
        }
    });
}

async function remove(id) {
    const l = locations.find((x) => x.id === id);
    const ok = await confirmSheet({
        title: i18nT('archive.remove_title', 'Remove archive location?'),
        message: i18nTf('archive.remove_body', { name: l?.name || '' }, `“${l?.name || ''}” is removed from the app. Files in the folder are not touched.`),
        confirmLabel: i18nT('archive.remove', 'Remove'),
        danger: true,
    });
    if (!ok) return;
    try {
        await api.delete(`/api/archive-locations/${encodeURIComponent(id)}`);
        loadLocations();
    } catch (e) {
        showToast(errText(e), 'error', 8000);
    }
}

async function scan(id) {
    try {
        const r = await api.post(`/api/archive-locations/${encodeURIComponent(id)}/scan`, {});
        job = r?.job || job;
        render();
    } catch (e) {
        showToast(errText(e), 'error', 8000);
    }
}

function wireWS() {
    if (wsWired) return;
    wsWired = true;
    ws.on('archive_job', (m) => {
        job = m?.job || m?.payload?.job || job;
        // Not while somebody chooses something in the card.
        if (!card?.contains(document.activeElement?.closest('select, input'))) render();
        if (job && !job.running) {
            loadLocations();
            window.dispatchEvent(new CustomEvent('tgdl:archive-changed'));
            if (job.kind === 'auto') return; // nobody waits for it
            const msg = i18nTf(
                'archive.job.done_toast',
                { done: job.done || 0, failed: job.failed || 0 },
                `Archive job finished: ${job.done || 0} done, ${job.failed || 0} failed.`,
            );
            showToast(msg, job.failed ? 'warning' : 'success', 6000);
        }
    });
}

/**
 * Ask for a location and move the selection there.
 * @param {{ids?: number[], groupId?: string}} selection
 */
export async function openMoveToArchive(selection) {
    wireWS();
    await loadLocations();
    const online = locations.filter((l) => l.online);
    if (!online.length) {
        showToast(
            locations.length
                ? i18nT('archive.none_online', 'No archive location is connected right now.')
                : i18nT('archive.none', 'Add an archive location first: Settings → Tools → Backup & sync → Backup.'),
            'warning',
            8000,
        );
        return;
    }
    const count = selection.ids?.length;
    const box = document.createElement('form');
    box.className = 'aw-form';
    box.innerHTML = `
        <p class="cd-help">${escapeHtml(
            count
                ? i18nTf('archive.move_help_n', { n: count }, `${count} files are copied to the archive, checked, and then removed from the downloads folder. They stay in the library.`)
                : i18nT('archive.move_help_chat', "This chat's downloaded files are copied to the archive, checked, and then removed from the downloads folder. They stay in the library."),
        )}</p>
        <label class="cd-label" for="ar-target">${escapeHtml(i18nT('archive.target', 'Archive location'))}</label>
        <select id="ar-target" class="tg-input aw-input">${online.map((l) => `<option value="${escapeHtml(l.id)}">${escapeHtml(l.name)} — ${escapeHtml(l.path)}</option>`).join('')}</select>
        <div class="aw-footer">
            <button type="button" class="aw-cancel" data-ar-close>${escapeHtml(i18nT('common.cancel', 'Cancel'))}</button>
            <button type="submit" class="tg-btn aw-primary">${escapeHtml(i18nT('archive.move', 'Move to archive'))}</button>
        </div>`;
    const handle = openSheet({ title: i18nT('archive.move', 'Move to archive'), content: box, size: 'sm' });
    box.querySelector('[data-ar-close]').addEventListener('click', () => handle.close());
    box.addEventListener('submit', async (e) => {
        e.preventDefault();
        const id = box.querySelector('#ar-target').value;
        try {
            await api.post(`/api/archive-locations/${encodeURIComponent(id)}/move`, selection);
            handle.close();
            showToast(i18nT('archive.move_started', 'Moving to the archive… you can keep using the app.'), 'info', 5000);
        } catch (ex) {
            showToast(errText(ex), 'error', 8000);
        }
    });
}

/**
 * Copy archived files back into the downloads folder.
 * @param {{ids?: number[], groupId?: string}} selection
 */
export async function restoreFromArchive(selection) {
    wireWS();
    const ok = await confirmSheet({
        title: i18nT('archive.restore_title', 'Restore from archive?'),
        message: i18nT('archive.restore_body', 'The files are copied back into the downloads folder and removed from the archive location. Its drive must be connected.'),
        confirmLabel: i18nT('archive.restore', 'Restore from archive'),
    });
    if (!ok) return;
    try {
        await api.post('/api/archived/restore', selection);
        showToast(i18nT('archive.restore_started', 'Restoring from the archive…'), 'info', 5000);
    } catch (e) {
        showToast(errText(e), 'error', 8000);
    }
}

export async function init() {
    card = document.getElementById('archive-locations-card');
    if (!card) return;
    wireWS();
    if (!card.dataset.wired) {
        card.dataset.wired = '1';
        card.addEventListener('click', (e) => {
            const scanBtn = e.target.closest('[data-ar-scan]');
            const removeBtn = e.target.closest('[data-ar-remove]');
            if (e.target.closest('[data-ar-stop]')) void api.post('/api/archive-job/stop', {}).catch(() => {});
            else if (e.target.closest('[data-ar-add]')) openAdd();
            else if (scanBtn) scan(scanBtn.dataset.arScan);
            else if (removeBtn) remove(removeBtn.dataset.arRemove);
        });
        wireRules(card, () => locations, render);
    }
    await loadLocations();
}
