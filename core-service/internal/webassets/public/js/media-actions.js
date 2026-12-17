// Telegram media actions (#147), shared by the gallery tile menu, the media
// viewer and the conversation view:
//   - Download from Telegram (the message's media has no local file),
//   - Redownload from Telegram (the local file is incomplete / corrupt),
//   - Verify local file,
//   - Open the original message in Telegram / copy its t.me link.
// Downloads land on the message's own catalog entry (same id, pin, tags);
// "Download original" (saving the local file in the browser) is separate.

import { api } from './api.js';
import { state } from './store.js';
import { ws } from './ws.js';
import { t as i18nT, tf as i18nTf } from './i18n.js';
import { showToast } from './utils.js';
import { isPeerRow } from './media-url.js';

// Story rows use message keys from 2^32 up (server telegram.StoryKeyBase).
const STORY_KEY_BASE = 2 ** 32;

/**
 * Normalises what a surface knows about one media item.
 *   file:      a gallery / viewer row ({ id, messageId, groupId, telegramLink, messageLink, storage, peer_id })
 *   groupId:   fallback chat id (per-chat gallery rows carry none)
 *   present:   false when the item is known to have no local file
 */
export function telegramTarget(file, { groupId = '', present } = {}) {
    if (!file) return null;
    const messageId = Number(file.messageId) || 0;
    const gid = String(file.groupId || file.group_id || groupId || state.currentGroupId || '');
    const storage = file.storage || '';
    return {
        file,
        groupId: gid,
        messageId,
        link: typeof file.telegramLink === 'string' ? file.telegramLink : '',
        downloadId: file.id != null && !isPeerRow(file) ? file.id : null,
        peer: isPeerRow(file),
        story: file.type === 'stories' || messageId >= STORY_KEY_BASE,
        linked: messageId > 0 && messageId < STORY_KEY_BASE && !!gid,
        unlinked: file.messageLink === 'unlinked',
        archived: storage === 'archived' || storage === 'offline',
        present: present ?? (storage !== 'missing' && file.id != null),
    };
}

function noLinkReason() {
    return i18nT('media_actions.no_link', 'Private chats and basic groups have no message links');
}

/**
 * Menu entries ({ icon, label, run, reason }) for one item, in the shape
 * the gallery tile menu renders. `onChange(payload)` runs when a queued
 * download finishes (payload = the download_complete event).
 */
export function telegramMenuItems(target, { onChange } = {}) {
    if (!target || target.peer || target.story) return [];
    const admin = state.role === 'admin';
    if (!target.linked) {
        if (!target.unlinked || !admin) return [];
        return [
            {
                icon: 'ri-download-cloud-2-line',
                label: i18nT('media_actions.download', 'Download from Telegram'),
                reason: i18nT('viewer.not_linked', 'Not linked to a Telegram message'),
                run: () => {},
            },
        ];
    }
    const reason = target.link ? '' : noLinkReason();
    const items = [
        {
            icon: 'ri-telegram-line',
            label: i18nT('media_actions.open_telegram', 'Open in Telegram'),
            reason,
            run: () => openTelegramLink(target.link),
        },
        {
            icon: 'ri-links-line',
            label: i18nT('media_actions.copy_link', 'Copy Telegram link'),
            reason,
            run: () => copyTelegramLink(target.link),
        },
    ];
    if (!admin || target.archived) return items;
    if (target.present && target.downloadId != null) {
        items.push({
            icon: 'ri-shield-check-line',
            label: i18nT('media_actions.verify', 'Verify local file'),
            run: () => verifyLocalFile(target, { onChange }),
        });
        items.push({
            icon: 'ri-refresh-line',
            label: i18nT('media_actions.redownload', 'Redownload from Telegram'),
            run: () => queueTelegramDownload(target, { redownload: true, onChange }),
        });
    } else {
        items.push({
            icon: 'ri-download-cloud-2-line',
            label: i18nT('media_actions.download', 'Download from Telegram'),
            run: () => queueTelegramDownload(target, { onChange }),
        });
    }
    return items;
}

export function openTelegramLink(link) {
    if (!link) return void showToast(noLinkReason(), 'info');
    window.open(link, '_blank', 'noopener,noreferrer');
}

