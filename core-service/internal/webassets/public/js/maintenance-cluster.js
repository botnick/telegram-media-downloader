// Maintenance — Cluster mode (admin page).
//
// Four sections:
//   1. Pairing wizard — step-by-step inline card to add the first or
//      subsequent peer (URL + token/code, spinner, success/error state).
//   2. Identity — own peer_id (abbreviated + copy), display name
//      (editable), cluster token (revealable/copyable/rotatable).
//   3. Peers — list of paired remote peers with health chips, last-seen
//      time, paired date, Ping / Edit / Remove actions.
//      Self is ALWAYS filtered on the client side regardless of DB state.
//   4. Cross-peer dedup + audit log (unchanged).
//
// Live updates: server does not broadcast WS peer events yet, so the
// peer list is polled every POLL_MS ms while the panel is mounted.
// WS listeners for peer_added / peer_removed / peer_status are wired
// so they take effect automatically if the server side adds them later.

import { cardHead, switchRow, fieldRow } from './setting-rows.js';
import { ws } from './ws.js';
import { api } from './api.js';
import { showToast, escapeHtml, formatRelativeTime } from './utils.js';
import { openSheet, confirmSheet } from './sheet.js';
import { t as i18nT, tf as i18nTf } from './i18n.js';

const $ = (id) => document.getElementById(id);

let _wsWired = false;
let _pageWired = false;
let _peers = [];
let _identity = null;
let _tokenShown = false;
let _lastSweepStats = null;
let _pollTimer = null;

const POLL_MS = 30_000;
// Thresholds for status chip derivation from lastSeenAt timestamp.
const ONLINE_THRESHOLD_MS = 2 * 60 * 1000; // < 2 min = Online
const STALE_THRESHOLD_MS = 10 * 60 * 1000; // < 10 min = Stale

// ---- Helpers --------------------------------------------------------------

/**
 * Derive a status label + CSS class from the peer's stored status field
 * and lastSeenAt timestamp. Using lastSeenAt is more reliable than the
 * stored "status" column which only updates on explicit test/handshake.
 */
function _healthPill(peer) {
    const stored = peer.status;
    const last = peer.lastSeenAt
        ? typeof peer.lastSeenAt === 'number'
            ? peer.lastSeenAt
            : Date.parse(peer.lastSeenAt)
        : null;
    const age = last ? Date.now() - last : null;

    // Revoked is always shown regardless of timestamps.
    if (stored === 'revoked') {
        return {
            label: i18nT('cluster.peer.status.revoked', 'Revoked'),
            cls: 'bg-red-500/15 text-red-300',
            dot: 'bg-red-400',
        };
    }
    if (stored === 'paired_pending') {
        return {
            label: i18nT('cluster.peer.status.paired_pending', 'Pairing pending'),
            cls: 'bg-yellow-500/15 text-yellow-300',
            dot: 'bg-yellow-400',
        };
    }
    // Derive from age when we have a timestamp.
    if (age !== null) {
        if (age < ONLINE_THRESHOLD_MS) {
            return {
                label: i18nT('cluster.peer.status.online', 'Online'),
                cls: 'bg-green-500/15 text-green-300',
                dot: 'bg-green-400',
            };
        }
        if (age < STALE_THRESHOLD_MS) {
            return {
                label: i18nT('cluster.peer.status.stale', 'Stale'),
                cls: 'bg-yellow-500/15 text-yellow-300',
                dot: 'bg-yellow-400',
            };
        }
        return {
            label: i18nT('cluster.peer.status.offline', 'Offline'),
            cls: 'bg-tg-bg/50 text-tg-textSecondary',
            dot: 'bg-tg-textSecondary',
        };
    }
    // No timestamp at all — show stored status or Unknown.
    if (stored === 'online') {
        return {
            label: i18nT('cluster.peer.status.online', 'Online'),
            cls: 'bg-green-500/15 text-green-300',
            dot: 'bg-green-400',
        };
    }
    return {
        label: i18nT('cluster.peer.status.unknown', 'Unknown'),
        cls: 'bg-tg-bg/50 text-tg-textSecondary',
        dot: 'bg-tg-textSecondary',
    };
}

function _abbrevId(id) {
    if (!id) return '—';
    return id.length > 16 ? id.slice(0, 8) + '…' + id.slice(-4) : id;
}

