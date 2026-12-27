// Find duplicate files, the "Look alike" half: photos and videos that show
// the same thing in another size, format or quality.
//
// The server fingerprints files once (POST …/similar/scan) and works the
// groups out on request, best file first. Everything but the best one starts
// marked for deletion; the person can keep more, compare the files on top of
// each other, or say that they are not the same.

import { trashOn, deleteNote } from './trash.js';
import { ws } from './ws.js';
import { api } from './api.js';
import { showToast, escapeHtml, parseServerTime, formatBytes, formatDuration } from './utils.js';
import { confirmSheet, openSheet } from './sheet.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';
import { fileTokenQuery } from './media-url.js';

const BASE = '/api/maintenance/similar';
const MODE_KEY = 'tgdl-dup-mode';
const $ = (id) => document.getElementById(id);
const num = (n) => Number(n || 0).toLocaleString();
const isVideo = (f) => f.fileType === 'video' || f.fileType === 'gif';

let _wired = false;
let _near = false;
let _answer = null; // last /sets reply
let _status = null; // last status reply
let _loading = 0;

export const similarOpen = () => !!$('dup-similar')?.offsetParent;

const fileUrl = (f) => {
    const token = fileTokenQuery();
    return `/files/${encodeURIComponent(f.filePath)}?inline=1${token ? '&' + token : ''}`;
};
const removing = (set) => set.files.filter((f) => !f.keep);
const bytesOf = (files) => files.reduce((sum, f) => sum + (Number(f.fileSize) || 0), 0);

function setMode(similar) {
    $('dup-exact')?.classList.toggle('hidden', similar);
    $('dup-similar')?.classList.toggle('hidden', !similar);
    document.querySelectorAll('[data-dup-mode]').forEach((b) => {
        b.setAttribute('aria-checked', String((b.dataset.dupMode === 'similar') === similar));
    });
    try {
        localStorage.setItem(MODE_KEY, similar ? 'similar' : 'exact');
    } catch {}
    if (similar) refresh();
}

async function refresh() {
    await loadStatus();
    await loadSets();
}

async function loadStatus() {
    try {
        _status = await api.get(BASE);
        renderStatus();
    } catch (e) {
        showToast(e?.data?.error || e.message, 'error');
    }
}

function renderStatus() {
    const s = _status;
    if (!s) return;
    const scan = s.scan || {};
    const checked = s.files - s.left;
    $('sim-status').textContent = !checked
        ? i18nTf('maintenance.similar.never', { n: num(s.files) }, `${num(s.files)} photos and videos, not checked yet`)
        : s.left
          ? i18nTf('maintenance.similar.left', { n: num(checked), left: num(s.left) }, `${num(checked)} checked · ${num(s.left)} not checked yet`)
          : i18nTf('maintenance.similar.checked', { n: num(checked) }, `All ${num(checked)} photos and videos checked`);
    $('sim-scan').classList.toggle('hidden', !!scan.running);
    $('sim-stop').classList.toggle('hidden', !scan.running);
    $('sim-progress').classList.toggle('hidden', !scan.running);
    if (scan.running) renderProgress(scan);
    const error = $('sim-error');
    error.classList.toggle('hidden', !scan.error);
    if (scan.error) {
        error.textContent = i18nTf('maintenance.similar.failed', { msg: scan.error }, `The check stopped: ${scan.error}`);
    }
}

function renderProgress(scan) {
    const pct = scan.total ? Math.min(100, (scan.done / scan.total) * 100) : 0;
    $('sim-bar').style.width = `${pct}%`;
    $('sim-progress-text').textContent = scan.total
        ? i18nTf('maintenance.similar.progress', { done: num(scan.done), total: num(scan.total) }, `Looking at ${num(scan.done)} of ${num(scan.total)}`)
        : i18nT('maintenance.similar.starting', 'Starting…');
}

async function loadSets() {
    const turn = ++_loading;
    try {
        const answer = await api.get(`${BASE}/sets${_near ? '?near=1' : ''}`);
        if (turn !== _loading) return;
        for (const set of answer.sets) set.files.forEach((f, i) => (f.keep = i === 0));
        _answer = answer;
        renderSets();
    } catch (e) {
        if (turn === _loading) showToast(e?.data?.error || e.message, 'error');
    }
}

