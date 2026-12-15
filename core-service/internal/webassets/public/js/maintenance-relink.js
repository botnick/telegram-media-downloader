// Tools → Recovery: message links (#144).
//
// Catalog entries without their Telegram message (a reindexed file whose
// name has no message number) cannot open their message and are not
// recognised by backfills. "Scan" reads the chat history (nothing is
// downloaded) and matches them with the import matcher; a person reviews
// the unsure ones, then "Link" rewrites only catalog fields.
//
// GET    /api/maintenance/relink        job, counts, entries, unlinked total
// POST   /api/maintenance/relink/scan   { groupId? }  (empty = every chat)
// POST   /api/maintenance/relink/apply  { matched, skip[], picks[], fill }
// POST   /api/maintenance/relink/cancel
// DELETE /api/maintenance/relink
// WS     relink_progress                { job, counts }
import { ws } from './ws.js';
import { api } from './api.js';
import { state } from './store.js';
import { showToast, escapeHtml } from './utils.js';
import { t as i18nT, tf as i18nTf } from './i18n.js';

const $ = (id) => document.getElementById(id);
const MAX_LISTED = 200;
let _wired = false;
let _status = null;
const _skip = new Set(); // matched download ids left out
const _picks = new Map(); // review download id → message id
let _fill = true;
let _scope = '';

function fmtSize(n) {
    if (!Number.isFinite(n) || n <= 0) return '';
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
    reviewed: () => i18nT('relink.method.reviewed', 'chosen by you'),
};

function messageLabel(m) {
    return [`#${m.messageId}`, m.name, fmtDate(m.date), fmtSize(m.size)].filter(Boolean).join(' · ');
}

function fileLabel(e) {
    return `${escapeHtml(e.path || e.name || `#${e.downloadId}`)} <small class="text-tg-textSecondary">${escapeHtml(fmtSize(e.size))}</small>`;
}

function running(j) {
    return j && (j.state === 'scanning' || j.state === 'applying');
}

function chatOptions() {
    const groups = (state.groups || []).filter((g) => g && g.id != null);
    groups.sort((a, b) => String(a.name || a.id).localeCompare(String(b.name || b.id)));
    return groups
        .map(
            (g) =>
                `<option value="${escapeHtml(String(g.id))}" ${String(g.id) === _scope ? 'selected' : ''}>${escapeHtml(g.name || String(g.id))}</option>`,
        )
        .join('');
}

function section(key, title, help, items, render, open = false) {
    if (!items.length) return '';
    const shown = items.slice(0, MAX_LISTED);
    const more =
        items.length > shown.length
            ? `<p class="text-[11px] text-tg-textSecondary mt-1">${escapeHtml(i18nTf('import.list.more', { shown: shown.length, total: items.length }, `Showing ${shown.length} of ${items.length}.`))}</p>`
            : '';
    return `<details class="mt-2 bg-tg-bg/30 rounded-lg p-2" data-relink-list="${key}" ${open ? 'open' : ''}>
        <summary class="cursor-pointer text-xs text-tg-text font-medium">${escapeHtml(title)} (${items.length.toLocaleString()})</summary>
        ${help ? `<p class="text-[11px] text-tg-textSecondary mt-1">${escapeHtml(help)}</p>` : ''}
        <ul class="mt-2 space-y-1.5 text-xs">${shown.map((e) => `<li class="flex flex-wrap items-center gap-x-2 gap-y-1 break-all">${render(e)}</li>`).join('')}</ul>${more}
    </details>`;
}

function selectedCount(entries) {
    let n = 0;
    for (const e of entries) {
        if (e.status === 'matched' && !_skip.has(e.downloadId)) n++;
        if (e.status === 'review' && _picks.get(e.downloadId)) n++;
    }
    return n;
}