function _renderPeerCard(p) {
    const pill = _healthPill(p);
    const lastSeen = p.lastSeenAt
        ? i18nTf('cluster.peer.last_seen', { ago: formatRelativeTime(p.lastSeenAt) })
        : i18nT('cluster.peer.never_seen', 'Never');
    const pairedDate = p.pairedAt
        ? i18nTf('cluster.peer.paired_at', { date: new Date(p.pairedAt).toLocaleDateString() })
        : '';
    const abbrev = _abbrevId(p.peerId);
    return `
        <div class="rounded-xl border border-tg-border/40 bg-tg-bg/30 p-3 space-y-2" data-peer-id="${escapeHtml(p.peerId)}">
            <div class="flex items-start justify-between gap-2 flex-wrap">
                <div class="min-w-0 flex-1">
                    <div class="flex items-center gap-2 flex-wrap">
                        <h4 class="text-sm font-semibold text-tg-text">${escapeHtml(p.name)}</h4>
                        <span class="inline-flex items-center gap-1 text-[10px] px-1.5 py-0.5 rounded-full ${pill.cls}">
                            <span class="w-1.5 h-1.5 rounded-full ${pill.dot}"></span>
                            ${escapeHtml(pill.label)}
                        </span>
                    </div>
                    <div class="text-[11px] text-tg-textSecondary mt-1 truncate" title="${escapeHtml(p.url)}">${escapeHtml(p.url)}</div>
                </div>
                <div class="flex gap-1 shrink-0">
                    <button class="tg-btn-ghost text-xs px-2 py-1 inline-flex items-center gap-1" data-act="ping" title="${escapeHtml(i18nT('cluster.peer.ping.title', 'Check reachability now'))}">
                        <i class="ri-radar-line"></i><span data-i18n="cluster.peer.ping">${escapeHtml(i18nT('cluster.peer.ping', 'Ping'))}</span>
                    </button>
                    <button class="tg-btn-ghost text-xs px-2 py-1 inline-flex items-center gap-1" data-act="edit">
                        <i class="ri-pencil-line"></i><span data-i18n="cluster.peer.edit">${escapeHtml(i18nT('cluster.peer.edit', 'Edit'))}</span>
                    </button>
                    <button class="tg-btn-ghost text-xs px-2 py-1 inline-flex items-center gap-1 text-red-300" data-act="remove">
                        <i class="ri-delete-bin-line"></i><span data-i18n="cluster.peer.remove">${escapeHtml(i18nT('cluster.peer.remove', 'Remove'))}</span>
                    </button>
                </div>
            </div>
            <div class="flex items-center gap-3 flex-wrap text-[10px] text-tg-textSecondary/80">
                <span class="inline-flex items-center gap-1 cursor-pointer hover:text-tg-text transition-colors" data-act="copy-id" title="${escapeHtml(i18nT('common.copy', 'Copy'))}">
                    <i class="ri-fingerprint-line"></i>
                    <code class="font-mono">${escapeHtml(abbrev)}</code>
                    <i class="ri-file-copy-line text-[9px]"></i>
                </span>
                <span class="inline-flex items-center gap-1">
                    <i class="ri-time-line"></i>${escapeHtml(lastSeen)}
                </span>
                ${pairedDate ? `<span class="inline-flex items-center gap-1"><i class="ri-link-m"></i>${escapeHtml(pairedDate)}</span>` : ''}
            </div>
            ${p.notes ? `<div class="text-[11px] text-tg-textSecondary italic border-t border-tg-border/20 pt-1.5">${escapeHtml(p.notes)}</div>` : ''}
        </div>`;
}

function _renderPeers() {
    const list = $('cluster-peers-list');
    const empty = $('cluster-peers-empty');
    if (!list || !empty) return;

    // Client-side self guard: never render self regardless of DB state.
    const selfId = _identity?.peerId;
    const peers = selfId ? _peers.filter((p) => p.peerId !== selfId) : _peers;

    if (!peers.length) {
        list.innerHTML = '';
        empty.classList.remove('hidden');
    } else {
        empty.classList.add('hidden');
        list.innerHTML = peers.map(_renderPeerCard).join('');
        list.querySelectorAll('[data-peer-id]').forEach((row) => {
            const pid = row.dataset.peerId;
            row.querySelector('[data-act="ping"]')?.addEventListener('click', (e) => {
                _pingPeer(pid, e.currentTarget);
            });
            row.querySelector('[data-act="edit"]')?.addEventListener('click', () => _editPeer(pid));
            row.querySelector('[data-act="remove"]')?.addEventListener('click', () =>
                _removePeer(pid),
            );
            row.querySelector('[data-act="copy-id"]')?.addEventListener('click', () =>
                _copyPeerId(pid),
            );
        });
    }
    _renderStats();
}

function _renderStats() {
    const peersEl = $('cluster-stat-peers');
    const onlineEl = $('cluster-stat-online');
    const conflictsEl = $('cluster-stat-conflicts');
    const sweepEl = $('cluster-stat-sweep');
    const selfId = _identity?.peerId;
    const peers = selfId ? _peers.filter((p) => p.peerId !== selfId) : _peers;
    if (peersEl) peersEl.textContent = String(peers.length);
    if (onlineEl) {
        const online = peers.filter((p) => {
            const pill = _healthPill(p);
            return pill.label === i18nT('cluster.peer.status.online', 'Online');
        }).length;
        onlineEl.textContent = peers.length ? `${online} / ${peers.length}` : '0';
    }
    if (conflictsEl) {
        const n = _lastSweepStats?.conflicts ?? 0;
        conflictsEl.textContent = String(n);
        conflictsEl.classList.toggle('text-tg-orange', n > 0);
        conflictsEl.classList.toggle('text-tg-text', n === 0);
    }
    if (sweepEl) {
        sweepEl.textContent = _lastSweepStats?.lastRunAt
            ? formatRelativeTime(_lastSweepStats.lastRunAt)
            : i18nT('cluster.sweep.never', 'Never');
    }
}