function describe(f) {
    const bits = [];
    if (f.width && f.height) bits.push(`${f.width}×${f.height}`);
    if (f.fileSize) bits.push(formatBytes(f.fileSize));
    if (isVideo(f) && f.durationMs) bits.push(formatDuration(Math.round(f.durationMs / 1000)));
    return bits.join(' · ');
}

function where(f) {
    const at = f.postedAt || (f.createdAt ? parseServerTime(f.createdAt) : 0);
    return [f.groupName || f.groupId, at ? new Date(at).toLocaleDateString() : ''].filter(Boolean).join(' · ');
}

const keepLabel = (f) =>
    f.keep ? i18nT('maintenance.similar.keep', 'Keep') : i18nT('maintenance.similar.delete', 'Delete');

function tileHtml(f, si, fi) {
    const icon = isVideo(f) ? 'ri-film-line' : 'ri-image-line';
    return `
        <div class="sim-tile" data-keep="${f.keep}" data-tile="${si}:${fi}">
            <button type="button" class="sim-pic" data-compare="${si}:${fi}" aria-label="${escapeHtml(`${i18nT('maintenance.similar.compare', 'Compare')}: ${f.fileName}`)}">
                <i class="${icon}" aria-hidden="true"></i>
                <img loading="lazy" decoding="async" src="/api/thumbs/${f.id}?w=320" alt="">
                ${fi === 0 ? `<span class="sim-best"><i class="ri-vip-crown-line" aria-hidden="true"></i>${escapeHtml(i18nT('maintenance.similar.best', 'Best'))}</span>` : ''}
                ${f.pinned ? '<span class="sim-pin"><i class="ri-pushpin-fill" aria-hidden="true"></i></span>' : ''}
            </button>
            <div class="sim-facts">
                <div class="sim-size">${escapeHtml(describe(f))}</div>
                <div class="sim-where" title="${escapeHtml(f.fileName)}">${escapeHtml(where(f))}</div>
            </div>
            <button type="button" class="sim-keep" data-toggle="${si}:${fi}" aria-pressed="${f.keep}">
                <i class="${f.keep ? 'ri-check-line' : 'ri-delete-bin-line'}" aria-hidden="true"></i><span>${escapeHtml(keepLabel(f))}</span>
            </button>
        </div>`;
}

function setHtml(set, si) {
    const gone = removing(set);
    return `
        <section class="sim-set" data-set="${si}">
            <div class="sim-set-head">
                <span class="sim-set-title">${escapeHtml(i18nTf('maintenance.similar.set', { n: set.files.length }, `${set.files.length} files`))}</span>
                <button type="button" class="sim-act" data-apart="${si}"><i class="ri-link-unlink" aria-hidden="true"></i><span>${escapeHtml(i18nT('maintenance.similar.apart', 'Not the same'))}</span></button>
                <button type="button" class="sim-act sim-act-red" data-clean="${si}" ${gone.length ? '' : 'disabled'}><i class="ri-delete-bin-line" aria-hidden="true"></i><span>${escapeHtml(i18nTf('maintenance.similar.clean', { n: gone.length, size: formatBytes(bytesOf(gone)) }, `Delete ${gone.length} · ${formatBytes(bytesOf(gone))}`))}</span></button>
            </div>
            <div class="sim-tiles">${set.files.map((f, fi) => tileHtml(f, si, fi)).join('')}</div>
        </section>`;
}

function renderSets() {
    const list = $('sim-list');
    if (!list || !_answer) return;
    const { sets, count, extra, frees } = _answer;
    const left = sets.filter((s) => !s.gone);
    list.innerHTML = sets.map((s, i) => (s.gone ? '' : setHtml(s, i))).join('');
    const checked = _status ? _status.files - _status.left : 0;
    $('sim-empty').classList.toggle('hidden', left.length > 0 || !checked);
    $('sim-total').classList.toggle('hidden', !left.length);
    $('sim-total-label').textContent =
        i18nTf('maintenance.similar.total', { sets: num(count), n: num(extra), size: formatBytes(frees) }, `${num(count)} groups · ${num(extra)} extra files · ${formatBytes(frees)}`) +
        (count > sets.length ? ` · ${i18nTf('maintenance.similar.first', { n: num(sets.length) }, `showing the ${num(sets.length)} largest`)}` : '');
    renderAll();
}