async function _copy(text) {
    try {
        await navigator.clipboard.writeText(text);
        return true;
    } catch {
        // Clipboard API needs a secure context; plain-HTTP LAN installs
        // fall back to a hidden textarea.
        try {
            const ta = document.createElement('textarea');
            ta.value = text;
            ta.style.position = 'fixed';
            ta.style.opacity = '0';
            document.body.appendChild(ta);
            ta.select();
            const ok = document.execCommand('copy');
            ta.remove();
            return ok;
        } catch {
            return false;
        }
    }
}

export async function copyTelegramLink(link) {
    if (!link) return void showToast(noLinkReason(), 'info');
    if (await _copy(link)) showToast(i18nT('media_actions.link_copied', 'Telegram link copied'), 'success');
    else showToast(link, 'info', 8000);
}

// ---- completion watch -------------------------------------------------
// A queued download reports back through the download_complete event of
// the same chat + message.

const WATCH_MS = 30 * 60 * 1000;
const _watch = new Map(); // "groupId:messageId" -> { fns:Set, timer }
let _wsWired = false;

function _key(groupId, messageId) {
    return `${groupId}:${Number(messageId)}`;
}

function _wire() {
    if (_wsWired) return;
    _wsWired = true;
    ws.on('download_complete', (m) => {
        const p = m?.payload || m || {};
        if (p.groupId == null || p.messageId == null) return;
        const key = _key(p.groupId, p.messageId);
        const entry = _watch.get(key);
        if (!entry) return;
        _watch.delete(key);
        clearTimeout(entry.timer);
        showToast(
            i18nTf(
                'media_actions.done',
                { name: p.fileName || '' },
                `Downloaded from Telegram: ${p.fileName || ''}`,
            ),
            'success',
        );
        for (const fn of entry.fns) {
            try {
                fn(p);
            } catch (e) {
                console.error('media action refresh:', e);
            }
        }
    });
}

export function watchTelegramDownload(groupId, messageId, fn) {
    _wire();
    const key = _key(groupId, messageId);
    let entry = _watch.get(key);
    if (!entry) {
        entry = { fns: new Set() };
        _watch.set(key, entry);
    }
    clearTimeout(entry.timer);
    entry.timer = setTimeout(() => _watch.delete(key), WATCH_MS);
    if (fn) entry.fns.add(fn);
}

/**
 * Queues the media of one message (or redownloads it). Resolves to the
 * server's per-item result, or null on a failed request.
 */
export async function queueTelegramDownload(target, { redownload = false, onChange } = {}) {
    if (!target?.linked) {
        showToast(i18nT('viewer.not_linked', 'Not linked to a Telegram message'), 'info');
        return null;
    }
    let r;
    try {
        const res = await api.post('/api/messages/download', {
            items: [{ groupId: target.groupId, messageId: target.messageId }],
            redownload,
        });
        r = res?.results?.[0];
    } catch (e) {
        r = e?.data?.results?.[0];
        if (!r) {
            showToast(e?.data?.error || e?.message || i18nT('media_actions.failed', 'Could not queue the download'), 'error');
            return null;
        }
    }
    if (!r) return null;
    const refresh = (payload) => {
        if (target.file) applyRefetched(target.file, payload);
        onChange?.(payload);
    };
    switch (r.status) {
        case 'queued':
            watchTelegramDownload(target.groupId, target.messageId, refresh);
            showToast(
                redownload
                    ? i18nT('media_actions.redownload_queued', 'Redownload queued — the file is replaced once the new copy is complete')
                    : i18nT('media_actions.download_queued', 'Download from Telegram queued'),
                'success',
            );
            break;
        case 'already_queued':
            watchTelegramDownload(target.groupId, target.messageId, refresh);
            showToast(i18nT('media_actions.already_queued', 'Already waiting in the download queue'), 'info');
            break;
        case 'intact':
            showToast(
                r.hashChecked
                    ? i18nT('media_actions.intact', 'The local file is intact — nothing to download again')
                    : i18nT('media_actions.intact_size', "The local file matches Telegram's size; no checksum is stored to compare"),
                'success',
                5000,
            );
            break;
        case 'present':
            showToast(i18nT('media_actions.present', 'Already downloaded — use Redownload to fetch it again'), 'info');
            break;
        default:
            showToast(r.error || i18nT('media_actions.failed', 'Could not queue the download'), 'error');
    }
    return r;
}