function _renderIdentity() {
    if (!_identity) return;
    const idEl = $('cluster-self-id');
    const idAbbrevEl = $('cluster-self-id-abbrev');
    const nameEl = $('cluster-self-name');
    const nameDisplayEl = $('cluster-self-name-display');
    if (idEl) idEl.textContent = _identity.peerId;
    if (idAbbrevEl) idAbbrevEl.textContent = _abbrevId(_identity.peerId);
    if (nameEl && document.activeElement !== nameEl) nameEl.value = _identity.name || '';
    if (nameDisplayEl)
        nameDisplayEl.textContent = _identity.name || _identity.peerId.slice(0, 12) || '—';
}

function _showNameEditor(show) {
    const editor = $('cluster-self-name-editor');
    const editBtn = $('cluster-self-name-edit');
    if (!editor) return;
    editor.classList.toggle('hidden', !show);
    editBtn?.classList.toggle('hidden', show);
    if (show) $('cluster-self-name')?.focus();
}

async function _copySelfId() {
    if (!_identity?.peerId) return;
    try {
        await navigator.clipboard.writeText(_identity.peerId);
        showToast(i18nT('cluster.identity.id.copied', 'Peer ID copied'));
    } catch (e) {
        showToast(e?.message || String(e));
    }
}

async function _copyPeerId(peerId) {
    try {
        await navigator.clipboard.writeText(peerId);
        showToast(i18nT('cluster.peer.id.copied', 'Peer ID copied'));
    } catch (e) {
        showToast(e?.message || String(e));
    }
}

async function _renderAudit() {
    const list = $('cluster-audit-list');
    const empty = $('cluster-audit-empty');
    if (!list || !empty) return;
    let entries = [];
    try {
        const r = await api.get('/api/cluster/audit?limit=30');
        entries = r?.entries || [];
    } catch {
        entries = [];
    }
    if (!entries.length) {
        list.innerHTML = '';
        empty.classList.remove('hidden');
        return;
    }
    empty.classList.add('hidden');
    list.innerHTML = entries
        .map((e) => {
            const ok = e.ok === 1 || e.ok === true;
            const ts = formatRelativeTime(e.ts);
            const cls = ok ? 'text-tg-textSecondary' : 'text-red-300';
            return `<div class="flex items-baseline gap-2 text-xs ${cls}">
                <span class="w-20 shrink-0 truncate">${escapeHtml(ts)}</span>
                <span class="w-20 shrink-0 truncate font-mono">${escapeHtml(e.kind)}</span>
                <span class="truncate">${escapeHtml(e.detail || '')}</span>
            </div>`;
        })
        .join('');
}

// ---- Pairing wizard (inline card) -----------------------------------------

/**
 * Render the inline pairing wizard card state.
 * States: idle | pairing | success | error
 */
function _setPairingState(state, data = {}) {
    const card = $('cluster-pair-card');
    if (!card) return;

    const idleEl = $('cluster-pair-idle');
    const inProgressEl = $('cluster-pair-progress');
    const successEl = $('cluster-pair-success');
    const errorEl = $('cluster-pair-error');

    [idleEl, inProgressEl, successEl, errorEl].forEach((el) => el?.classList.add('hidden'));

    switch (state) {
        case 'idle':
            idleEl?.classList.remove('hidden');
            break;
        case 'pairing':
            inProgressEl?.classList.remove('hidden');
            break;
        case 'success': {
            successEl?.classList.remove('hidden');
            const nameEl = $('cluster-pair-success-name');
            if (nameEl) nameEl.textContent = data.name || '';
            break;
        }
        case 'error': {
            errorEl?.classList.remove('hidden');
            const msgEl = $('cluster-pair-error-msg');
            if (msgEl) msgEl.textContent = data.message || '';
            break;
        }
    }
}

