// Share links: one file or a whole album for people without an account.
//   - openShareSheet({ downloadId | albumId, name, search }): make, copy and
//     revoke the links of one file or album.
//   - openAllSharesSheet(): every link of the library (Maintenance).

import { api } from './api.js';
import { showToast } from './utils.js';
import { openSheet, confirmSheet, promptSheet } from './sheet.js';
import { switchRow, fieldRow } from './setting-rows.js';
import { t as i18nT, tf as i18nTf } from './i18n.js';

const TTL_OPTIONS = [
    { sec: 3600, key: 'share.ttl.1h', label: '1 hour' },
    { sec: 24 * 3600, key: 'share.ttl.24h', label: '24 hours' },
    { sec: 7 * 24 * 3600, key: 'share.ttl.7d', label: '7 days' },
    { sec: 30 * 24 * 3600, key: 'share.ttl.30d', label: '30 days' },
    { sec: 90 * 24 * 3600, key: 'share.ttl.90d', label: '90 days' },
    // 0 = sentinel for "never expires". Revocation still works — the
    // admin can kill the link any time from the Active links list.
    { sec: 0, key: 'share.ttl.never', label: 'Never' },
];
const DEFAULT_TTL_SEC = 7 * 24 * 3600;

function escapeHtml(s) {
    return String(s ?? '')
        .replace(/&/g, '&amp;')
        .replace(/</g, '&lt;')
        .replace(/>/g, '&gt;')
        .replace(/"/g, '&quot;')
        .replace(/'/g, '&#039;');
}

function _relTime(epochMs) {
    if (!epochMs) return i18nT('share.never_opened', 'Never opened');
    const diffSec = Math.max(0, Math.floor((Date.now() - epochMs) / 1000));
    if (diffSec < 60) return i18nT('share.just_now', 'just now');
    if (diffSec < 3600)
        return i18nTf(
            'share.mins_ago',
            { n: Math.floor(diffSec / 60) },
            `${Math.floor(diffSec / 60)}m ago`,
        );
    if (diffSec < 86400)
        return i18nTf(
            'share.hours_ago',
            { n: Math.floor(diffSec / 3600) },
            `${Math.floor(diffSec / 3600)}h ago`,
        );
    return i18nTf(
        'share.days_ago',
        { n: Math.floor(diffSec / 86400) },
        `${Math.floor(diffSec / 86400)}d ago`,
    );
}

function _expiryHint(expSec, revokedAt) {
    if (revokedAt)
        return `<span class="text-red-400">${escapeHtml(i18nT('share.row.revoked', 'Revoked'))}</span>`;
    // expSec === 0 is the sentinel for "never expires" — the link only
    // dies if the admin revokes it (or the underlying file is deleted).
    if (expSec === 0)
        return `<span class="text-tg-blue">${escapeHtml(i18nT('share.row.never_expires', 'Never expires'))}</span>`;
    const nowSec = Math.floor(Date.now() / 1000);
    if (expSec <= nowSec)
        return `<span class="text-red-400">${escapeHtml(i18nT('share.row.expired', 'Expired'))}</span>`;
    const remainSec = expSec - nowSec;
    const when = new Date(expSec * 1000).toLocaleString();
    let label;
    if (remainSec < 3600)
        label = i18nTf(
            'share.expires_in_min',
            { n: Math.ceil(remainSec / 60) },
            `Expires in ${Math.ceil(remainSec / 60)} min`,
        );
    else if (remainSec < 86400)
        label = i18nTf(
            'share.expires_in_hr',
            { n: Math.round(remainSec / 3600) },
            `Expires in ${Math.round(remainSec / 3600)} hr`,
        );
    else
        label = i18nTf(
            'share.expires_in_d',
            { n: Math.round(remainSec / 86400) },
            `Expires in ${Math.round(remainSec / 86400)} days`,
        );
    return `<span title="${escapeHtml(when)}">${escapeHtml(label)}</span>`;
}

async function _copyToClipboard(text) {
    try {
        await navigator.clipboard.writeText(text);
        return true;
    } catch {
        // Fallback for non-HTTPS contexts where Clipboard API isn't allowed.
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

const _usable = (link) => !link.revokedAt && (link.expiresAt === 0 || link.expiresAt * 1000 > Date.now());

function _renderRow(link, { showFile = false } = {}) {
    const usable = _usable(link);
    const opens =
        link.accessCount > 0
            ? i18nTf('share.access_count', { n: link.accessCount }, `Opened ${link.accessCount}×`)
            : i18nT('share.never_opened', 'Never opened');
    const last = link.lastAccessedAt
        ? i18nTf('share.last_opened', { when: _relTime(link.lastAccessedAt) }, `last ${_relTime(link.lastAccessedAt)}`)
        : '';
    const facts = [_expiryHint(link.expiresAt, link.revokedAt), `<span title="${escapeHtml(last)}">${escapeHtml(opens)}</span>`];
    if (link.password) facts.push(escapeHtml(i18nT('share.with_password', 'Password')));
    if (link.live) facts.push(escapeHtml(i18nT('share.with_new', 'With new files')));
    const name = link.fileName || i18nT('share.unnamed', '(unnamed)');
    const label = link.label || new Date(link.createdAt).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
    const from = showFile ? [link.albumId ? i18nT('albums.album', 'Album') : link.groupName || link.groupId, link.label].filter(Boolean).join(' · ') : '';
    const act = (attrs, icon, text, tag = 'button') =>
        `<${tag} ${tag === 'button' ? 'type="button"' : ''} ${attrs} class="share-act" title="${escapeHtml(text)}" aria-label="${escapeHtml(text)}"><i class="${icon}" aria-hidden="true"></i></${tag}>`;
    return `<div class="st-row share-row${usable ? '' : ' is-off'}" data-share-row="${escapeHtml(link.id)}">
        <div class="st-text">
            <span class="st-label" title="${escapeHtml(showFile ? name : label)}">${showFile && link.albumId ? '<i class="ri-folder-image-line" aria-hidden="true"></i> ' : ''}${escapeHtml(showFile ? name : label)}</span>
            ${from ? `<span class="st-help share-from">${escapeHtml(from)}</span>` : ''}
            <span class="st-help">${facts.join(' · ')}</span>
        </div>
        ${
            usable
                ? `<div class="share-acts">
            ${act(`data-copy="${escapeHtml(link.id)}" data-url="${escapeHtml(link.url)}"`, 'ri-file-copy-line', i18nT('share.copy', 'Copy link'))}
            ${act(`href="${escapeHtml(link.url)}" target="_blank" rel="noopener noreferrer"`, 'ri-external-link-line', i18nT('share.open', 'Open in new tab'), 'a')}
            ${act(`data-revoke="${escapeHtml(link.id)}"`, 'ri-delete-bin-line', i18nT('share.revoke', 'Revoke'))}
        </div>`
                : ''
        }
    </div>`;
}

/** Copy a link; where the browser does not allow it, show it to copy by hand. */
async function _copyLink(url, done) {
    if (await _copyToClipboard(url)) showToast(done, 'success');
    else await promptSheet({ title: i18nT('share.copy', 'Copy link'), message: i18nT('share.copy_failed', 'Could not copy — select the link manually'), defaultValue: url, confirmLabel: i18nT('common.done', 'Done') });
}

function _wireRowActions(root, { onRevoked }) {
    root.querySelectorAll('[data-copy]').forEach((btn) => {
        btn.addEventListener('click', () => _copyLink(btn.dataset.url, i18nT('share.copied', 'Link copied')));
    });
    root.querySelectorAll('[data-revoke]').forEach((btn) => {
        btn.addEventListener('click', async () => {
            const id = btn.dataset.revoke;
            const ok = await confirmSheet({
                title: i18nT('share.revoke_title', 'Revoke this link?'),
                body: i18nT(
                    'share.revoke_body',
                    'Anyone holding the link will immediately stop being able to open the file. This cannot be undone — you can issue a new link if you change your mind.',
                ),
                confirmText: i18nT('share.revoke', 'Revoke'),
                destructive: true,
            });
            if (!ok) return;
            try {
                await api.delete(`/api/share/links/${encodeURIComponent(id)}`);
                showToast(i18nT('share.revoked_toast', 'Link revoked'), 'success');
                onRevoked?.(id);
            } catch (e) {
                showToast(e?.data?.error || e.message || 'Failed', 'error');
            }
        });
    });
}

/** The links of one file, or of one album (`search`: a saved search). */
export async function openShareSheet({ downloadId, albumId, name, search = false }) {
    if (!downloadId && !albumId) {
        showToast(i18nT('share.error.no_id', 'No file selected'), 'error');
        return;
    }
    let links = [];
    try {
        const r = await api.get(`/api/share/links?includeRevoked=0&${albumId ? `albumId=${Number(albumId)}` : `downloadId=${encodeURIComponent(downloadId)}`}`);
        links = r?.links || [];
    } catch (e) {
        showToast(e?.data?.error || e.message || 'Failed', 'error');
        return;
    }
    const ttl = `<select id="share-ttl" class="tg-input st-field share-ttl">${TTL_OPTIONS.map(
        (o) => `<option value="${o.sec}" ${o.sec === DEFAULT_TTL_SEC ? 'selected' : ''}>${escapeHtml(i18nT(o.key, o.label))}</option>`,
    ).join('')}</select>`;
    // What is put into an album by hand is meant for it; a search also finds
    // what nobody looked at yet.
    const album = albumId
        ? switchRow('data-share-live', !search, i18nT('share.live', 'New files too'), {
              help: search
                  ? i18nT('share.live_search_help', 'Files the search finds later are shared without asking.')
                  : i18nT('share.live_help', 'Files you add to the album later can be seen as well.'),
          }) +
          fieldRow('share-password', i18nT('share.password', 'Password'), `<input id="share-password" type="text" maxlength="200" autocomplete="off" autocapitalize="none" spellcheck="false" placeholder="${escapeHtml(i18nT('share.optional', 'Optional'))}" class="tg-input st-field">`)
        : '';
    const form = document.createElement('form');
    form.className = 'share-form';
    form.noValidate = true;
    form.innerHTML = `
        <p class="st-subtitle share-what"><b>${escapeHtml(name || '')}</b><br>${escapeHtml(
            albumId
                ? i18nT('share.album_help', 'Anyone with the link can look at the files and download them, without an account. Chat names and captions are not shown.')
                : i18nT('share.help', 'Anyone with the link can open this file without logging in. The link expires automatically and can be revoked at any time.'),
        )}</p>
        <div class="st-list">
            ${fieldRow('share-ttl', i18nT('share.ttl', 'Link expires in'), ttl)}
            ${album}
            ${fieldRow('share-label', i18nT('share.label', 'Note'), `<input id="share-label" type="text" maxlength="80" class="tg-input st-field" placeholder="${escapeHtml(i18nT('share.label_placeholder', 'e.g. for John'))}">`)}
        </div>
        <button type="submit" class="tg-btn share-make"><i class="ri-link-m" aria-hidden="true"></i><span>${escapeHtml(i18nT('share.create', 'Create share link'))}</span></button>
        <div class="st-group" data-share-links><h4>${escapeHtml(i18nT('share.existing', 'Active links'))}</h4><div class="st-list"></div></div>`;
    const list = form.querySelector('[data-share-links]');
    const paint = () => {
        const usable = links.filter(_usable);
        list.hidden = !usable.length;
        list.querySelector('.st-list').innerHTML = usable.map((l) => _renderRow(l)).join('');
        _wireRowActions(list, {
            onRevoked: (id) => {
                links = links.filter((l) => String(l.id) !== String(id));
                paint();
            },
        });
    };
    paint();
    openSheet({ title: albumId ? i18nT('share.album_title', 'Share album') : i18nT('share.title', 'Share this file'), content: form, size: 'md' });

    form.addEventListener('submit', async (e) => {
        e.preventDefault();
        const make = form.querySelector('.share-make');
        if (make.disabled) return;
        const body = { ttlSeconds: Number(form.querySelector('#share-ttl').value), label: form.querySelector('#share-label').value.trim() || null };
        if (albumId) Object.assign(body, { albumId, live: form.querySelector('[data-share-live]').checked, password: form.querySelector('#share-password').value });
        else body.downloadId = downloadId;
        make.disabled = true;
        try {
            const { link } = await api.post('/api/share/links', body);
            links = [link, ...links];
            paint();
            for (const id of ['#share-label', '#share-password']) if (form.querySelector(id)) form.querySelector(id).value = '';
            await _copyLink(link.url, i18nT('share.created_copied', 'Link created and copied'));
        } catch (err) {
            const short = err?.data?.code === 'SHORT_PASSWORD';
            showToast(short ? i18nT('share.password_short', 'The password needs at least 4 characters.') : err?.data?.error || err.message || 'Failed', 'error');
            if (short) form.querySelector('#share-password').focus();
        } finally {
            make.disabled = false;
        }
    });
}

// ─────────────────────────────────────────────────────────────────────
// Maintenance — Active share links across the whole library
// ─────────────────────────────────────────────────────────────────────

export async function openAllSharesSheet() {
    // Paginated load — `/api/share/links` caps each response at 500 rows
    // (server-side hard cap, see Big-data guidelines). On a
    // library with thousands of active links the operator scrolls more
    // pages via the "Load more" button below; the server-side `?q=`
    // filter narrows the set before the wire round-trip.
    let links = [];
    let totalAcrossServer = 0;
    let hasMoreOnServer = false;
    let serverSearch = '';
    const PAGE_SIZE = 500;
    const _fetchPage = async ({ append = false, q = '' } = {}) => {
        const offset = append ? links.length : 0;
        const params = new URLSearchParams({ limit: String(PAGE_SIZE), offset: String(offset) });
        if (q) params.set('q', q);
        const r = await api.get(`/api/share/links?${params.toString()}`);
        const next = r?.links || [];
        if (append) {
            links = links.concat(next);
        } else {
            links = next;
        }
        totalAcrossServer = Number(r?.total) || links.length;
        hasMoreOnServer = !!r?.hasMore;
        serverSearch = q;
    };
    try {
        await _fetchPage();
    } catch (e) {
        showToast(e?.data?.error || e.message || 'Failed', 'error');
        return;
    }

    // Tally each link into one of four buckets so the stats strip + the
    // filter chip counts stay in lockstep.
    const tally = () => {
        const now = Date.now();
        let active = 0,
            expired = 0,
            revoked = 0;
        for (const l of links) {
            if (l.revokedAt) revoked += 1;
            else if (l.expiresAt !== 0 && l.expiresAt * 1000 <= now) expired += 1;
            else active += 1;
        }
        return { total: links.length, active, expired, revoked };
    };

    const renderList = (filtered) =>
        filtered.length
            ? filtered.map((l) => _renderRow(l, { showFile: true })).join('')
            : `<div class="py-10 text-center">
              <i class="ri-link-unlink-m text-4xl text-tg-textSecondary/40"></i>
              <div class="text-sm text-tg-textSecondary mt-2" data-i18n="share.maint.empty_filter">No links match the current filter.</div>
           </div>`;

    const renderFilterChips = (active, t) => {
        const chip = (id, labelKey, labelFb, n, accentCls) => {
            const isOn = active === id;
            const baseCls =
                'inline-flex items-center gap-1.5 px-3 h-7 rounded-full text-xs font-medium transition-colors border cursor-pointer';
            const onCls = isOn
                ? accentCls
                : 'border-tg-border text-tg-textSecondary hover:text-tg-text hover:bg-tg-hover';
            return `<button type="button" data-share-filter="${id}" class="${baseCls} ${onCls}" aria-pressed="${isOn}">
                <span data-i18n="${labelKey}">${escapeHtml(labelFb)}</span>
                <span class="text-[10px] tabular-nums opacity-80">${n}</span>
            </button>`;
        };
        return `
            <div class="flex flex-wrap items-center gap-1.5">
                ${chip('all', 'share.maint.filter.all', 'All', t.total, 'bg-tg-blue/15 text-tg-blue border-tg-blue/40')}
                ${chip('active', 'share.maint.filter.active', 'Active', t.active, 'bg-tg-green/15 text-tg-green border-tg-green/40')}
                ${chip('expired', 'share.maint.filter.expired', 'Expired', t.expired, 'bg-tg-textSecondary/15 text-tg-text border-tg-border')}
                ${chip('revoked', 'share.maint.filter.revoked', 'Revoked', t.revoked, 'bg-red-500/15 text-red-400 border-red-500/40')}
            </div>`;
    };

    let activeFilter = 'active';
    const t0 = tally();

    const html = `
        <div class="share-maint-wrap">
            <p class="st-subtitle" data-i18n="maintenance.shares.help">View, search, and revoke every shareable media link issued from this dashboard.</p>

            <!-- Sticky toolbar so the operator can keep filtering while
                 scrolling a long list. The sheet body itself scrolls; we
                 sticky-position the toolbar to its top. -->
            <div class="share-maint-toolbar">
                <div class="flex items-center gap-2 flex-wrap">
                    <div class="relative flex-1 min-w-[180px]">
                        <i class="ri-search-line absolute left-3 top-1/2 -translate-y-1/2 text-tg-textSecondary text-sm" aria-hidden="true"></i>
                        <input id="share-maint-search" type="text" class="tg-input text-sm w-full pl-9"
                               data-i18n-placeholder="share.maint.search_placeholder" placeholder="Search filename, group, or note…">
                    </div>
                    <button id="share-maint-revoke-expired" type="button"
                            class="text-xs px-3 h-9 rounded-md border border-tg-border text-tg-textSecondary hover:text-red-400 hover:border-red-400/60 hover:bg-red-500/5 transition-colors inline-flex items-center gap-1.5 ${t0.expired === 0 ? 'opacity-50 cursor-not-allowed' : ''}"
                            ${t0.expired === 0 ? 'disabled' : ''}
                            title="${escapeHtml(i18nT('share.maint.cleanup_help', 'Revoke every link that already expired — keeps the list tidy.'))}">
                        <i class="ri-brush-line" aria-hidden="true"></i>
                        <span data-i18n="share.maint.cleanup">Cleanup expired</span>
                    </button>
                </div>
                <div id="share-maint-filters" class="mt-2">${renderFilterChips(activeFilter, t0)}</div>
            </div>

            <div id="share-maint-list" class="st-list"></div>
            <div id="share-maint-loadmore-row" class="flex items-center justify-center mt-3 hidden">
                <button id="share-maint-loadmore" type="button"
                        class="text-xs px-3 h-9 rounded-md border border-tg-border text-tg-textSecondary hover:text-tg-text hover:bg-tg-hover transition-colors inline-flex items-center gap-1.5">
                    <i class="ri-add-line"></i>
                    <span data-i18n="share.maint.load_more">Load more</span>
                </button>
                <span id="share-maint-loadmore-hint" class="text-[11px] text-tg-textSecondary/70 ml-2 tabular-nums"></span>
            </div>
        </div>`;

    const sheet = openSheet({
        title: i18nT('share.maint.sheet_title', 'Active share links'),
        content: html,
        size: 'lg',
    });
    const root = sheet?.body;
    if (!root) return;

    const list = root.querySelector('#share-maint-list');
    const searchEl = root.querySelector('#share-maint-search');
    const filtersEl = root.querySelector('#share-maint-filters');
    const cleanupBtn = root.querySelector('#share-maint-revoke-expired');
    const loadMoreRow = root.querySelector('#share-maint-loadmore-row');
    const loadMoreBtn = root.querySelector('#share-maint-loadmore');
    const loadMoreHint = root.querySelector('#share-maint-loadmore-hint');

    const apply = () => {
        const now = Date.now();
        const t = tally();
        if (filtersEl) filtersEl.innerHTML = renderFilterChips(activeFilter, t);
        if (cleanupBtn) {
            const has = t.expired > 0;
            cleanupBtn.classList.toggle('opacity-50', !has);
            cleanupBtn.classList.toggle('cursor-not-allowed', !has);
            cleanupBtn.disabled = !has;
        }
        // Status filter still runs client-side over the loaded page; the
        // free-text search has already been applied server-side via `?q=`
        // so we don't double-filter substrings here. Status (active /
        // expired / revoked) is a cheap O(n) on the loaded set.
        const filtered = links.filter((l) => {
            const isRevoked = !!l.revokedAt;
            const isExpired = !isRevoked && l.expiresAt !== 0 && l.expiresAt * 1000 <= now;
            if (activeFilter === 'active' && (isRevoked || isExpired)) return false;
            if (activeFilter === 'expired' && !isExpired) return false;
            if (activeFilter === 'revoked' && !isRevoked) return false;
            return true;
        });
        list.innerHTML = renderList(filtered);
        _wireRowActions(list, {
            onRevoked: (id) => {
                links = links.map((l) =>
                    String(l.id) === String(id) ? { ...l, revokedAt: Date.now() } : l,
                );
                apply();
            },
        });
        // Load-more affordance — only when the server says there are more
        // rows past the current page.
        if (loadMoreRow) loadMoreRow.classList.toggle('hidden', !hasMoreOnServer);
        if (loadMoreHint) {
            loadMoreHint.textContent = hasMoreOnServer
                ? `${links.length.toLocaleString()} / ${totalAcrossServer.toLocaleString()}`
                : '';
        }
    };
    apply();
    // Server-side search — debounced so a fast typist doesn't fire a
    // request per keystroke. Re-fetches from offset 0 with the new query.
    let _searchTimer = null;
    searchEl?.addEventListener('input', () => {
        if (_searchTimer) clearTimeout(_searchTimer);
        _searchTimer = setTimeout(async () => {
            const q = (searchEl.value || '').trim();
            try {
                await _fetchPage({ append: false, q });
            } catch (e) {
                showToast(e?.data?.error || e.message || 'Failed', 'error');
                return;
            }
            apply();
        }, 250);
    });
    loadMoreBtn?.addEventListener('click', async () => {
        loadMoreBtn.disabled = true;
        const orig = loadMoreBtn.innerHTML;
        loadMoreBtn.innerHTML = `<i class="ri-loader-4-line animate-spin"></i><span>${escapeHtml(i18nT('common.loading', 'Loading…'))}</span>`;
        try {
            await _fetchPage({ append: true, q: serverSearch });
        } catch (e) {
            showToast(e?.data?.error || e.message || 'Failed', 'error');
        } finally {
            loadMoreBtn.disabled = false;
            loadMoreBtn.innerHTML = orig;
        }
        apply();
    });
    // Filter chip clicks — delegated from the wrapper so re-rendering on
    // tally change doesn't drop bindings.
    filtersEl?.addEventListener('click', (e) => {
        const btn = e.target.closest('[data-share-filter]');
        if (!btn) return;
        activeFilter = btn.dataset.shareFilter;
        apply();
    });
    // Cleanup expired — bulk-revoke every link whose expiry passed. Each
    // call hits its own DELETE so individual failures don't poison the
    // whole batch (network blip / row already revoked from another tab).
    cleanupBtn?.addEventListener('click', async () => {
        const now = Date.now();
        const expired = links.filter(
            (l) => !l.revokedAt && l.expiresAt !== 0 && l.expiresAt * 1000 <= now,
        );
        if (!expired.length) return;
        const ok = await import('./sheet.js').then((m) =>
            m.confirmSheet({
                title: i18nT('share.maint.cleanup_confirm_title', 'Revoke all expired links?'),
                message: i18nTf(
                    'share.maint.cleanup_confirm_body',
                    { n: expired.length },
                    `Permanently revoke ${expired.length} expired link(s)? Anyone holding them already can't open the file — this just removes them from the list.`,
                ),
                confirmLabel: i18nT('share.maint.cleanup', 'Cleanup expired'),
                danger: true,
            }),
        );
        if (!ok) return;
        cleanupBtn.disabled = true;
        const orig = cleanupBtn.innerHTML;
        cleanupBtn.innerHTML = `<i class="ri-loader-4-line animate-spin"></i><span>${escapeHtml(i18nT('common.loading', 'Loading…'))}</span>`;
        let cleaned = 0;
        for (const l of expired) {
            try {
                await api.delete(`/api/share/links/${encodeURIComponent(l.id)}`);
                links = links.map((x) =>
                    String(x.id) === String(l.id) ? { ...x, revokedAt: Date.now() } : x,
                );
                cleaned += 1;
            } catch {
                /* keep going; partial cleanup still useful */
            }
        }
        cleanupBtn.innerHTML = orig;
        showToast(
            i18nTf(
                'share.maint.cleanup_done',
                { n: cleaned },
                `Revoked ${cleaned} expired link(s).`,
            ),
            cleaned > 0 ? 'success' : 'info',
        );
        apply();
    });
}