function renderAll() {
    const gone = _answer.sets.filter((s) => !s.gone).flatMap(removing);
    $('sim-all').disabled = !gone.length;
    $('sim-all-label').textContent = i18nTf(
        'maintenance.similar.clean_all',
        { n: num(gone.length), size: formatBytes(bytesOf(gone)) },
        `Delete all ${num(gone.length)} marked files · ${formatBytes(bytesOf(gone))}`,
    );
}

function at(ref) {
    const [si, fi] = ref.split(':').map(Number);
    return { si, fi, set: _answer.sets[si], file: _answer.sets[si].files[fi] };
}

function toggle(ref) {
    const { si, set, file } = at(ref);
    if (file.keep && set.files.filter((f) => f.keep).length === 1) {
        showToast(i18nT('maintenance.similar.keep_one', 'One file has to stay'), 'info');
        return false;
    }
    file.keep = !file.keep;
    const old = document.querySelector(`#sim-list [data-set="${si}"]`);
    if (old) old.outerHTML = setHtml(set, si);
    renderAll();
    return true;
}

async function clean(sets) {
    const groups = sets
        .map((set) => ({ keep: set.files.find((f) => f.keep).id, remove: removing(set).map((f) => f.id) }))
        .filter((g) => g.remove.length);
    const gone = sets.flatMap(removing);
    if (!gone.length) return;
    const ok = await confirmSheet({
        title: i18nT('maintenance.similar.confirm_title', 'Delete the marked files?'),
        message: trashOn()
            ? `${deleteNote(gone.length)} ${i18nT('maintenance.similar.takes_over', 'The kept file takes over their pin and caption.')}`
            : i18nTf(
            'maintenance.similar.confirm_body',
            { n: num(gone.length), size: formatBytes(bytesOf(gone)) },
            `${num(gone.length)} files (${formatBytes(bytesOf(gone))}) are deleted for good. The kept file takes over their pin and caption.`,
        ),
        confirmLabel: i18nT('maintenance.dedup.confirm_btn', 'Delete'),
        danger: true,
    });
    if (!ok) return;
    try {
        await api.post(`${BASE}/keep`, { groups });
        for (const set of sets) set.gone = true;
        renderSets();
    } catch (e) {
        showToast(e?.data?.error || e.message, 'error');
        loadSets();
    }
}

async function tellApart(si) {
    const set = _answer.sets[si];
    try {
        await api.post(`${BASE}/apart`, { ids: set.files.map((f) => f.id) });
        await loadSets();
    } catch (e) {
        showToast(e?.data?.error || e.message, 'error');
    }
}