async function _submitPairing() {
    const urlInput = $('cluster-pair-url');
    const codeInput = $('cluster-pair-code');
    if (!urlInput || !codeInput) return;

    const url = urlInput.value.trim();
    const tokenOrCode = codeInput.value.trim();

    // Validate
    if (!url) {
        _setPairingState('error', {
            message: i18nT('cluster.error.bad_url', 'URL must start with http:// or https://'),
        });
        return;
    }
    if (!tokenOrCode) {
        _setPairingState('error', {
            message: i18nT(
                'cluster.error.bad_token',
                'Paste either a pairing code (6-16 alphanumeric) or a 32+ hex token',
            ),
        });
        return;
    }

    let body;
    if (/^[0-9a-f]{32,}$/i.test(tokenOrCode)) {
        body = { url, token: tokenOrCode };
    } else if (/^[A-Z0-9]{6,16}$/i.test(tokenOrCode)) {
        body = { url, pairingCode: tokenOrCode.toUpperCase() };
    } else {
        _setPairingState('error', {
            message: i18nT(
                'cluster.error.bad_token',
                'Paste either a pairing code (6-16 alphanumeric) or a 32+ hex token',
            ),
        });
        return;
    }

    _setPairingState('pairing');

    try {
        const r = await api.post('/api/cluster/peers', body);
        const peer = r?.peer;
        if (peer) {
            _setPairingState('success', { name: peer.name });
            urlInput.value = '';
            codeInput.value = '';
            await _loadPeers();
            _renderAudit();
        } else {
            _setPairingState('error', {
                message: i18nT('cluster.error.unknown', 'Unexpected response — try again'),
            });
        }
    } catch (e) {
        const code = e?.body?.code;
        const map = {
            bad_url: 'cluster.error.bad_url',
            bad_token: 'cluster.error.bad_token',
            unreachable: 'cluster.error.unreachable',
            token_invalid: 'cluster.error.token_invalid',
            self: 'cluster.error.self',
            duplicate: 'cluster.error.duplicate',
        };
        const i18nKey = map[code];
        _setPairingState('error', {
            message: i18nKey ? i18nT(i18nKey, e?.message || String(e)) : e?.message || String(e),
        });
    }
}

// ---- Actions --------------------------------------------------------------

async function _loadIdentity() {
    try {
        const r = await api.get('/api/cluster/identity');
        _identity = r;
        _renderIdentity();
    } catch (e) {
        showToast(e?.message || String(e));
    }
}

async function _loadPeers() {
    try {
        const r = await api.get('/api/cluster/peers');
        _peers = r?.peers || [];
        _renderPeers();
    } catch (e) {
        showToast(e?.message || String(e));
    }
}

async function _saveName() {
    const name = $('cluster-self-name')?.value?.trim();
    if (!name) return;
    try {
        const r = await api.put('/api/cluster/identity', { name });
        _identity = r;
        showToast(i18nT('common.saved', 'Saved'));
    } catch (e) {
        showToast(e?.message || String(e));
    }
}

async function _toggleToken() {
    const code = $('cluster-self-token');
    const btn = $('cluster-token-toggle');
    if (!code || !btn) return;
    if (_tokenShown) {
        code.textContent = '••••••••••••••••';
        btn.textContent = i18nT('cluster.identity.token.reveal', 'Show token');
        _tokenShown = false;
        return;
    }
    try {
        const r = await api.get('/api/cluster/identity/token');
        if (r?.token) {
            code.textContent = r.token;
            btn.textContent = i18nT('cluster.identity.token.hide', 'Hide');
            _tokenShown = true;
        }
    } catch (e) {
        showToast(e?.message || String(e));
    }
}

async function _copyToken() {
    try {
        const r = await api.get('/api/cluster/identity/token');
        if (r?.token && navigator.clipboard) {
            await navigator.clipboard.writeText(r.token);
            showToast(i18nT('cluster.identity.token.copied', 'Token copied'));
        }
    } catch (e) {
        showToast(e?.message || String(e));
    }
}

async function _setToken() {
    const node = document.createElement('div');
    node.innerHTML = `
        <p class="text-xs text-tg-textSecondary mb-3">${escapeHtml(i18nT('cluster.identity.token.set.help', 'Paste the cluster token from any peer already in the cluster. This peer will replace its own token with that value so they match — required before pairing them.'))}</p>
        <label class="block">
            <span class="text-xs text-tg-textSecondary">${escapeHtml(i18nT('cluster.identity.token', 'Cluster token'))}</span>
            <input id="set-token-input" type="text" autocomplete="off" spellcheck="false"
                   class="w-full bg-tg-bg/50 px-2 py-1.5 rounded text-sm mt-1 font-mono"
                   placeholder="${escapeHtml(i18nT('cluster.peer.token.placeholder', '32+ hex chars'))}" />
        </label>
        <div class="flex justify-end gap-2 pt-3">
            <button id="set-token-submit" class="tg-btn text-sm px-3 py-1.5">${escapeHtml(i18nT('cluster.identity.token.set.apply', 'Use this token'))}</button>
        </div>
        <div id="set-token-status" class="text-xs text-red-300 mt-1"></div>`;
    const sheet = openSheet({
        title: i18nT('cluster.identity.token.set', "Use cluster's token"),
        content: node,
        size: 'md',
    });
    const status = node.querySelector('#set-token-status');
    node.querySelector('#set-token-submit').addEventListener('click', async () => {
        const token = node.querySelector('#set-token-input').value.trim();
        if (!/^[0-9a-f]{32,}$/i.test(token)) {
            status.textContent = i18nT('cluster.error.bad_token', 'Token must be 32+ hex chars');
            return;
        }
        try {
            await api.post('/api/cluster/identity/set-token', { token });
            showToast(i18nT('cluster.identity.token.set.applied', 'Cluster token updated'));
            sheet.close?.();
            if (_tokenShown) {
                _tokenShown = false;
                await _toggleToken();
            }
        } catch (e) {
            status.textContent = e?.message || String(e);
        }
    });
}