function render() {
    const card = $('relink-card');
    if (!card) return;
    const s = _status || {};
    const j = s.job || null;
    const entries = Array.isArray(s.entries) ? s.entries : [];
    const unlinked = Number(s.unlinked || 0);
    const busy = running(j);
    let html = `<h2 class="text-tg-text text-base font-semibold">${escapeHtml(i18nT('relink.title', 'Message links'))}</h2>
        <p class="text-xs text-tg-textSecondary mt-0.5">${escapeHtml(
            i18nT(
                'relink.help',
                'Find the Telegram message of files that lost it, such as files added by Re-index from disk whose name has no message number. The chat history is read, nothing is downloaded, and files, folders and download history stay as they are. The same scan fills in Telegram details older entries lack, so backfills recognise them.',
            ),
        )}</p>
        <p class="text-xs mt-2 ${unlinked ? 'text-tg-text' : 'text-tg-textSecondary'}" id="relink-unlinked">${escapeHtml(
            unlinked
                ? i18nTf('relink.unlinked', { n: unlinked.toLocaleString() }, `${unlinked} files are not linked to a message.`)
                : i18nT('relink.none', 'Every file is linked to its message.'),
        )}</p>
        <div class="mt-3 flex items-center gap-2 flex-wrap">
            <select id="relink-scope" class="tg-input text-xs px-2 py-1 max-w-[16rem]" aria-label="${escapeHtml(i18nT('relink.scope', 'Chats to scan'))}" ${busy ? 'disabled' : ''}>
                <option value="">${escapeHtml(i18nT('relink.scope_all', 'All chats with unlinked files'))}</option>
                ${chatOptions()}
            </select>
            <button id="relink-scan-btn" type="button" class="tg-btn-secondary text-xs px-3 py-1.5 inline-flex items-center gap-1.5" ${busy ? 'disabled' : ''}>
                <i class="ri-search-line" aria-hidden="true"></i><span>${escapeHtml(i18nT('relink.scan', 'Scan'))}</span>
            </button>
            ${busy ? `<button id="relink-cancel-btn" type="button" class="tg-btn-secondary text-xs px-3 py-1.5">${escapeHtml(i18nT('common.cancel', 'Cancel'))}</button>` : ''}
            ${j && !busy ? `<button id="relink-clear-btn" type="button" class="tg-btn-secondary text-xs px-3 py-1.5">${escapeHtml(i18nT('relink.clear', 'Clear results'))}</button>` : ''}
        </div>`;
    if (j) {
        const chats = Array.isArray(j.chats) ? j.chats : [];
        html += `<ul class="mt-3 space-y-1 text-[11px] text-tg-textSecondary">${chats
            .map((ch) => {
                const st =
                    ch.state === 'scanning'
                        ? i18nTf('relink.chat_scanning', { n: Number(ch.messagesScanned || 0).toLocaleString() }, `reading history… ${ch.messagesScanned || 0} messages`)
                        : ch.state === 'error'
                          ? i18nTf('relink.chat_error', { msg: ch.error || '' }, `could not read history: ${ch.error || ''}`)
                          : ch.state === 'done'
                            ? i18nTf('relink.chat_done', { n: Number(ch.messagesScanned || 0).toLocaleString() }, `${ch.messagesScanned || 0} messages read`)
                            : i18nT('relink.chat_waiting', 'waiting');
                return `<li><span class="text-tg-text">${escapeHtml(ch.name || ch.groupId)}</span> · ${escapeHtml(i18nTf('relink.chat_unlinked', { n: ch.unlinked || 0 }, `${ch.unlinked || 0} unlinked`))} · <span class="${ch.state === 'error' ? 'text-red-400' : ''}">${escapeHtml(st)}</span></li>`;
            })
            .join('')}</ul>`;
        if (j.state === 'applying') {
            const total = Number(j.applied?.total || 0);
            const done = Number(j.applied?.done || 0) + Number(j.applied?.skipped || 0) + Number(j.applied?.failed || 0);
            html += `<div class="mt-3 h-2 bg-tg-bg/60 rounded overflow-hidden"><div class="h-full bg-tg-blue transition-all" style="width:${total ? Math.round((done / total) * 100) : 5}%"></div></div>`;
        }
        if (j.state === 'error' && j.error) {
            html += `<p class="mt-2 text-xs text-red-400">${escapeHtml(j.error)}</p>`;
        }
        if (j.state === 'done' && j.applied) {
            const a = j.applied;
            html += `<p class="mt-3 text-xs text-tg-text" id="relink-result">${escapeHtml(
                i18nTf(
                    'relink.done',
                    { linked: a.done || 0, skipped: a.skipped || 0, failed: a.failed || 0, filled: a.filled || 0 },
                    `Linked ${a.done || 0} files; ${a.skipped || 0} skipped because their message already has an entry; ${a.failed || 0} failed; Telegram details filled in for ${a.filled || 0} entries.`,
                ),
            )}</p>`;
            if (Array.isArray(a.errors) && a.errors.length) {
                html += `<ul class="mt-1 text-[11px] text-red-400 pl-4" style="list-style:disc">${a.errors.map((x) => `<li class="break-all">${escapeHtml(x)}</li>`).join('')}</ul>`;
            }
        }
        if (!busy && (j.state === 'ready' || j.state === 'done')) {
            const by = (st) => entries.filter((e) => e.status === st);
            const method = (e) => `<em class="text-tg-textSecondary">${escapeHtml(METHOD[e.method]?.() || e.method || '')}</em>`;
            html += section(
                'matched',
                i18nT('relink.list.matched', 'Matched'),
                i18nT('relink.list.matched_help', 'Untick a file to leave it out.'),
                by('matched'),
                (e) => `<label class="inline-flex items-center gap-1.5"><input type="checkbox" data-relink-skip="${e.downloadId}" ${_skip.has(e.downloadId) ? '' : 'checked'} class="rounded border-tg-border bg-tg-bg accent-tg-blue"><span>${fileLabel(e)}</span></label><span aria-hidden="true">→</span><span>${escapeHtml(messageLabel(e.message || {}))}</span>${method(e)}`,
                true,
            );
            html += section(
                'review',
                i18nT('relink.list.review', 'To review'),
                i18nT('relink.list.review_help', 'Several messages have this size. Pick the right one, or leave it on “Skip”.'),
                by('review'),
                (e) => `<span>${fileLabel(e)}</span><select class="tg-input text-xs px-2 py-1" data-relink-pick="${e.downloadId}" aria-label="${escapeHtml(i18nT('import.list.pick', 'Message for this file'))}">
                    <option value="">${escapeHtml(i18nT('import.list.skip', 'Skip'))}</option>
                    ${(e.candidates || []).map((m) => `<option value="${m.messageId}" ${String(_picks.get(e.downloadId) || '') === String(m.messageId) ? 'selected' : ''}>${escapeHtml(messageLabel(m))}</option>`).join('')}
                </select>${method(e)}`,
                true,
            );
            html += section(
                'linked',
                i18nT('relink.list.linked', 'Linked'),
                '',
                by('linked'),
                (e) => `<span>${fileLabel(e)}</span><span aria-hidden="true">→</span><span>${escapeHtml(messageLabel(e.message || {}))}</span>`,
            );
            html += section(
                'duplicate',
                i18nT('relink.list.duplicate', 'Copy of a file already in the library'),
                i18nT('relink.list.duplicate_help', 'The matching message already has its own entry, so this file is a second copy. It is left as it is; Duplicates can remove it.'),
                by('duplicate'),
                (e) => `<span>${fileLabel(e)}</span>`,
            );
            html += section(
                'not_found',
                i18nT('relink.list.not_found', 'Not found on Telegram'),
                i18nT('relink.list.not_found_help', 'No message in the chat has a file of this size: it was deleted, the chat is no longer accessible, or the file came from elsewhere.'),
                by('not_found'),
                (e) => `<span>${fileLabel(e)}</span>`,
            );
            html += section(
                'unscanned',
                i18nT('relink.list.unscanned', 'Chat history not readable'),
                i18nT('relink.list.unscanned_help', 'The chat history could not be read (see the reason above). Try again once an account can open the chat.'),
                by('unscanned'),
                (e) => `<span>${fileLabel(e)}</span>`,
            );
            const n = selectedCount(entries);
            const fillable = Number(j.fillable || 0);
            if (n || fillable) {
                html += `<div class="mt-3 flex items-center gap-3 flex-wrap">
                    ${fillable ? `<label class="inline-flex items-center gap-1.5 text-xs text-tg-text cursor-pointer"><input id="relink-fill" type="checkbox" ${_fill ? 'checked' : ''} class="rounded border-tg-border bg-tg-bg accent-tg-blue"><span>${escapeHtml(i18nTf('relink.fill', { n: fillable.toLocaleString() }, `Also fill in Telegram details for ${fillable} linked entries`))}</span></label>` : ''}
                    <div class="flex-1"></div>
                    <button id="relink-apply-btn" type="button" class="tg-btn text-xs px-3 py-1.5 inline-flex items-center gap-1.5" ${n || (fillable && _fill) ? '' : 'disabled'}>
                        <i class="ri-link" aria-hidden="true"></i><span>${escapeHtml(i18nTf('relink.apply', { n: n.toLocaleString() }, `Link ${n} files`))}</span>
                    </button>
                </div>`;
            }
            if (j.state === 'ready' && !entries.length && !fillable) {
                html += `<p class="mt-3 text-xs text-tg-textSecondary">${escapeHtml(i18nT('relink.nothing', 'Nothing to change.'))}</p>`;
            }
        }
    }
    card.innerHTML = html;
}