function _verifyProblem(v) {
    switch (v.status) {
        case 'missing':
            return i18nT('media_actions.verify.missing', 'The file is missing from the downloads folder.');
        case 'not_local':
            return i18nT('media_actions.verify.not_local', 'This entry has no local file.');
        case 'empty':
            return i18nT('media_actions.verify.empty', 'The file is empty (0 bytes).');
        case 'size_mismatch':
            return i18nTf(
                'media_actions.verify.size',
                { size: v.size, expected: v.expectedSize },
                `The file is ${v.size} bytes; Telegram reported ${v.expectedSize} bytes. It is probably incomplete.`,
            );
        case 'hash_mismatch':
            return i18nT('media_actions.verify.hash', 'The file content changed since it was downloaded (SHA-256 does not match). It is probably corrupt.');
        case 'archived':
            return i18nT('media_actions.verify.archived', 'The file was moved to an archive location.');
        case 'remote':
            return i18nT('media_actions.verify.remote', 'The file is kept on another cluster node.');
        default:
            return v.error
                ? `${i18nT('media_actions.verify.unreadable', 'The file could not be read.')} ${v.error}`
                : i18nT('media_actions.verify.unreadable', 'The file could not be read.');
    }
}

/** Verifies the local file of a catalog entry; offers a redownload when it is bad. */
export async function verifyLocalFile(target, { onChange } = {}) {
    if (target?.downloadId == null) return null;
    showToast(i18nT('media_actions.verifying', 'Verifying file…'), 'info', 1500);
    let v;
    try {
        v = await api.post(`/api/downloads/${encodeURIComponent(target.downloadId)}/verify`, {}, { timeoutMs: 10 * 60_000 });
    } catch (e) {
        showToast(e?.data?.error || e?.message || i18nT('media_actions.verify.failed', 'Verify failed'), 'error');
        return null;
    }
    if (v.ok) {
        showToast(
            v.hashChecked
                ? i18nT('media_actions.verify.ok', 'File is intact (SHA-256 matches)')
                : i18nT('media_actions.verify.ok_size', 'File looks intact (size matches; no checksum on record)'),
            'success',
        );
        return v;
    }
    const problem = _verifyProblem(v);
    if (!v.canRedownload) {
        showToast(problem, 'warning', 6000);
        return v;
    }
    const { confirmSheet } = await import('./sheet.js');
    const go = await confirmSheet({
        title: i18nT('media_actions.verify.bad_title', 'File problem found'),
        message: `${problem}\n\n${i18nT('media_actions.verify.offer', 'Download a fresh copy from Telegram? The current file is replaced only after the new copy is complete.')}`,
        confirmLabel: i18nT('media_actions.redownload', 'Redownload from Telegram'),
    });
    if (go) await queueTelegramDownload(target, { redownload: true, onChange });
    return v;
}

/**
 * After a (re)download finished: point the row at the new file and
 * refresh its gallery tile and, if it is on screen, the viewer.
 */
export function applyRefetched(file, payload) {
    if (!file || !payload) return;
    const oldPath = file.fullPath;
    if (payload.filePath) {
        const p = String(payload.filePath).replace(/\\/g, '/');
        file.fullPath = p;
        file.path = p;
    }
    if (file.storage === 'missing') delete file.storage;
    if (payload.fileSize) file.size = payload.fileSize;
    if (file.id != null) {
        const tile = document.querySelector(`#media-grid .media-item[data-id="${CSS.escape(String(file.id))}"]`);
        if (tile) {
            if (tile.dataset.path === oldPath) tile.dataset.path = file.fullPath;
            for (const img of tile.querySelectorAll('img[src*="/api/thumbs/"]')) {
                const u = new URL(img.src, location.href);
                u.searchParams.set('v', String(Date.now()));
                img.src = u.pathname + u.search;
            }
        }
    }
    const modal = document.getElementById('media-modal');
    if (modal && !modal.classList.contains('hidden') && state.files?.[state.currentFileIndex] === file) {
        import('./viewer.js').then((V) => V.openMediaViewer(state.currentFileIndex)).catch(() => {});
    }
}