async function _rotateToken() {
    const ok = await confirmSheet({
        title: i18nT('cluster.identity.token.rotate', 'Rotate token'),
        message: i18nT(
            'cluster.identity.token.rotate.confirm',
            'Rotate the cluster token? Every paired peer must re-pair against the new value.',
        ),
        confirmLabel: i18nT('cluster.identity.token.rotate', 'Rotate token'),
        confirmKind: 'danger',
    });
    if (!ok) return;
    try {
        await api.post('/api/cluster/identity/rotate-token');
        showToast(
            i18nT(
                'cluster.identity.token.rotated',
                'Token rotated. Re-pair every peer with the new value.',
            ),
        );
        if (_tokenShown) {
            _tokenShown = false;
            await _toggleToken();
        }
    } catch (e) {
        showToast(e?.message || String(e));
    }
}

async function _issuePairingCode() {
    try {
        const r = await api.post('/api/cluster/identity/pairing-code');
        if (r?.code) {
            const node = document.createElement('div');
            node.innerHTML = `
                <p class="text-xs text-tg-textSecondary mb-3">${escapeHtml(i18nT('cluster.pairing_code.help', 'Show this code to the operator on the other peer. Valid for 5 minutes — single use.'))}</p>
                <div class="bg-tg-bg/50 rounded text-center py-4 font-mono text-2xl tracking-widest select-all">${escapeHtml(r.code)}</div>
                <p class="text-[11px] text-tg-textSecondary mt-2 text-center">${escapeHtml(i18nT('cluster.pairing_code.expires', 'Expires in 5 minutes'))}</p>`;
            openSheet({
                title: i18nT('cluster.pairing_code.title', 'Pairing code'),
                content: node,
                size: 'sm',
            });
        }
    } catch (e) {
        showToast(e?.message || String(e));
    }
}

async function _pingPeer(peerId, btn) {
    const origHtml = btn?.innerHTML || '';
    if (btn) {
        btn.disabled = true;
        btn.innerHTML = `<i class="ri-loader-4-line animate-spin"></i><span>${escapeHtml(i18nT('cluster.peer.pinging', 'Pinging…'))}</span>`;
    }
    try {
        const r = await api.post(`/api/cluster/peers/${encodeURIComponent(peerId)}/test`);
        if (r?.ok && r?.payload) {
            showToast(
                i18nTf('cluster.peer.ping.ok', {
                    name: r.payload.name || peerId,
                    version: r.payload.version || '?',
                }),
                'success',
            );
        } else {
            showToast(
                i18nTf('cluster.peer.ping.fail', {
                    message: r?.code || r?.message || 'unreachable',
                }),
            );
        }
        _loadPeers();
        _renderAudit();
    } catch (e) {
        showToast(e?.message || String(e));
    } finally {
        if (btn) {
            btn.disabled = false;
            btn.innerHTML = origHtml;
        }
    }
}

function _editPeer(peerId) {
    const peer = _peers.find((p) => p.peerId === peerId);
    if (!peer) return;
    const node = document.createElement('div');
    node.innerHTML = `
        <div class="space-y-2">
            <label class="block">
                <span class="text-xs text-tg-textSecondary">${escapeHtml(i18nT('cluster.identity.name', 'Display name'))}</span>
                <input id="edit-peer-name" type="text" maxlength="64" class="w-full bg-tg-bg/50 px-2 py-1.5 rounded text-sm mt-1" />
            </label>
            <label class="block">
                <span class="text-xs text-tg-textSecondary">${escapeHtml(i18nT('cluster.peer.notes', 'Notes'))}</span>
                <textarea id="edit-peer-notes" maxlength="512" rows="2"
                    class="w-full bg-tg-bg/50 px-2 py-1.5 rounded text-sm mt-1"
                    placeholder="${escapeHtml(i18nT('cluster.peer.notes.placeholder', 'Optional reminder — purpose, location, owner'))}"></textarea>
            </label>
            <div class="flex justify-end gap-2 pt-1">
                <button id="edit-peer-save" class="tg-btn text-sm px-3 py-1.5">${escapeHtml(i18nT('cluster.peer.save', 'Save'))}</button>
            </div>
        </div>`;
    const sheet = openSheet({
        title: peer.name,
        content: node,
        size: 'md',
    });
    node.querySelector('#edit-peer-name').value = peer.name || '';
    node.querySelector('#edit-peer-notes').value = peer.notes || '';
    node.querySelector('#edit-peer-save').addEventListener('click', async () => {
        try {
            const patch = {
                name: node.querySelector('#edit-peer-name').value.trim(),
                notes: node.querySelector('#edit-peer-notes').value.trim(),
            };
            const r = await api.put(`/api/cluster/peers/${encodeURIComponent(peerId)}`, patch);
            if (r?.peer) {
                showToast(i18nTf('cluster.peer.saved', { name: r.peer.name }));
                sheet.close?.();
                _loadPeers();
            }
        } catch (e) {
            showToast(e?.message || String(e));
        }
    });
}