async function refresh() {
    try {
        _status = await api.get('/api/maintenance/relink');
    } catch (e) {
        _status = _status || {};
        showToast(e?.message || String(e), 'error');
    }
    render();
}

async function scan() {
    _skip.clear();
    _picks.clear();
    try {
        await api.post('/api/maintenance/relink/scan', { groupId: _scope });
    } catch (e) {
        showToast(e?.data?.error || e?.message || String(e), 'error');
    }
    await refresh();
}

async function apply() {
    const picks = [..._picks.entries()].filter(([, m]) => m).map(([d, m]) => ({ downloadId: Number(d), messageId: Number(m) }));
    try {
        await api.post('/api/maintenance/relink/apply', {
            matched: true,
            skip: [..._skip].map(Number),
            picks,
            fill: _fill && Number(_status?.job?.fillable || 0) > 0,
        });
        _skip.clear();
        _picks.clear();
    } catch (e) {
        showToast(e?.data?.error || e?.message || String(e), 'error');
    }
    await refresh();
}

function wire() {
    const card = $('relink-card');
    if (!card) return;
    card.addEventListener('click', async (e) => {
        const id = e.target.closest('button')?.id;
        if (id === 'relink-scan-btn') await scan();
        else if (id === 'relink-apply-btn') await apply();
        else if (id === 'relink-cancel-btn') {
            await api.post('/api/maintenance/relink/cancel', {}).catch(() => {});
            await refresh();
        } else if (id === 'relink-clear-btn') {
            await api.delete('/api/maintenance/relink').catch(() => {});
            _skip.clear();
            _picks.clear();
            await refresh();
        }
    });
    card.addEventListener('change', (e) => {
        const el = e.target;
        if (el.id === 'relink-scope') {
            _scope = el.value;
            return;
        }
        if (el.id === 'relink-fill') _fill = el.checked;
        else if (el.dataset.relinkSkip) {
            const id = Number(el.dataset.relinkSkip);
            if (el.checked) _skip.delete(id);
            else _skip.add(id);
        } else if (el.dataset.relinkPick) {
            _picks.set(Number(el.dataset.relinkPick), el.value);
        } else return;
        render();
    });
    ws.on('relink_progress', (m) => {
        const wasRunning = running(_status?.job);
        _status = { ..._status, job: m?.job || null, counts: m?.counts || {} };
        if (wasRunning && !running(_status.job)) refresh();
        else render();
    });
}

export function init() {
    if (!_wired) {
        _wired = true;
        wire();
    }
    refresh();
}