// One file at a time in the same place, so that differences stand out when
// switching. The arrow keys switch too.
function compare(ref) {
    const { si, set } = at(ref);
    let now = at(ref).fi;
    const root = document.createElement('div');
    root.className = 'sim-compare';
    root.innerHTML = `
        <div class="sim-stage"></div>
        <div class="sim-info" aria-live="polite"></div>
        <div class="sim-strip" role="radiogroup" aria-label="${escapeHtml(i18nT('maintenance.similar.compare', 'Compare'))}"></div>
        <button type="button" class="sim-keep"></button>`;
    const [stage, info, strip, keep] = root.children;
    let time = 0;
    const show = (fi) => {
        time = stage.querySelector('video')?.currentTime || time;
        now = fi;
        const f = set.files[fi];
        if (isVideo(f)) {
            stage.innerHTML = '<video controls muted playsinline></video>';
            const video = stage.firstChild;
            video.src = fileUrl(f);
            video.addEventListener('loadedmetadata', () => (video.currentTime = Math.min(time, video.duration || 0)), { once: true });
        } else {
            stage.innerHTML = '<img alt="">';
            stage.firstChild.src = fileUrl(f);
        }
        info.innerHTML = `<b>${escapeHtml(describe(f))}</b><span>${escapeHtml(where(f))}</span><span>${escapeHtml(f.fileName)}</span>`;
        strip.innerHTML = set.files
            .map((x, i) => `<button type="button" role="radio" aria-checked="${i === fi}" data-at="${i}" data-keep="${x.keep}" aria-label="${escapeHtml(describe(x))}"><img src="/api/thumbs/${x.id}?w=320" alt=""></button>`)
            .join('');
        keep.setAttribute('aria-pressed', f.keep);
        keep.innerHTML = `<i class="${f.keep ? 'ri-check-line' : 'ri-delete-bin-line'}" aria-hidden="true"></i><span>${escapeHtml(keepLabel(f))}</span>`;
    };
    strip.addEventListener('click', (e) => {
        const b = e.target.closest('[data-at]');
        if (b) show(Number(b.dataset.at));
    });
    keep.addEventListener('click', () => toggle(`${si}:${now}`) && show(now));
    const onKey = (e) => {
        const step = { ArrowLeft: -1, ArrowRight: 1 }[e.key];
        if (!step || e.target.tagName === 'VIDEO') return;
        e.preventDefault();
        show((now + step + set.files.length) % set.files.length);
    };
    document.addEventListener('keydown', onKey);
    openSheet({
        title: i18nT('maintenance.similar.compare', 'Compare'),
        content: root,
        size: 'lg',
        onClose: () => {
            document.removeEventListener('keydown', onKey);
            stage.innerHTML = '';
        },
    });
    show(now);
}

function wire() {
    document.querySelectorAll('[data-dup-mode]').forEach((b) => {
        b.addEventListener('click', () => setMode(b.dataset.dupMode === 'similar'));
    });
    document.querySelectorAll('[data-sim-near]').forEach((b) => {
        b.addEventListener('click', () => {
            _near = b.dataset.simNear === '1';
            document.querySelectorAll('[data-sim-near]').forEach((x) => x.setAttribute('aria-checked', String(x === b)));
            loadSets();
        });
    });
    $('sim-scan').addEventListener('click', async () => {
        try {
            await api.post(`${BASE}/scan`, {});
            await loadStatus();
        } catch (e) {
            showToast(e?.data?.error || e.message, 'error');
        }
    });
    $('sim-stop').addEventListener('click', () => api.post(`${BASE}/scan/stop`, {}).catch((e) => showToast(e.message, 'error')));
    $('sim-all').addEventListener('click', () => clean(_answer.sets.filter((s) => !s.gone)));
    const list = $('sim-list');
    list.addEventListener('click', (e) => {
        const b = e.target.closest('button');
        if (!b) return;
        if (b.dataset.compare) compare(b.dataset.compare);
        else if (b.dataset.toggle) toggle(b.dataset.toggle);
        else if (b.dataset.apart) tellApart(Number(b.dataset.apart));
        else if (b.dataset.clean) clean([_answer.sets[Number(b.dataset.clean)]]);
    });
    // Without a thumbnail the icon behind it shows.
    list.addEventListener('error', (e) => e.target.tagName === 'IMG' && e.target.remove(), true);
    ws.on('similar_progress', (m) => {
        if (!similarOpen() || !_status) return;
        _status.scan = m;
        renderStatus();
    });
    ws.on('similar_done', () => similarOpen() && refresh());
    ws.on('dedup_delete_done', (m) => {
        if (!similarOpen()) return;
        if (m?.error) showToast(i18nTf('maintenance.failed', { msg: m.error }, `Failed: ${m.error}`), 'error');
        refresh();
    });
    onLanguageChange(() => {
        renderStatus();
        renderSets();
    });
}

export function initSimilar() {
    if (!_wired) {
        _wired = true;
        wire();
    }
    let similar = false;
    try {
        similar = localStorage.getItem(MODE_KEY) === 'similar';
    } catch {}
    setMode(similar);
}