async function _removePeer(peerId) {
    const peer = _peers.find((p) => p.peerId === peerId);
    const ok = await confirmSheet({
        title: i18nT('cluster.peer.remove', 'Remove'),
        message: i18nTf('cluster.peer.remove.confirm', { name: peer?.name || peerId }),
        confirmLabel: i18nT('cluster.peer.remove', 'Remove'),
        confirmKind: 'danger',
    });
    if (!ok) return;
    try {
        await api.delete(`/api/cluster/peers/${encodeURIComponent(peerId)}`);
        showToast(i18nT('cluster.peer.removed', 'Peer removed'));
        _loadPeers();
        _renderAudit();
    } catch (e) {
        showToast(e?.message || String(e));
    }
}

// ---- Polling --------------------------------------------------------------

function _startPolling() {
    _stopPolling();
    _pollTimer = setInterval(() => {
        _loadPeers();
    }, POLL_MS);
}

function _stopPolling() {
    if (_pollTimer != null) {
        clearInterval(_pollTimer);
        _pollTimer = null;
    }
}

// ---- Wiring ---------------------------------------------------------------

function _wirePage() {
    if (_pageWired) return;
    _pageWired = true;

    // Identity card
    $('cluster-self-name-edit')?.addEventListener('click', () => _showNameEditor(true));
    $('cluster-self-name-cancel')?.addEventListener('click', () => {
        _showNameEditor(false);
        _renderIdentity();
    });
    $('cluster-self-name-save')?.addEventListener('click', async () => {
        await _saveName();
        _showNameEditor(false);
        _renderIdentity();
    });
    $('cluster-self-id-copy')?.addEventListener('click', _copySelfId);
    $('cluster-self-id-abbrev-copy')?.addEventListener('click', _copySelfId);
    $('cluster-token-toggle')?.addEventListener('click', _toggleToken);
    $('cluster-token-copy')?.addEventListener('click', _copyToken);
    $('cluster-token-rotate')?.addEventListener('click', _rotateToken);
    $('cluster-token-set')?.addEventListener('click', _setToken);

    // Pairing code button (on identity card)
    $('cluster-pairing-code-btn')?.addEventListener('click', _issuePairingCode);

    // Inline pairing wizard
    $('cluster-pair-submit')?.addEventListener('click', _submitPairing);
    $('cluster-pair-retry')?.addEventListener('click', () => _setPairingState('idle'));
    $('cluster-pair-done')?.addEventListener('click', () => _setPairingState('idle'));
    $('cluster-pair-url')?.addEventListener('keydown', (e) => {
        if (e.key === 'Enter') $('cluster-pair-code')?.focus();
    });
    $('cluster-pair-code')?.addEventListener('keydown', (e) => {
        if (e.key === 'Enter') _submitPairing();
    });

    // Legacy add-peer button (keep for compat if it still exists)
    $('cluster-add-peer-btn')?.addEventListener('click', _addPeerWizardSheet);

    // Sweep
    $('cluster-sweep-run')?.addEventListener('click', _runSweep);
}

function _wireWs() {
    if (_wsWired) return;
    _wsWired = true;
    ws.on('peer_added', () => {
        _loadPeers();
        _renderAudit();
    });
    ws.on('peer_removed', () => {
        _loadPeers();
        _renderAudit();
    });
    ws.on('peer_status', (m) => {
        const p = _peers.find((x) => x.peerId === m.peerId);
        if (!p) return;
        p.status = m.status;
        p.lastSeenAt = m.lastSeenAt || p.lastSeenAt;
        _renderPeers();
    });
    ws.on('cluster_sweep_progress', (m) => {
        const el = $('cluster-sweep-state');
        if (el) el.textContent = i18nTf('cluster.sweep.running', { conflicts: m.conflicts ?? 0 });
    });
    ws.on('cluster_sweep_done', () => {
        _loadConflicts();
    });
}

// Legacy sheet-based add wizard — still wired to #cluster-add-peer-btn if
// that button exists in the HTML; retained so older saved bookmarks work.
function _addPeerWizardSheet() {
    const node = document.createElement('div');
    node.innerHTML = `
        <p class="text-xs text-tg-textSecondary mb-3" data-i18n="cluster.peer.add.help">
            ${escapeHtml(i18nT('cluster.peer.add.help', 'Open Settings → Cluster on the remote instance and copy its URL + cluster token here.'))}
        </p>
        <div class="space-y-2">
            <label class="block">
                <span class="text-xs text-tg-textSecondary">${escapeHtml(i18nT('cluster.peer.url', 'Peer URL'))}</span>
                <input id="add-peer-url" type="url" autocomplete="off" autocapitalize="off" spellcheck="false"
                       class="w-full bg-tg-bg/50 px-2 py-1.5 rounded text-sm mt-1"
                       placeholder="${escapeHtml(i18nT('cluster.peer.url.placeholder', 'https://b.example.com'))}" />
            </label>
            <label class="block">
                <span class="text-xs text-tg-textSecondary">${escapeHtml(i18nT('cluster.peer.token', 'Cluster token (from the remote peer)'))}</span>
                <input id="add-peer-token" type="text" autocomplete="off" spellcheck="false"
                       class="w-full bg-tg-bg/50 px-2 py-1.5 rounded text-sm mt-1 font-mono"
                       placeholder="${escapeHtml(i18nT('cluster.peer.token.placeholder', '32+ hex chars'))}" />
            </label>
            <div class="flex justify-end gap-2 pt-1">
                <button id="add-peer-submit" class="tg-btn text-sm px-3 py-1.5">${escapeHtml(i18nT('cluster.peer.pair', 'Pair'))}</button>
            </div>
            <div id="add-peer-status" class="text-xs text-tg-textSecondary"></div>
        </div>`;
    const sheet = openSheet({
        title: i18nT('cluster.peer.add.title', 'Pair a remote peer'),
        content: node,
        size: 'md',
    });
    const status = node.querySelector('#add-peer-status');
    const submit = node.querySelector('#add-peer-submit');
    submit.addEventListener('click', async () => {
        const url = node.querySelector('#add-peer-url').value.trim();
        const tokenOrCode = node.querySelector('#add-peer-token').value.trim();
        if (!url) {
            status.textContent = i18nT(
                'cluster.error.bad_url',
                'URL must start with http:// or https://',
            );
            return;
        }
        let body;
        if (/^[0-9a-f]{32,}$/i.test(tokenOrCode)) {
            body = { url, token: tokenOrCode };
        } else if (/^[A-Z0-9]{6,16}$/i.test(tokenOrCode)) {
            body = { url, pairingCode: tokenOrCode.toUpperCase() };
        } else {
            status.textContent = i18nT(
                'cluster.error.bad_token',
                'Paste either a pairing code (6-16 alphanumeric) or a 32+ hex token',
            );
            return;
        }
        submit.disabled = true;
        const restoreLabel = submit.textContent;
        submit.textContent = i18nT('cluster.peer.pairing', 'Pairing…');
        status.textContent = '';
        try {
            const r = await api.post('/api/cluster/peers', body);
            const peer = r?.peer;
            if (peer) {
                showToast(i18nTf('cluster.peer.paired', { name: peer.name }));
                sheet.close?.();
                await _loadPeers();
                _renderAudit();
            }
        } catch (e) {
            const code = e?.body?.code;
            const map = {
                bad_url: 'cluster.error.bad_url',
                bad_token: 'cluster.error.bad_token',
                unreachable: 'cluster.error.unreachable',
                token_invalid: 'cluster.error.token_invalid',
                self: 'cluster.error.self',
            };
            const i18nKey = map[code];
            status.textContent = i18nKey
                ? i18nT(i18nKey, e?.message || String(e))
                : e?.message || String(e);
        } finally {
            submit.disabled = false;
            submit.textContent = restoreLabel;
        }
    });
}

// ---- Sweep + conflicts ---------------------------------------------------

async function _loadConflicts() {
    try {
        const r = await api.get('/api/cluster/conflicts');
        const conflicts = r?.conflicts || [];
        const stats = r?.stats || {};
        _lastSweepStats = stats;
        const empty = $('cluster-conflicts-empty');
        const list = $('cluster-conflicts-list');
        const statsEl = $('cluster-sweep-stats');
        const stateEl = $('cluster-sweep-state');
        if (statsEl && stats.lastRunAt) {
            statsEl.textContent = i18nTf('cluster.sweep.stats', {
                ago: formatRelativeTime(stats.lastRunAt),
                conflicts: stats.conflicts ?? 0,
                wasted: _formatBytes(stats.wastedBytes || 0),
            });
        }
        if (stateEl) {
            stateEl.textContent = '';
            stateEl.classList.add('hidden');
        }
        _renderStats();
        if (!conflicts.length) {
            empty?.classList.remove('hidden');
            if (list) list.innerHTML = '';
            return;
        }
        empty?.classList.add('hidden');
        if (list) list.innerHTML = conflicts.map(_renderConflictRow).join('');
        list?.querySelectorAll('[data-conflict-id]').forEach((row) => {
            row.querySelectorAll('[data-keep]').forEach((btn) => {
                btn.addEventListener('click', async () => {
                    const id = row.dataset.conflictId;
                    const [peerId, remoteId] = btn.dataset.keep.split('|');
                    try {
                        await api.post(`/api/cluster/conflicts/${encodeURIComponent(id)}/resolve`, {
                            keep: { peerId, remoteId: Number(remoteId) },
                        });
                        showToast(i18nT('cluster.sweep.resolved', 'Conflict resolved'));
                        _loadConflicts();
                    } catch (e) {
                        showToast(e?.message || String(e));
                    }
                });
            });
        });
    } catch (e) {
        showToast(e?.message || String(e));
    }
}

function _formatBytes(n) {
    if (!n) return '0 B';
    const u = ['B', 'KB', 'MB', 'GB', 'TB'];
    let i = 0;
    let x = n;
    while (x >= 1024 && i < u.length - 1) {
        x /= 1024;
        i++;
    }
    return `${x.toFixed(i ? 1 : 0)} ${u[i]}`;
}

function _renderConflictRow(c) {
    const owners = (c.owners || [])
        .map(
            (o) =>
                `<button class="tg-btn-ghost text-[11px] px-2 py-0.5 mr-1 mb-1" data-keep="${escapeHtml(o.peerId)}|${o.remoteId}">${escapeHtml(o.peerId === 'self' ? 'this peer' : o.peerId.slice(0, 8))} #${o.remoteId}${o.archived ? ` · ${escapeHtml(i18nT('cluster.sweep.archived', 'archived'))}` : ''}</button>`,
        )
        .join('');
    return `
        <div class="rounded-lg border border-tg-border/40 bg-tg-bg/30 p-3" data-conflict-id="${escapeHtml(c.id)}">
            <div class="text-xs text-tg-text mb-1">
                <code class="text-[10px]">${escapeHtml(c.fileHash.slice(0, 12))}…</code>
                · ${_formatBytes(c.fileSize)} · ${c.count} ${escapeHtml(i18nT('cluster.sweep.copies', 'copies'))}
            </div>
            <div class="text-[11px] text-tg-textSecondary mb-1">${escapeHtml(i18nT('cluster.sweep.keep_help', 'Click which copy to keep — every other copy is removed.'))}</div>
            <div class="flex flex-wrap">${owners}</div>
        </div>`;
}

async function _runSweep() {
    const btn = $('cluster-sweep-run');
    if (btn) btn.disabled = true;
    try {
        await api.post('/api/cluster/sweep/run');
        const stateEl = $('cluster-sweep-state');
        if (stateEl) {
            stateEl.textContent = i18nT('cluster.sweep.starting', 'Sweep started…');
            stateEl.classList.remove('hidden');
        }
    } catch (e) {
        showToast(e?.message || String(e));
    } finally {
        if (btn) btn.disabled = false;
    }
}

// What the servers do for each other (#159): config.cluster.
let shareSettings = null;

function _renderShare() {
    const card = $('cluster-share-card');
    if (!card || !shareSettings) return;
    const hours = Number(shareSettings.standInHours) || 0;
    const choices = [0, 1, 3, 6, 12, 24, 72];
    if (!choices.includes(hours)) choices.push(hours);
    const name = (h) => (h ? (h === 1 ? i18nT('cluster.share.hour', 'After one hour') : i18nTf('cluster.share.hours', { n: h }, `After ${h} hours`)) : i18nT('cluster.share.never', 'Never'));
    card.innerHTML = `${cardHead({ icon: 'ri-share-circle-line', title: i18nT('cluster.share.title', 'Working together'), subtitle: i18nT('cluster.share.help', 'For this server only. Set it on the others, too, where you want it.') })}
        <div class="st-list">
            ${switchRow('data-share-skip', shareSettings.skipOwned === true, i18nT('cluster.share.skip', 'Do not download what another server has'), { help: i18nT('cluster.share.skip_help', 'By chat and message, archived files included. They are played from there.') })}
            ${fieldRow('cluster-stand-in', i18nT('cluster.share.stand_in', 'Stand in for an owner that is away'), `<select id="cluster-stand-in" class="tg-input st-field">${choices.map((h) => `<option value="${h}" ${h === hours ? 'selected' : ''}>${escapeHtml(name(h))}</option>`).join('')}</select>`, { help: i18nT('cluster.share.stand_in_help', 'This server then downloads the chats whose owner is another one, until that is back.') })}
        </div>`;
}

async function _loadShare() {
    try {
        shareSettings = (await api.get('/api/config'))?.cluster || {};
        _renderShare();
    } catch {
        /* the card stays empty */
    }
}

async function _saveShare(patch) {
    const before = shareSettings;
    shareSettings = { ...shareSettings, ...patch };
    try {
        await api.post('/api/config', { cluster: shareSettings });
        showToast(i18nT('common.saved', 'Saved'), 'success', 1500);
    } catch (e) {
        shareSettings = before;
        showToast(e?.data?.error || e?.message || 'Failed', 'error');
        _renderShare();
    }
}

export function init() {
    const share = $('cluster-share-card');
    if (share && !share.dataset.wired) {
        share.dataset.wired = '1';
        share.addEventListener('change', (e) => {
            if (e.target.matches('[data-share-skip]')) void _saveShare({ skipOwned: e.target.checked });
            else if (e.target.id === 'cluster-stand-in') void _saveShare({ standInHours: Number(e.target.value) });
        });
    }
    _loadShare();
    _wirePage();
    _wireWs();
    _loadIdentity();
    _loadPeers();
    _loadConflicts();
    _renderAudit();
    _startPolling();
}

export function destroy() {
    _stopPolling();
}
