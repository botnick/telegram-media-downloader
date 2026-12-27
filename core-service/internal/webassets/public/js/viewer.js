import { state } from './store.js';
import { formatCount, formatDate, showToast } from './utils.js';
import { attachSwipe, attachDragDismiss } from './gestures.js';
import { tf as i18nTf, t as i18nT } from './i18n.js';
import { getMediaUrl, getDownloadUrl, isPeerRow } from './media-url.js';
import { api } from './api.js';
import { pushOverlay, popOverlay } from './overlay-history.js';
import { ws } from './ws.js';
import { syncTranscript, closeTranscript } from './viewer-transcript.js';
import { toggleCaptions } from './viewer-captions.js';
import { captionInto } from './albums.js';
import { translateOne, translationOf } from './translate.js';
import { left as leftAudio, show as showAudio } from './player.js';
import { followPlayback, isFinished, resumeAllowed } from './watch.js';
import { canHaveCopy, forgetCopy, getCopy, knownCopy } from './playable.js';
import { renderTextInto, renderCodeInto, renderMarkdownInto, langFromExt } from './viewer-text.js';
import { renderArchiveInto } from './viewer-archive.js';
import { mountTgs } from './tgs.js';
import { navigate } from './router.js';
import { canFindLike, findLike } from './like.js';
import { telegramTarget, telegramMenuItems } from './media-actions.js';
import { openActionMenu, closeTileMenu, actionMenuOwner } from './gallery-tile-menu.js';

// ---- Seekbar feature flag — lazy, module-scoped --------------------------
//
// The hover-preview only runs when `advanced.seekbar.enabled` is true in the
// kv config. We fetch it once on first need and cache for the session; a
// `config_updated` WS event invalidates so a toggle from the Maintenance →
// Seekbar page is picked up live (no reload). Falsey by default while the
// promise is in flight — the viewer falls through to time-only tooltips
// during that brief window.
let _seekbarEnabledCache = null;
let _seekbarEnabledFetch = null;
function _getSeekbarEnabled() {
    if (_seekbarEnabledCache !== null) return Promise.resolve(_seekbarEnabledCache);
    if (_seekbarEnabledFetch) return _seekbarEnabledFetch;
    _seekbarEnabledFetch = fetch('/api/config', { credentials: 'same-origin' })
        .then((r) => (r.ok ? r.json() : null))
        .then((cfg) => {
            _seekbarEnabledCache = cfg?.advanced?.seekbar?.enabled !== false;
            return _seekbarEnabledCache;
        })
        .catch(() => {
            _seekbarEnabledCache = false;
            return false;
        })
        .finally(() => {
            _seekbarEnabledFetch = null;
        });
    return _seekbarEnabledFetch;
}
// Invalidate the cache when an operator flips the toggle from the
// Maintenance → Seekbar page. The matching server-side broadcast is fired
// from POST /api/config. We subscribe once at module load (idempotent).
try {
    ws.on('seekbar_config_changed', () => {
        _seekbarEnabledCache = null;
    });
    ws.on('config_updated', () => {
        _seekbarEnabledCache = null;
    });
} catch {
    /* ws not available in tests */
}

// ---- Face overlay (image viewer) -----------------------------------------
//
// Per-download face metadata cached LRU-style so flipping back and forth
// between photos in the gallery doesn't re-hit /api/ai/faces. Cache is
// keyed by download_id, capped at 100 entries — the LRU drop is a Map
// re-insert (delete + set), which keeps insertion order = recency.
// `ai_faces_done` (broadcast after a scan) invalidates so a freshly
// indexed photo picks up its faces on next open.
const _facesCache = new Map();
const _FACES_CACHE_CAP = 100;
let _facesEnabledCache = null;
let _facesEnabledFetch = null;
let _facesOverlayHidden = false;
try {
    _facesOverlayHidden = localStorage.getItem('viewer-faces-overlay-off') === '1';
} catch {
    /* localStorage unavailable */
}
function _getFacesEnabled() {
    if (_facesEnabledCache !== null) return Promise.resolve(_facesEnabledCache);
    if (_facesEnabledFetch) return _facesEnabledFetch;
    _facesEnabledFetch = fetch('/api/config', { credentials: 'same-origin' })
        .then((r) => (r.ok ? r.json() : null))
        .then((cfg) => {
            const ai = cfg?.advanced?.ai;
            _facesEnabledCache =
                ai?.enabled !== false && (ai?.features?.faces ?? ai?.faces?.enabled) === true;
            return _facesEnabledCache;
        })
        .catch(() => {
            _facesEnabledCache = false;
            return false;
        })
        .finally(() => {
            _facesEnabledFetch = null;
        });
    return _facesEnabledFetch;
}
try {
    ws.on('config_updated', () => {
        _facesEnabledCache = null;
    });
    ws.on('ai_faces_done', (msg) => {
        // A scan finished — drop matching cache entries so the next
        // open re-fetches. We don't know the row ids the scan touched,
        // so blow the whole cache (cheap; 100 entries max).
        _facesCache.clear();
        // If the modal is currently showing an image, force a refresh.
        const id = msg?.download_id;
        if (id != null) {
            const cur = state.files[state.currentFileIndex];
            if (cur && String(cur.id) === String(id) && _classifyFile(cur) === 'image') {
                _refreshFacesForCurrent();
            }
        }
    });
} catch {
    /* ws not available in tests */
}

async function _fetchFaces(downloadId) {
    if (!Number.isFinite(downloadId) || downloadId <= 0) return null;
    if (_facesCache.has(downloadId)) {
        // Touch for LRU.
        const v = _facesCache.get(downloadId);
        _facesCache.delete(downloadId);
        _facesCache.set(downloadId, v);
        return v;
    }
    try {
        const r = await fetch(`/api/ai/faces/by-download/${downloadId}`, {
            credentials: 'same-origin',
        });
        if (!r.ok) return null;
        const data = await r.json();
        const faces = Array.isArray(data?.faces) ? data.faces : [];
        if (_facesCache.size >= _FACES_CACHE_CAP) {
            const firstKey = _facesCache.keys().next().value;
            if (firstKey !== undefined) _facesCache.delete(firstKey);
        }
        _facesCache.set(downloadId, faces);
        return faces;
    } catch {
        return null;
    }
}

function _renderFaceOverlay(faces) {
    const layer = document.getElementById('face-overlay-layer');
    const toolbar = document.getElementById('face-toolbar');
    const countEl = document.getElementById('face-count');
    const toggleBtn = document.getElementById('face-toggle');
    const img = document.getElementById('modal-image');
    if (!layer || !toolbar || !img) return;
    layer.innerHTML = '';
    if (!Array.isArray(faces) || faces.length === 0 || !img.naturalWidth || !img.naturalHeight) {
        toolbar.classList.add('hidden');
        toolbar.classList.remove('flex');
        layer.classList.add('hidden');
        return;
    }
    // Position the layer over the actual rendered image bounding box —
    // `object-contain` letterboxes inside the wrapper, so we compute
    // the contained box manually rather than trust `inset:0`.
    _positionFaceLayerToImage(layer, img);
    const naturalW = img.naturalWidth;
    const naturalH = img.naturalHeight;
    let html = '';
    for (const f of faces) {
        const x = (Number(f.x) / naturalW) * 100;
        const y = (Number(f.y) / naturalH) * 100;
        const w = (Number(f.w) / naturalW) * 100;
        const h = (Number(f.h) / naturalH) * 100;
        if (![x, y, w, h].every(Number.isFinite)) continue;
        const label = f.person_label
            ? _escape(f.person_label)
            : f.person_id
              ? `#${f.person_id}`
              : i18nT('viewer.faces.unlabeled', 'Unlabeled');
        const cls = f.person_label || f.person_id ? 'face-label' : 'face-label unlabeled';
        html += `<div class="face-box" style="left:${x.toFixed(3)}%;top:${y.toFixed(3)}%;width:${w.toFixed(3)}%;height:${h.toFixed(3)}%" title="${label}" tabindex="0">`;
        html += `<span class="${cls}">${label}</span></div>`;
    }
    layer.innerHTML = html;
    countEl.textContent = String(faces.length);
    toolbar.classList.remove('hidden');
    toolbar.classList.add('flex');
    if (toggleBtn) {
        const hidden = _facesOverlayHidden;
        toggleBtn.textContent = hidden
            ? i18nT('viewer.faces.show', 'Show')
            : i18nT('viewer.faces.hide', 'Hide');
        toggleBtn.setAttribute('aria-pressed', hidden ? 'false' : 'true');
    }
    layer.classList.toggle('hidden', _facesOverlayHidden);
}

function _positionFaceLayerToImage(layer, img) {
    // img is w-full h-full object-contain — the element fills the stage
    // but the actual image content is letterboxed inside it. Compute the
    // rendered content rect manually so face boxes track the image.
    const nw = img.naturalWidth;
    const nh = img.naturalHeight;
    if (!nw || !nh) return;
    const cw = img.offsetWidth || img.clientWidth;
    const ch = img.offsetHeight || img.clientHeight;
    if (!cw || !ch) return;
    const scale = Math.min(cw / nw, ch / nh);
    const rw = Math.round(nw * scale);
    const rh = Math.round(nh * scale);
    const left = Math.round((cw - rw) / 2);
    const top = Math.round((ch - rh) / 2);
    layer.style.width = `${rw}px`;
    layer.style.height = `${rh}px`;
    layer.style.left = `${left}px`;
    layer.style.top = `${top}px`;
}

let _facesResizeObserver = null;
async function _refreshFacesForCurrent() {
    const file = state.files[state.currentFileIndex];
    if (!file || _classifyFile(file) !== 'image') {
        _renderFaceOverlay(null);
        return;
    }
    if (file.peer_id && file.peer_id !== 'self') {
        _renderFaceOverlay(null);
        return;
    }
    if (!Number.isFinite(Number(file.id))) {
        _renderFaceOverlay(null);
        return;
    }
    const enabled = await _getFacesEnabled();
    if (!enabled) {
        _renderFaceOverlay(null);
        return;
    }
    const faces = await _fetchFaces(Number(file.id));
    _renderFaceOverlay(faces);
}

function _wireFacesToolbarOnce() {
    const toggleBtn = document.getElementById('face-toggle');
    if (!toggleBtn || toggleBtn.dataset.wired === '1') return;
    toggleBtn.dataset.wired = '1';
    toggleBtn.addEventListener('click', () => {
        _facesOverlayHidden = !_facesOverlayHidden;
        try {
            localStorage.setItem('viewer-faces-overlay-off', _facesOverlayHidden ? '1' : '0');
        } catch {}
        const layer = document.getElementById('face-overlay-layer');
        if (layer) layer.classList.toggle('hidden', _facesOverlayHidden);
        toggleBtn.textContent = _facesOverlayHidden
            ? i18nT('viewer.faces.show', 'Show')
            : i18nT('viewer.faces.hide', 'Hide');
        toggleBtn.setAttribute('aria-pressed', _facesOverlayHidden ? 'false' : 'true');
    });
    // Track image resize so boxes stay aligned when the modal flips
    // between portrait/landscape on rotate. ResizeObserver is widely
    // available now — fall back to window resize otherwise.
    const img = document.getElementById('modal-image');
    const layer = document.getElementById('face-overlay-layer');
    if (img && layer && typeof ResizeObserver === 'function' && !_facesResizeObserver) {
        _facesResizeObserver = new ResizeObserver(() => {
            if (!layer.classList.contains('hidden') && img.naturalWidth) {
                _positionFaceLayerToImage(layer, img);
            }
        });
        _facesResizeObserver.observe(img);
    }
    window.addEventListener('resize', () => {
        if (img && layer && !layer.classList.contains('hidden') && img.naturalWidth) {
            _positionFaceLayerToImage(layer, img);
        }
    });
}

// ============================================================================
// Media Viewer
// ----------------------------------------------------------------------------
//   Public surface (callers in app.js):
//     openMediaViewer(index)
//     closeMediaViewer()
//     setupViewerEvents()       — wire boot-time / document-level listeners
//   Plus the back-compat zoom helper for images.
//
//   The video player is encapsulated in `VideoPlayer` (instantiated lazily on
//   first video open). All per-video DOM listeners are attached via .onX = …
//   (assignment) so re-opening a video automatically replaces the previous
//   handlers — no leaks, no double-fires.
// ============================================================================

let zoomState = { scale: 1, panning: false, pointX: 0, pointY: 0, startX: 0, startY: 0 };
// overlay-history token while the modal is open (Back closes it).
let _viewerOverlay = null;
/** @type {VideoPlayer|null} */
let videoPlayer = null;

// Review-mode action toolbar — populated by openMediaViewerForReview and
// cleared on close. Each entry: { key, label, icon?, danger?, handler }.
// `handler(file, index)` is invoked on click or matching keydown; if it
// returns `'advance'` the viewer auto-navigates forward (so e.g. `w`
// whitelist + advance keeps the operator moving without extra clicks).
let _reviewActions = null;
// Optional per-row metadata renderer for review mode (e.g. NSFW score
// badge). Receives the current file and returns an HTML string painted
// into #viewer-review-meta on every openMediaViewer call.
let _reviewMetaRender = null;

/**
 * One-shot open: hand a `{ fullPath, type, name, … }` record straight to
 * the modal without first walking it through a gallery list. Used by the
 * Queue page to surface a finished download in the in-app viewer with one
 * click. Stages the file into `state.files` so the existing prev/next +
 * delete + share pipeline keeps working — the user doesn't notice the
 * difference, but Queue page state is never overwritten because it owns
 * its own store.
 */
export function openMediaViewerSingle(file) {
    if (!file?.fullPath) return;
    state.files = [file];
    openMediaViewer(0);
}

/**
 * Review-mode open: hand the viewer an arbitrary list of files plus a
 * set of action buttons (whitelist / delete / re-classify, etc.) to
 * render alongside the existing controls. Same `state.files` swap as
 * openMediaViewerSingle so prev/next + zoom + swipe-dismiss all work,
 * but with a custom action toolbar wired to single-letter shortcuts.
 *
 *   files:   [{ fullPath, type, name, sizeFormatted, modified }, ...]
 *   index:   start index into `files`
 *   opts.actions:    Array<{ key, label, icon?, danger?, handler }>
 *                    handler(file, index) may return 'advance' to auto-step
 *                    forward (whitelist/delete style) or 'remove-and-advance'
 *                    to drop the current item from `files` first.
 *   opts.metaRender: (file, index) => HTML string painted into the review
 *                    meta slot (score badge etc.). Optional.
 */
export function openMediaViewerForReview(files, index, opts = {}) {
    if (!Array.isArray(files) || !files.length) return;
    state.files = files;
    // Reset filter so navigateMedia walks the full provided list, not whatever
    // gallery tab was active before the maintenance page was opened.
    state.currentFilter = 'all';
    _reviewActions = Array.isArray(opts.actions) ? opts.actions : [];
    _reviewMetaRender = typeof opts.metaRender === 'function' ? opts.metaRender : null;
    openMediaViewer(Math.max(0, Math.min(index || 0, files.length - 1)));
}

// List mode (#144): prev / next walk a caller's list (the media of a
// conversation) and, past either end, ask `onEdge(dir)` for more. It
// resolves to the files just before (dir -1) or after (dir 1) the list, or
// an empty array when there are no more. The gallery's type filter is
// ignored and left as it was; the gallery reloads its own list because
// `state.files` is no longer its array.
let _listFiles = null;
let _listOnEdge = null;
let _listOnClose = null;
let _listEdgeBusy = false;

/**
 *   files:        [{ id, fullPath, type, name, messageId?, groupId? }, ...]
 *   index:        start index into `files`
 *   opts.onEdge:  async (dir) => files[]  (optional)
 *   opts.onClose: () => void  (optional) — the viewer closed on this list
 */
export function openMediaViewerList(files, index, opts = {}) {
    if (!Array.isArray(files) || !files.length) return;
    state.files = files;
    _listFiles = files;
    _listOnEdge = typeof opts.onEdge === 'function' ? opts.onEdge : null;
    _listOnClose = typeof opts.onClose === 'function' ? opts.onClose : null;
    _listEdgeBusy = false;
    openMediaViewer(Math.max(0, Math.min(index || 0, files.length - 1)));
}

function _inListMode() {
    return _listFiles != null && state.files === _listFiles;
}

// Past the end of a list-mode list: fetch the neighbours and step onto the
// first new one. Stale answers (viewer closed, list swapped) are dropped.
async function _listStepPastEdge(dir) {
    if (!_listOnEdge || _listEdgeBusy) return;
    const list = _listFiles;
    _listEdgeBusy = true;
    let more = [];
    try {
        more = (await _listOnEdge(dir)) || [];
    } catch (e) {
        showToast(e?.data?.error || e?.message || i18nT('messages.load_failed', 'Could not load messages'), 'error');
    } finally {
        _listEdgeBusy = false;
    }
    if (list !== _listFiles || state.files !== list) return;
    if (document.getElementById('media-modal')?.classList.contains('hidden')) return;
    if (!more.length) return;
    let at;
    if (dir < 0) {
        list.unshift(...more);
        state.currentFileIndex += more.length;
        at = more.length - 1;
    } else {
        at = list.length;
        list.push(...more);
    }
    _stopSlideshow();
    _crossfadeTransition(() => openMediaViewer(at));
}

// Render the review action toolbar + per-file meta into the modal. Pulls
// from module-level state set by openMediaViewerForReview; safe to call
// when the modal is opened in normal (non-review) mode — the elements
// stay hidden because _reviewActions is null.
function _renderReviewToolbar(file, index) {
    const wrapper = document.getElementById('viewer-review-bar');
    const bar = document.getElementById('viewer-review-actions');
    const meta = document.getElementById('viewer-review-meta');
    if (!bar || !meta) return;
    if (!_reviewActions?.length) {
        wrapper?.classList.add('hidden');
        bar.classList.add('hidden');
        meta.classList.add('hidden');
        return;
    }
    wrapper?.classList.remove('hidden');
    bar.classList.remove('hidden');
    meta.classList.toggle('hidden', !_reviewMetaRender);
    if (_reviewMetaRender) meta.innerHTML = _reviewMetaRender(file, index) || '';
    bar.innerHTML = _reviewActions
        .map((a, i) => {
            const danger = a.danger
                ? 'bg-red-500/20 text-red-300 hover:bg-red-500/30 border-red-500/30'
                : 'border-tg-border text-tg-text hover:bg-tg-hover';
            const iconHtml = a.icon ? `<i class="${a.icon}"></i>` : '';
            const keyHtml = a.key
                ? `<span class="ml-1 text-[10px] opacity-60 uppercase">${a.key}</span>`
                : '';
            return `<button type="button" data-review-act="${i}" class="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg border ${danger} text-sm transition">${iconHtml}<span>${a.label || ''}</span>${keyHtml}</button>`;
        })
        .join('');
    for (const btn of bar.querySelectorAll('[data-review-act]')) {
        btn.onclick = async () => {
            const i = Number(btn.dataset.reviewAct);
            const action = _reviewActions?.[i];
            if (!action) return;
            await _runReviewAction(action);
        };
    }
}

async function _runReviewAction(action) {
    const idx = state.currentFileIndex;
    const file = state.files[idx];
    if (!file) return;
    let outcome;
    try {
        outcome = await action.handler(file, idx);
    } catch {
        return;
    }
    if (outcome === 'remove-and-advance') {
        const removed = state.files.splice(idx, 1);
        if (!state.files.length) {
            closeMediaViewer();
            return;
        }
        const nextIdx = Math.min(idx, state.files.length - 1);
        openMediaViewer(nextIdx);
        if (typeof action.afterRemove === 'function') {
            try {
                action.afterRemove(removed[0]);
            } catch {}
        }
    } else if (outcome === 'advance') {
        if (idx + 1 < state.files.length) openMediaViewer(idx + 1);
    }
}

// File-kind classifier shared by openMediaViewer + the unit test in
// tests/viewer-classifier.test.js. Re-exported as
// `_classifyFileForTests` so the test doesn't depend on a DOM.
function _classifyFile(file) {
    const ext = (file?.name || '').split('.').pop()?.toLowerCase() || '';
    const t = file?.type;
    if (t === 'stickers') {
        // Static stickers are WebP, video stickers WebM, animated ones Lottie.
        if (ext === 'tgs') return 'tgs';
        return ext === 'webm' || ext === 'mp4' ? 'video' : 'image';
    }
    if (t === 'images') return 'image';
    if (t === 'videos') return 'video';
    if (
        t === 'audio' ||
        ['mp3', 'm4a', 'ogg', 'wav', 'flac', 'opus', 'aac', 'wma', 'alac'].includes(ext)
    ) {
        return 'audio';
    }
    if (ext === 'pdf') return 'pdf';
    if (['md', 'markdown', 'mdown', 'mkd'].includes(ext)) return 'markdown';
    if (['txt', 'log', 'csv', 'tsv', 'ini', 'conf', 'env', 'toml'].includes(ext)) return 'text';
    if (
        [
            'js',
            'mjs',
            'cjs',
            'ts',
            'jsx',
            'tsx',
            'json',
            'jsonc',
            'html',
            'htm',
            'css',
            'scss',
            'sass',
            'less',
            'xml',
            'svg',
            'sql',
            'sh',
            'bash',
            'zsh',
            'fish',
            'ps1',
            'bat',
            'cmd',
            'py',
            'rb',
            'go',
            'rs',
            'c',
            'cpp',
            'cc',
            'h',
            'hpp',
            'java',
            'kt',
            'swift',
            'php',
            'lua',
            'pl',
            'dart',
            'vue',
            'svelte',
            'astro',
            'graphql',
            'dockerfile',
            'makefile',
            'cmake',
            'vim',
            'yaml',
            'yml',
        ].includes(ext)
    ) {
        return 'code';
    }
    if (['zip', 'tar', 'gz', 'tgz', 'bz2', 'tbz', 'tbz2', '7z', 'rar', 'xz', 'txz'].includes(ext)) {
        return 'archive';
    }
    if (['doc', 'docx', 'xls', 'xlsx', 'ppt', 'pptx', 'odt', 'ods', 'odp'].includes(ext)) {
        return 'office';
    }
    return 'fallback';
}

// Friendly label for the chip next to the filename. Code files surface
// the language ("JavaScript", "Python", "YAML", ...) when the extension
// maps to a known highlight.js language; otherwise we fall back to a
// generic "Code".
function _typeLabelFor(file) {
    const ext = (file?.name || '').split('.').pop()?.toLowerCase() || '';
    const kind = _classifyFile(file);
    switch (kind) {
        case 'image':
            return i18nT('viewer.kind.image', 'Image');
        case 'video':
            return i18nT('viewer.kind.video', 'Video');
        case 'audio':
            return i18nT('viewer.kind.audio', 'Audio');
        case 'pdf':
            return 'PDF';
        case 'markdown':
            return i18nT('viewer.kind.markdown', 'Markdown');
        case 'text':
            return i18nT('viewer.kind.text', 'Text');
        case 'code': {
            const lang = langFromExt(ext);
            if (!lang) return i18nT('viewer.kind.code', 'Code');
            return lang
                .replace(/-/g, ' ')
                .replace(/\b\w/g, (c) => c.toUpperCase())
                .replace(/Javascript/i, 'JavaScript')
                .replace(/Typescript/i, 'TypeScript');
        }
        case 'archive':
            return i18nT('viewer.kind.archive', 'Archive');
        case 'office':
            return i18nT('viewer.kind.office', 'Document');
        default:
            return ext ? ext.toUpperCase() : i18nT('viewer.kind.file', 'File');
    }
}

// Test-only export so the classifier can be exercised without a DOM.
// Hidden behind an underscore-prefix to keep it out of the public surface.
export const _classifyFileForTests = _classifyFile;

// Tear every preview container down so the next openMediaViewer() call
// can re-show exactly one. Called at the top of every open, on close,
// and on file navigation. Defensive against missing nodes so older
// index.html builds (mid-deploy) don't crash the viewer.
let _tgsAnim = null;
let _tgsReq = 0;

// Animated sticker (.tgs). Falls back to the download card when the file is
// not one after all or the player cannot be loaded.
async function _showTgs(file, url, downloadUrl) {
    const c = document.getElementById('tgs-container');
    const stage = document.getElementById('tgs-stage');
    if (!c || !stage) {
        _showFallback(file, downloadUrl);
        return;
    }
    const req = ++_tgsReq;
    stage.innerHTML = '';
    c.classList.remove('hidden');
    const anim = await mountTgs(stage, url, { stale: () => req !== _tgsReq });
    if (req !== _tgsReq) {
        if (anim) anim.destroy();
        return;
    }
    if (!anim) {
        c.classList.add('hidden');
        _showFallback(file, downloadUrl);
        return;
    }
    _tgsAnim = anim;
}

function _resetAllPreviewContainers() {
    const heard = !document.getElementById('audio-container')?.classList.contains('hidden');
    for (const id of [
        'image-container',
        'video-container',
        'pdf-container',
        'audio-container',
        'text-container',
        'code-container',
        'markdown-container',
        'archive-container',
        'office-container',
        'fallback-container',
        'tgs-container',
    ]) {
        const el = document.getElementById(id);
        if (el) el.classList.add('hidden');
    }
    _tgsReq++;
    if (_tgsAnim) {
        _tgsAnim.destroy();
        _tgsAnim = null;
    }
    // Detach any in-flight previews so abandoning a clip mid-load
    // doesn't leak its src into the background.
    leftAudio(heard);
    const pdfFrame = document.getElementById('pdf-frame');
    if (pdfFrame) {
        try {
            pdfFrame.src = 'about:blank';
        } catch {}
    }
    // Clear the face overlay layer so switching to a non-image file
    // doesn't leave stale boxes ghosting under the next preview.
    const faceLayer = document.getElementById('face-overlay-layer');
    if (faceLayer) {
        faceLayer.innerHTML = '';
        faceLayer.classList.add('hidden');
    }
    const faceToolbar = document.getElementById('face-toolbar');
    if (faceToolbar) {
        faceToolbar.classList.add('hidden');
        faceToolbar.classList.remove('flex');
    }
}

function _setTypeChip(file) {
    const chip = document.getElementById('modal-type-chip');
    if (!chip) return;
    const label = _typeLabelFor(file);
    chip.textContent = label;
    chip.classList.toggle('hidden', !label);
}

/** The player went on to its next track: come along if it is on screen. */
export function followTrack(file) {
    if (document.getElementById('audio-container')?.classList.contains('hidden')) return;
    const index = state.files.findIndex((f) => f.id === file.id && (f.peer_id || 'self') === (file.peer_id || 'self'));
    if (index >= 0) openMediaViewer(index);
    else closeMediaViewer();
}

export function openMediaViewer(index) {
    state.currentFileIndex = index;
    const file = state.files[index];
    if (!file) return;

    const modal = document.getElementById('media-modal');
    const imageContainer = document.getElementById('image-container');
    const image = document.getElementById('modal-image');
    const videoContainer = document.getElementById('video-container');
    // Federated rows (file.peer_id !== 'self') get the cluster-proxy
    // form `/files/<peerSidePath>?inline=1&peer=<peerId>`; see media-url.js.
    const url = getMediaUrl(file);
    const downloadUrl = getDownloadUrl(file) || (document.body.dataset.person === 'look' ? '' : url);

    // Reset every preview container before swapping the new one in. Image +
    // video are first-class so we keep direct refs around for the existing
    // zoom / video-player wiring; the rest live behind _resetAllPreviewContainers.
    _resetAllPreviewContainers();

    // Always tear the previous clip down BEFORE swapping in the new src so a
    // 100 MB video doesn't keep streaming in the background after you flip
    // to an image.
    resetZoom();
    if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
    if (videoPlayer) videoPlayer.unload();
    image.onerror = null;
    image.removeAttribute('src');

    const kind = _classifyFile(file);
    const ext = (file.name || '').split('.').pop()?.toLowerCase() || '';

    switch (kind) {
        case 'tgs':
            _showTgs(file, url, downloadUrl);
            break;
        case 'image':
            if (file.type === 'stickers') {
                // 2.x saved animated stickers under a .webp name.
                image.onerror = () => {
                    image.onerror = null;
                    if (state.files[state.currentFileIndex] !== file) return;
                    imageContainer.classList.add('hidden');
                    _showTgs(file, url, downloadUrl);
                };
            }
            image.src = url;
            imageContainer.classList.remove('hidden');
            setupImageZoom();
            _wireFacesToolbarOnce();
            // Faces overlay refreshes after the image lays out so we
            // know its rendered bounding box. We listen once per
            // openMediaViewer call so the next image swap resets cleanly.
            image.onload = () => _refreshFacesForCurrent();
            // Cache hit + already-loaded path: <img> may resolve from
            // memory cache before onload fires.
            if (image.complete && image.naturalWidth > 0) _refreshFacesForCurrent();
            break;
        case 'video': {
            videoContainer.classList.remove('hidden');
            if (!videoPlayer) videoPlayer = new VideoPlayer();
            videoPlayer.load(url, file.fullPath, file);
            break;
        }
        case 'pdf': {
            const c = document.getElementById('pdf-container');
            const frame = document.getElementById('pdf-frame');
            if (c && frame) {
                c.classList.remove('hidden');
                // `#toolbar=1` is a Chrome / Edge hint; Firefox / Safari
                // ignore it gracefully and still render the document.
                frame.src = `${url}${url.includes('?') ? '&' : '?'}#toolbar=1`;
            } else {
                _showFallback(file, downloadUrl);
            }
            break;
        }
        case 'audio': {
            const c = document.getElementById('audio-container');
            const audio = document.getElementById('modal-audio');
            const titleEl = document.getElementById('audio-title');
            const metaEl = document.getElementById('audio-meta');
            if (c && audio) {
                c.classList.remove('hidden');
                if (titleEl) titleEl.textContent = file.name || '';
                if (metaEl) {
                    metaEl.textContent =
                        `${file.sizeFormatted || ''} • ${formatDate(file.modified) || ''}`.trim();
                }
                showAudio(file, state.files);
            } else {
                _showFallback(file, downloadUrl);
            }
            break;
        }
        case 'text': {
            const c = document.getElementById('text-container');
            const preEl = document.getElementById('text-block');
            const statusEl = document.getElementById('text-status');
            if (c && preEl) {
                c.classList.remove('hidden');
                renderTextInto({
                    preEl,
                    statusEl,
                    url,
                    downloadUrl,
                    fileName: file.name,
                });
            } else {
                _showFallback(file, downloadUrl);
            }
            break;
        }
        case 'code': {
            const c = document.getElementById('code-container');
            const codeEl = document.getElementById('code-block');
            const statusEl = document.getElementById('code-status');
            if (c && codeEl) {
                c.classList.remove('hidden');
                renderCodeInto({
                    codeEl,
                    statusEl,
                    url,
                    downloadUrl,
                    fileName: file.name,
                    ext,
                });
            } else {
                _showFallback(file, downloadUrl);
            }
            break;
        }
        case 'markdown': {
            const c = document.getElementById('markdown-container');
            const targetEl = document.getElementById('markdown-body');
            const statusEl = document.getElementById('markdown-status');
            if (c && targetEl) {
                c.classList.remove('hidden');
                renderMarkdownInto({
                    targetEl,
                    statusEl,
                    url,
                    downloadUrl,
                    fileName: file.name,
                });
            } else {
                _showFallback(file, downloadUrl);
            }
            break;
        }
        case 'archive': {
            const c = document.getElementById('archive-container');
            const targetEl = document.getElementById('archive-body');
            const statusEl = document.getElementById('archive-status');
            if (c && targetEl) {
                c.classList.remove('hidden');
                renderArchiveInto({
                    targetEl,
                    statusEl,
                    filePath: file.fullPath,
                    downloadUrl,
                    fileName: file.name,
                });
            } else {
                _showFallback(file, downloadUrl);
            }
            break;
        }
        case 'office':
        default:
            _showFallback(file, downloadUrl);
            break;
    }

    document.getElementById('modal-filename').textContent = file.name;
    const groupLabel = file.groupName || file.group_name || '';
    const groupChip = document.getElementById('modal-group-chip');
    const groupNameEl = document.getElementById('modal-group-name');
    if (groupChip && groupNameEl) {
        if (groupLabel) {
            groupNameEl.textContent = groupLabel;
            groupChip.classList.remove('hidden');
            const gid = file.groupId || file.group_id;
            groupChip.onclick = () => {
                if (gid) location.hash = `#/viewer/${encodeURIComponent(gid)}`;
            };
        } else {
            groupChip.classList.add('hidden');
        }
    }
    const posted = file.postedAt ? formatDate(file.postedAt) : '';
    document.getElementById('modal-meta').textContent = [
        file.sizeFormatted,
        posted ? i18nTf('viewer.posted', { date: posted }, `Posted ${posted}`) : formatDate(file.modified),
        file.reactions ? i18nTf('viewer.reactions', { n: formatCount(file.reactions) }, `${formatCount(file.reactions)} reactions`) : '',
        file.views ? i18nTf('viewer.views', { n: formatCount(file.views) }, `${formatCount(file.views)} views`) : '',
        file.goneAt ? i18nTf('gone.badge', { date: formatDate(file.goneAt) }, `Deleted on Telegram: ${formatDate(file.goneAt)}`) : '',
    ]
        .filter(Boolean)
        .join(' • ');
    _syncPostText(file);
    document.getElementById('modal-counter').textContent = `${index + 1} / ${state.files.length}`;
    document.getElementById('modal-download').href = downloadUrl;
    _setTypeChip(file);

    _syncPinButton(file);
    _syncConversationButton(file);
    _syncTelegramButton(file);
    syncTranscript(file, kind, { show: file.showText || (file.startAt != null ? 'said' : '') });

    const wasHidden = modal.classList.contains('hidden');
    modal.classList.remove('hidden');
    document.body.style.overflow = 'hidden';
    // Back (Android / browser / PWA edge swipe) closes the viewer instead
    // of leaving the page. Only the first open pushes; prev/next reuse it.
    if (wasHidden && _viewerOverlay == null) {
        _viewerOverlay = pushOverlay(() => closeMediaViewer());
    }

    // Continuous player: start slideshow for photos, videos handle it via onended.
    _stopSlideshow();
    if (file.type === 'images' || file.type === 'documents') _startSlideshow();
    const autoBadge = document.getElementById('modal-continuous-badge');
    if (autoBadge) autoBadge.classList.toggle('hidden', !_isAutoAdvance());

    prefetchNeighbor(index + 1);

    _renderReviewToolbar(file, index);
}

// Under the words: their translation and back.
function _syncTranslate(el, file, caption) {
    const btn = document.getElementById('modal-translate');
    if (!btn) return;
    btn.classList.toggle('hidden', !(state.role === 'admin' && state.assistant && file.id && !isPeerRow(file) && /\p{L}/u.test(caption)));
    btn.disabled = false;
    const label = (on) => (btn.textContent = on ? i18nT('tr.show_original', 'Show original') : i18nT('tr.message', 'Translate'));
    label(false);
    let on = false;
    const current = () => state.files?.[state.currentFileIndex]?.id === file.id;
    const show = () => {
        const text = on && translationOf('file', file.id, caption)?.text;
        captionInto(el, text || caption, closeMediaViewer);
    };
    btn.onclick = async (e) => {
        e.stopPropagation();
        on = !on;
        if (on) {
            btn.disabled = true;
            btn.textContent = i18nT('tr.busy', 'translating…');
            const done = await translateOne('file', { id: Number(file.id), text: caption }, () => current() && show());
            if (!current()) return;
            btn.disabled = false;
            on = done;
        }
        label(on);
        show();
    };
}

// The words of the file's post: two lines, a tap opens the rest.
function _syncPostText(file) {
    const el = document.getElementById('modal-post-text');
    if (!el) return;
    const caption = (file.caption || '').trim();
    captionInto(el, caption, closeMediaViewer);
    _syncTranslate(el, file, caption);
    el.classList.toggle('hidden', !el.textContent);
    el.setAttribute('aria-expanded', 'false');
    el.scrollTop = 0;
    el.onclick = () => {
        if (String(window.getSelection?.() || '')) return; // selecting to copy
        el.scrollTop = 0;
        el.setAttribute('aria-expanded', String(el.getAttribute('aria-expanded') !== 'true'));
    };
    el.onkeydown = (e) => {
        if (e.key !== 'Enter' && e.key !== ' ') return;
        e.preventDefault();
        e.stopPropagation(); // Space also plays and pauses
        el.click();
    };
}

// Generic "no inline preview" pane — used by the office case and as the
// safety net for any classifier branch whose markup is missing (which
// would otherwise leave the modal blank on a stale deploy).
function _showFallback(file, downloadUrl) {
    const c =
        document.getElementById('fallback-container') ||
        document.getElementById('office-container');
    if (!c) return;
    const ext = (file.name || '').split('.').pop()?.toLowerCase() || '';
    const isOffice = ['doc', 'docx', 'xls', 'xlsx', 'ppt', 'pptx', 'odt', 'ods', 'odp'].includes(
        ext,
    );
    const titleKey = isOffice ? 'viewer.fallback.office_title' : 'viewer.fallback.title';
    const messageKey = isOffice ? 'viewer.fallback.office_message' : 'viewer.fallback.message';
    const title = i18nT(titleKey, isOffice ? 'Office document' : 'No inline preview');
    const msg = i18nT(
        messageKey,
        isOffice
            ? 'Office documents render best in their native app — download to open.'
            : "This file type doesn't have a built-in preview.",
    );
    const dlLabel = i18nT('viewer.fallback.download', 'Download file');
    c.classList.remove('hidden');
    c.innerHTML = `
        <div class="text-center px-6 py-10 max-w-md mx-auto">
            <i class="ri-file-line text-6xl text-tg-textSecondary mb-4 inline-block"></i>
            <p class="text-tg-text mb-2 font-medium">${_escape(file.name || title)}</p>
            <p class="text-sm text-tg-textSecondary mb-5">${_escape(msg)}</p>
            ${
                downloadUrl
                    ? `<a href="${_escape(downloadUrl)}" download
                class="inline-flex items-center gap-2 px-5 py-2.5 bg-tg-blue hover:bg-tg-darkBlue rounded-lg text-sm text-white font-medium transition">
                <i class="ri-download-line"></i> <span>${_escape(dlLabel)}</span>
            </a>`
                    : ''
            }
        </div>
    `;
}

function _escape(text) {
    if (text == null) return '';
    return String(text)
        .replace(/&/g, '&amp;')
        .replace(/</g, '&lt;')
        .replace(/>/g, '&gt;')
        .replace(/"/g, '&quot;')
        .replace(/'/g, '&#039;');
}

let _prefetchLink = null;
function prefetchNeighbor(nextIndex) {
    const next = state.files[nextIndex];
    if (!next || next.type !== 'images') {
        if (_prefetchLink) {
            _prefetchLink.remove();
            _prefetchLink = null;
        }
        return;
    }
    // Same federated routing as the active-file URL. Prefetch link
    // tag's `.href` may be absolute, so endsWith() is the right comparator.
    const href = getMediaUrl(next);
    if (_prefetchLink && _prefetchLink.href.endsWith(href)) return;
    if (!_prefetchLink) {
        _prefetchLink = document.createElement('link');
        _prefetchLink.rel = 'prefetch';
        _prefetchLink.as = 'image';
        document.head.appendChild(_prefetchLink);
    }
    _prefetchLink.href = href;
}

function resetZoom() {
    zoomState = { scale: 1, panning: false, pointX: 0, pointY: 0 };
    const img = document.getElementById('modal-image');
    if (img) {
        img.style.transform = `translate(0px, 0px) scale(1)`;
        img.classList.remove('is-zoomed');
    }
    document.getElementById('image-container')?.classList.remove('is-zoomed');
}

// Zoom geometry: translate(pointX, pointY) scale(scale) around the image
// centre. Panning is clamped so the zoomed image can't be dragged off
// screen. Swipe-to-navigate and drag-to-close are disabled while zoomed
// (see _viewerGestureBlocked).
const ZOOM_MAX = 5;
const DOUBLE_TAP_SCALE = 2.5;

function _applyZoom(animate) {
    const img = document.getElementById('modal-image');
    const container = document.getElementById('image-container');
    if (!img) return;
    const s = zoomState.scale;
    if (s <= 1.001) {
        zoomState.scale = 1;
        zoomState.pointX = 0;
        zoomState.pointY = 0;
    } else if (container) {
        const maxX = ((s - 1) * container.clientWidth) / 2;
        const maxY = ((s - 1) * container.clientHeight) / 2;
        zoomState.pointX = Math.max(-maxX, Math.min(maxX, zoomState.pointX));
        zoomState.pointY = Math.max(-maxY, Math.min(maxY, zoomState.pointY));
    }
    img.style.transition = animate ? 'transform 180ms ease-out' : 'none';
    img.style.transform = `translate(${zoomState.pointX}px, ${zoomState.pointY}px) scale(${zoomState.scale})`;
    const zoomed = zoomState.scale > 1;
    img.classList.toggle('is-zoomed', zoomed);
    container?.classList.toggle('is-zoomed', zoomed);
}

// Zoom to `next` keeping the image point under (cx, cy) — viewport
// coordinates — fixed on screen.
function _zoomAt(next, cx, cy, animate) {
    const container = document.getElementById('image-container');
    if (!container) return;
    const r = container.getBoundingClientRect();
    const mx = cx - (r.left + r.width / 2);
    const my = cy - (r.top + r.height / 2);
    const s0 = zoomState.scale;
    const s1 = Math.min(Math.max(1, next), ZOOM_MAX);
    zoomState.pointX = mx - (s1 / s0) * (mx - zoomState.pointX);
    zoomState.pointY = my - (s1 / s0) * (my - zoomState.pointY);
    zoomState.scale = s1;
    _applyZoom(animate);
}

// Pointer bookkeeping for the image pane (touch + pen + mouse).
const _imgPointers = new Map(); // pointerId → {x, y}
let _pinch = null; // { dist, scale, midX, midY, px, py }
let _multiTouch = false; // a 2nd finger touched down during this gesture
let _lastTap = { t: 0, x: 0, y: 0 };

/** True while the image is zoomed or a pinch is in progress. */
function _viewerGestureBlocked() {
    return zoomState.scale > 1 || _multiTouch || _imgPointers.size > 1;
}

let _imageGesturesWired = false;
function _wireImageGesturesOnce() {
    if (_imageGesturesWired) return;
    const container = document.getElementById('image-container');
    if (!container) return;
    _imageGesturesWired = true;

    const mid = () => {
        const [a, b] = [..._imgPointers.values()];
        return { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2, d: Math.hypot(a.x - b.x, a.y - b.y) };
    };

    container.addEventListener('pointerdown', (e) => {
        if (e.pointerType === 'mouse' && e.button !== 0) return;
        _imgPointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
        if (_imgPointers.size === 2) {
            _multiTouch = true;
            const m = mid();
            _pinch = {
                dist: m.d || 1,
                scale: zoomState.scale,
                midX: m.x,
                midY: m.y,
                px: zoomState.pointX,
                py: zoomState.pointY,
            };
            _lastTap.t = 0;
            return;
        }
        if (_imgPointers.size !== 1) return;
        // Double tap (touch / pen) toggles 2.5× at the tapped point.
        if (e.pointerType !== 'mouse') {
            const now = Date.now();
            if (
                now - _lastTap.t < 300 &&
                Math.hypot(e.clientX - _lastTap.x, e.clientY - _lastTap.y) < 30
            ) {
                _lastTap.t = 0;
                if (zoomState.scale > 1) {
                    zoomState.scale = 1;
                    _applyZoom(true);
                } else {
                    _zoomAt(DOUBLE_TAP_SCALE, e.clientX, e.clientY, true);
                }
                return;
            }
            _lastTap = { t: now, x: e.clientX, y: e.clientY };
        }
        if (zoomState.scale > 1) {
            zoomState.panning = true;
            zoomState.startX = e.clientX - zoomState.pointX;
            zoomState.startY = e.clientY - zoomState.pointY;
            try {
                container.setPointerCapture(e.pointerId);
            } catch {}
        }
    });
    container.addEventListener('pointermove', (e) => {
        const p = _imgPointers.get(e.pointerId);
        if (!p) return;
        p.x = e.clientX;
        p.y = e.clientY;
        if (_pinch && _imgPointers.size >= 2) {
            const m = mid();
            const s1 = Math.min(Math.max(1, _pinch.scale * (m.d / _pinch.dist)), ZOOM_MAX);
            // Keep the image point that was under the starting midpoint
            // under the current midpoint (pinch + two-finger pan).
            const r = container.getBoundingClientRect();
            const cx = r.left + r.width / 2;
            const cy = r.top + r.height / 2;
            const k = s1 / _pinch.scale;
            zoomState.scale = s1;
            zoomState.pointX = m.x - cx - k * (_pinch.midX - cx - _pinch.px);
            zoomState.pointY = m.y - cy - k * (_pinch.midY - cy - _pinch.py);
            _applyZoom(false);
            return;
        }
        if (zoomState.panning && zoomState.scale > 1) {
            zoomState.pointX = e.clientX - zoomState.startX;
            zoomState.pointY = e.clientY - zoomState.startY;
            _applyZoom(false);
        }
    });
    const end = (e) => {
        if (!_imgPointers.delete(e.pointerId)) return;
        if (_imgPointers.size < 2) _pinch = null;
        if (_imgPointers.size === 1 && zoomState.scale > 1) {
            // One finger left after a pinch: continue as a pan from here.
            const [rest] = [..._imgPointers.values()];
            zoomState.panning = true;
            zoomState.startX = rest.x - zoomState.pointX;
            zoomState.startY = rest.y - zoomState.pointY;
        }
        if (_imgPointers.size === 0) {
            zoomState.panning = false;
            // Keep blocking swipe/close until the next gesture starts.
            setTimeout(() => {
                if (_imgPointers.size === 0) _multiTouch = false;
            }, 0);
            if (zoomState.scale < 1.05) {
                zoomState.scale = 1;
                _applyZoom(true);
            }
        }
    };
    container.addEventListener('pointerup', end);
    container.addEventListener('pointercancel', end);
}

function setupImageZoom() {
    const img = document.getElementById('modal-image');
    _wireImageGesturesOnce();
    img.onwheel = (e) => {
        e.preventDefault();
        const delta = e.deltaY > 0 ? 0.9 : 1.1;
        _zoomAt(zoomState.scale * delta, e.clientX, e.clientY, false);
    };
}

// ============================================================================
// VideoPlayer — class-based controller for #modal-video and friends.
// ============================================================================

const VOL_LS_KEY = 'video-volume';
const MUTED_LS_KEY = 'video-muted';
const SPEED_LS_KEY = 'video-speed';
const AUTOPLAY_LS_KEY = 'viewer-autoplay';
const HOVER_TIMEOUT_MS = 2000;

const SUPPORTS_HOVER =
    typeof window.matchMedia === 'function' ? window.matchMedia('(hover: hover)').matches : true;

function formatTime(seconds) {
    if (!Number.isFinite(seconds) || seconds < 0) return '00:00';
    const total = Math.floor(seconds);
    const h = Math.floor(total / 3600);
    const m = Math.floor((total % 3600) / 60);
    const s = total % 60;
    const pad = (n) => String(n).padStart(2, '0');
    return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${pad(m)}:${pad(s)}`;
}

class VideoPlayer {
    constructor() {
        this.video = document.getElementById('modal-video');
        this.container = document.getElementById('video-container');
        this.tapLayer = document.getElementById('video-tap-layer');
        this.controls = document.getElementById('video-controls');
        this.playBtn = document.getElementById('video-play-btn');
        this.skipBackBtn = document.getElementById('video-skip-back');
        this.skipFwdBtn = document.getElementById('video-skip-fwd');
        this.centerPlay = document.getElementById('video-center-play');
        this.muteBtn = document.getElementById('video-mute-btn');
        this.volume = document.getElementById('video-volume');
        this.curTime = document.getElementById('video-current-time');
        this.durTime = document.getElementById('video-duration');
        this.progressBar = document.getElementById('video-progress-container');
        this.progressHitzone =
            document.getElementById('video-progress-hitzone') || this.progressBar;
        this.progressFill = document.getElementById('video-progress-fill');
        this.progressDot = document.getElementById('video-progress-dot');
        this.bufferedLayer = document.getElementById('video-buffered-layer');
        this.chapterLayer = document.getElementById('video-chapter-layer');
        this.hoverTime = document.getElementById('video-hover-time');
        this.spritePreview = document.getElementById('video-sprite-preview');
        // Inner Netflix-style preview parts. The frame paints the sprite
        // background (size set inline per clip), the time pill labels it,
        // and the pending overlay surfaces the spinner while a sidecar
        // generation is still in flight. The snapshot canvas is the
        // live-frame fallback we render before the sidecar finishes.
        this.spriteFrame = document.getElementById('video-sprite-frame');
        this.spriteTime = document.getElementById('video-sprite-time');
        this.spritePending = document.getElementById('video-sprite-pending');
        this.spriteSnapshot = document.getElementById('video-sprite-snapshot');
        this.spriteProgress = document.getElementById('video-sprite-progress');
        this.filmstrip = document.getElementById('video-filmstrip');
        this.filmstripTrack = document.getElementById('filmstrip-track');
        this.filmstripPrev = document.getElementById('filmstrip-prev');
        this.filmstripNext = document.getElementById('filmstrip-next');
        this._filmstripTimeFloat = document.getElementById('filmstrip-time-float');
        this._filmstripLastIdx = -1;
        this.spinner = document.getElementById('video-spinner');
        this.errorOverlay = document.getElementById('video-error');
        this.errorMsg = document.getElementById('video-error-msg');
        this.retryBtn = document.getElementById('video-retry-btn');
        this.copyOverlay = document.getElementById('video-copy');
        this.speedBtn = document.getElementById('video-settings-btn');
        this.speedMenu = document.getElementById('video-speed-menu');
        this.speedOpts = Array.from(document.querySelectorAll('.speed-opt[data-speed]'));
        this.pipBtn = document.getElementById('video-pip-btn');
        this.fsBtn = document.getElementById('video-fullscreen-btn');
        this.seekBackOverlay = document.getElementById('video-seek-back-overlay');
        this.seekFwdOverlay = document.getElementById('video-seek-fwd-overlay');
        this.seekBackLabel = document.getElementById('video-seek-back-label');
        this.seekFwdLabel = document.getElementById('video-seek-fwd-label');

        // Hide PiP button if browser lacks support.
        if (this.pipBtn && !document.pictureInPictureEnabled) {
            this.pipBtn.style.display = 'none';
        }
        // Honour user's "Show PiP / Show speed button" preferences from
        // Settings → Video Player. Inverted-sense keys ('1' = hidden) so
        // the legacy default (both visible) survives without migration.
        if (this.pipBtn && localStorage.getItem('viewer-hide-pip') === '1') {
            this.pipBtn.style.display = 'none';
        }
        if (this.speedBtn && localStorage.getItem('viewer-hide-speed') === '1') {
            this.speedBtn.style.display = 'none';
        }

        this._currentUrl = null;
        this._storageKey = null;
        this._lastSavedAt = 0;
        this._dragging = false;
        this._wasPlayingBeforeDrag = false;
        this._resumePlayed = false;
        this._hideTimer = null;
        this._lastDoubleTapAt = 0;
        this._lastTapAt = 0;
        this._lastTapX = 0;
        // RAF throttle for hover preview — avoids forced layout on every
        // pointermove event (typically 60+ fps). We record the latest X
        // and render it once per animation frame.
        this._rafPending = false;
        this._lastMoveX = null;
        // Cached progress-bar rect, invalidated on resize/fullscreen.
        this._barRect = null;

        this._wireOnce();
    }

    /** Boot-time wiring — runs once per VideoPlayer instance. */
    _wireOnce() {
        // Play / pause.
        this.playBtn.onclick = () => this.togglePlay();
        this.centerPlay.onclick = () => this.togglePlay();

        // Skip backward / forward — same step as ArrowLeft / ArrowRight.
        const skipStep = () => parseInt(localStorage.getItem('viewer-skip-step'), 10) || 5;
        this.skipBackBtn.onclick = () => this.seekRelative(-skipStep());
        this.skipFwdBtn.onclick = () => this.seekRelative(skipStep());

        // Tap layer = anywhere on the video pane that ISN'T a control.
        // pointerdown captures whether controls were hidden BEFORE
        // pointermove (which fires between down and click) can show them.
        // Also handles mobile double-tap seek.
        this.tapLayer.onpointerdown = (e) => {
            this._controlsWereHidden = !this._controlsVisible();
            if (SUPPORTS_HOVER) return;
            const now = Date.now();
            if (now - this._lastTapAt < 320 && Math.abs(e.clientX - this._lastTapX) < 60) {
                const rect = this.tapLayer.getBoundingClientRect();
                const isLeft = e.clientX - rect.left < rect.width / 2;
                const step = skipStep();
                this.seekRelative(isLeft ? -step : step);
                this._flashSeekOverlay(isLeft, step);
                this._lastTapAt = 0;
                // The second tap's click would toggle play/pause right after
                // the seek — swallow clicks for the next ~350 ms.
                this._suppressClickUntil = now + 350;
            } else {
                this._lastTapAt = now;
                this._lastTapX = e.clientX;
            }
        };

        // If controls were hidden at pointerdown, first click just reveals
        // them without toggling play — so tapping the video to "wake"
        // the controls doesn't accidentally pause.
        this.tapLayer.onclick = (e) => {
            if (Date.now() < (this._suppressClickUntil || 0)) {
                e.stopPropagation();
                return;
            }
            if (this._controlsWereHidden) {
                this._controlsWereHidden = false;
                this._showControls(true);
            } else {
                this.togglePlay();
            }
            e.stopPropagation();
        };
        this.tapLayer.ondblclick = (e) => {
            // Touch: a double tap is the ±N s seek gesture handled in
            // onpointerdown — it must not also toggle fullscreen.
            if (!SUPPORTS_HOVER) {
                e.stopPropagation();
                return;
            }
            if (localStorage.getItem('viewer-dbl-tap-fs') === '0') {
                e.stopPropagation();
                return;
            }
            this.toggleFullscreen();
            e.stopPropagation();
        };

        // Auto-hide on desktop when the cursor wanders inside the modal.
        this.container.onpointermove = (e) => {
            if (e.pointerType === 'touch') return;
            this._showControls();
        };
        this.container.onpointerleave = () => {
            if (!SUPPORTS_HOVER) return;
            if (!this.video.paused) this._scheduleHide(800);
        };

        // Wheel = volume.
        this.container.onwheel = (e) => {
            e.preventDefault();
            const step = e.deltaY > 0 ? -0.05 : 0.05;
            this._setVolume(Math.max(0, Math.min(1, this.video.volume + step)));
        };

        // Seek bar — pointer events for unified mouse / touch / pen.
        this._wireSeekBar();

        // Volume slider.
        this.volume.oninput = () => {
            const v = parseFloat(this.volume.value);
            if (!Number.isFinite(v)) return;
            this._setVolume(v);
        };

        // Mute button.
        this.muteBtn.onclick = () => {
            this.video.muted = !this.video.muted;
            // Bump volume off zero so unmuting actually plays sound.
            if (!this.video.muted && this.video.volume === 0) this._setVolume(0.5);
        };

        // Speed menu trigger.
        this.speedBtn.onclick = (e) => {
            e.stopPropagation();
            this.speedMenu.classList.toggle('hidden');
        };
        this.speedOpts.forEach((opt) => {
            opt.onclick = () => {
                const r = parseFloat(opt.dataset.speed);
                if (!Number.isFinite(r) || r <= 0) return;
                this._setSpeed(r);
                this.speedMenu.classList.add('hidden');
            };
        });

        // PiP.
        this.pipBtn.onclick = async () => {
            try {
                if (document.pictureInPictureElement) {
                    await document.exitPictureInPicture();
                } else if (document.pictureInPictureEnabled) {
                    await this.video.requestPictureInPicture();
                }
            } catch (e) {
                showToast(
                    i18nTf(
                        'viewer.video.pip_failed',
                        { msg: e.message },
                        `PiP unavailable: ${e.message}`,
                    ),
                    'error',
                );
            }
        };

        // Fullscreen — fullscreen the container so our custom controls stay.
        this.fsBtn.onclick = () => this.toggleFullscreen();
        // Keep a ref so unload() can detach — otherwise every viewer open
        // adds another listener and stale ones fire after the modal closes.
        this._onFullscreenChange = () => {
            this._refreshFsIcon();
            this._barRect = null; // layout shifts on fullscreen — force re-measure
        };
        document.addEventListener('fullscreenchange', this._onFullscreenChange);
        // iOS Safari: native video fullscreen fires these instead
        this.video.addEventListener('webkitbeginfullscreen', this._onFullscreenChange);
        this.video.addEventListener('webkitendfullscreen', this._onFullscreenChange);

        // Retry button (error overlay).
        this.retryBtn.onclick = () => {
            if (!this._currentUrl) return;
            this._hideError();
            this._copyAsked = null;
            this.video.src = this._currentUrl;
            this.video.load();
            this.video.play().catch(() => {});
        };

        // Stop pointerdown inside the controls from bubbling to the
        // attachDragDismiss handler on #modal-swipe — without this the
        // pull-down-to-dismiss fires while you're scrubbing the seek bar.
        this.controls.addEventListener('pointerdown', (e) => e.stopPropagation());

        // ---- per-element video event hooks (re-assigned on each .load(), but
        // these handlers are stateless wrt the source so we can wire once). ----
        this.video.onplay = () => {
            this._refreshPlayIcons();
            if (this.video.paused === false) this._scheduleHide();
        };
        this.video.onpause = () => {
            this._refreshPlayIcons();
            this._showControls(true);
            // Never spin over a paused clip; a resume that has to wait
            // fires `waiting` again.
            if (this.video.readyState >= 2) this._clearWaiting();
        };
        this.video.onended = () => {
            this._refreshPlayIcons();
            this._showControls(true);
            if (this._storageKey) localStorage.removeItem(this._storageKey);
            // Auto-advance: jump to the next file in the gallery list
            // when the user opted in. Skipped when looping is on (loop
            // would re-fire onended forever) or when the modal has
            // already been closed.
            if (localStorage.getItem('viewer-auto-advance') === '1' && !this.video.loop) {
                try {
                    setTimeout(() => {
                        try {
                            navigateMedia(1);
                        } catch {}
                    }, 60);
                } catch {}
            }
        };
        this.video.onvolumechange = () => {
            this._refreshVolumeUi();
            try {
                localStorage.setItem(VOL_LS_KEY, String(this.video.volume));
                localStorage.setItem(MUTED_LS_KEY, this.video.muted ? '1' : '0');
            } catch {}
        };
        this.video.ontimeupdate = () => {
            // Playback is demonstrably moving again → not buffering.
            const t = this.video.currentTime;
            if (this._waiting && t !== this._lastWaitTime && !this.video.paused) {
                this._clearWaiting();
            }
            this._lastWaitTime = t;
            this._onTimeUpdate();
        };
        this.video.onprogress = () => this._renderBuffered();
        this.video.ondurationchange = () => {
            this.durTime.textContent = formatTime(this.video.duration || 0);
            this._renderBuffered();
        };
        // Buffering spinner. `stalled` is deliberately ignored — it fires
        // during perfectly smooth progressive playback whenever the
        // network pauses for a moment, and nothing but canplay/playing
        // hid the spinner again, so it sat over a playing video.
        // `waiting` sets a flag; `playing` or currentTime advancing
        // clears it. Cold start (no frame yet) shows the spinner at once,
        // mid-playback waits/seeks only after 200 ms (most resolve
        // sooner), and it never shows while paused.
        this.video.onwaiting = () => this._markWaiting();
        this.video.onseeking = () => {
            if (!this.video.paused) this._markWaiting();
        };
        this.video.onseeked = () => {
            if (this.video.readyState >= 3) this._clearWaiting();
        };
        this.video.oncanplay = () => {
            if (this.video.paused) this._clearWaiting();
        };
        this.video.onplaying = () => this._clearWaiting();
        this.video.onloadeddata = () => {
            if (this.video.paused) this._clearWaiting();
            // Sound without a picture: the browser knows only the audio in it.
            if (!this.video.videoWidth && this._file?.type === 'videos') this._askForCopy();
        };
        this.video.onerror = () => this._showError();
        this.video.onratechange = () => this._refreshSpeedUi();

        // ---- Sidecar sprite WS subscriptions --------------------------------
        // When the Go sidecar (or in-process ffmpeg fallback) finishes
        // generating sprites for one or more videos, it broadcasts
        // `seekbar_done` per file. If the finished id matches the clip
        // currently open in the viewer AND we were in "pending" state,
        // kick `_fetchSpriteMeta`'s tryFetch closure immediately so the
        // preview tile flips to "ready" without waiting for the backoff
        // poll. The `_spriteRetry` callable is rebound on every load();
        // null-check makes events between clips safe.
        const _onSeekbarFinish = (msg) => {
            if (!msg) return;
            const finishedId = String(msg.download_id ?? msg.video_id ?? msg.id ?? '');
            if (!finishedId || !this._spriteFileId) return;
            if (finishedId !== this._spriteFileId) return;
            // Only re-poke when we're still waiting (pending). When
            // already ready, the operator may just be doing a wipe-and-
            // re-gen sweep — still useful to refetch so the new sprite
            // bytes show up, but we use the same retry function so it
            // re-loads the image with the latest URL.
            if (typeof this._spriteRetry === 'function') {
                try {
                    this._spriteRetry();
                } catch {
                    /* swallow — fallthrough leaves the preview as-is */
                }
            }
        };
        // The `seekbar_*` event family carries individual file
        // completions; the rebuild family carries them too after a
        // wipe sweep. Subscribe to both so a "Wipe + scan" cycle
        // refreshes the viewer's tile mid-watch.
        ws.on('seekbar_done', _onSeekbarFinish);
        ws.on('seekbar_rebuild_done', _onSeekbarFinish);
        // Per-file completion notifications fired by `pregenerateSeekbar`
        // (server-side broadcast helper) when a single video finishes.
        ws.on('seekbar_sprite_ready', _onSeekbarFinish);
    }

    // ----- public lifecycle --------------------------------------------------

    /** Load a new clip. Resets all UI BEFORE any event fires. */
    load(url, fileFullPath, file = null) {
        this._file = file;
        this._copyAsked = null;
        this._hideCopy();
        url = knownCopy(file) || url;
        this._currentUrl = url;
        this._watch?.stop();
        this._watch = null;
        this._storageKey = `video-progress-${fileFullPath}`;
        this._resumePlayed = false;
        this._lastSavedAt = 0;
        this._sprite = null;
        this._spriteTileH = 0;
        this._fetchSpriteMeta(file);
        // Reset the auto-retry counter — a fresh clip gets a fresh
        // chance to recover from the spurious mobile-Safari error 4
        // that fires on initial src assignment. See `_showError()`.
        this._errorRetries = 0;

        // Pause + rewind the OLD source first so a stale ontimeupdate /
        // onloadedmetadata can't fire after the new clip's UI reset and
        // re-paint the seek bar with the previous clip's position. Without
        // this, switching clips from the gallery left the playhead and
        // play-icon mid-track.
        try {
            this.video.pause();
        } catch {}
        try {
            this.video.currentTime = 0;
        } catch {}
        try {
            this.video.onloadedmetadata = null;
        } catch {}

        // Reset UI synchronously so the previous clip's state never bleeds in.
        this.curTime.textContent = '00:00';
        this.durTime.textContent = '00:00';
        this.progressFill.style.width = '0%';
        this.progressDot.style.left = '0%';
        if (this.bufferedLayer) this.bufferedLayer.innerHTML = '';
        this.playBtn.innerHTML = '<i class="ri-play-fill text-2xl"></i>';
        this.playBtn.setAttribute('aria-label', i18nT('viewer.video.play', 'Play'));
        this.centerPlay.classList.remove('hidden');
        this._hideError();
        // Cold start: no frame yet → spinner right away (cleared by
        // playing / loadeddata-while-paused / timeupdate).
        this._waiting = true;
        this._lastWaitTime = 0;
        clearTimeout(this._spinnerTimer);
        this._showSpinner(true);

        // Restore persisted volume + mute + speed.
        const savedVol = parseFloat(localStorage.getItem(VOL_LS_KEY) ?? '1');
        if (Number.isFinite(savedVol)) this.video.volume = Math.max(0, Math.min(1, savedVol));
        this.video.muted = localStorage.getItem(MUTED_LS_KEY) === '1';
        const savedSpeed = parseFloat(localStorage.getItem(SPEED_LS_KEY) ?? '1');
        this.video.playbackRate = Number.isFinite(savedSpeed) && savedSpeed > 0 ? savedSpeed : 1;
        this._refreshVolumeUi();
        this._refreshSpeedUi();
        this._refreshFsIcon();

        // Apply the loop preference — re-read every load() so a setting
        // change between clips takes effect on the next open.
        try {
            this.video.loop = localStorage.getItem('viewer-loop') === '1';
        } catch {}

        // Resume — race-safe (apply inline if metadata's already there).
        // Honour the "Remember position" toggle: when the user disables
        // it via Settings → Video Player, the saved key is still read on
        // the file's own per-clip path (so old saves don't disappear)
        // but we never SEEK to it.
        const canResume = resumeAllowed();
        // Found by what it shows: from that moment on.
        const startAt = file?.startAt ?? (file?.shownAt ? file.shownAt / 1000 : undefined);
        const watch = followPlayback(this.video, file);
        this._watch = watch;
        // The place another browser left counts more than this one's.
        const place = canResume && startAt == null ? watch.place() : Promise.resolve(null);
        const applyResume = async () => {
            if (this._resumePlayed) return;
            this._resumePlayed = true;
            if (startAt != null) {
                // Opened from a search hit: that second, not the last position.
                this.video.currentTime = startAt;
                return;
            }
            if (!canResume) return;
            const known = await Promise.race([place, new Promise((done) => setTimeout(done, 4000))]);
            // Another clip, or the user has already moved on in this one.
            if (this._watch !== watch || this.video.currentTime > 5) return;
            if (known?.done) return;
            const time = known ? known.position : parseFloat(localStorage.getItem(this._storageKey));
            const dur = this.video.duration;
            if (!Number.isFinite(time) || time <= 0) return;
            if (Number.isFinite(dur) && time >= dur) return;
            try {
                this.video.currentTime = time;
            } catch {}
            const ts = formatTime(time);
            showToast(i18nTf('viewer.video.resumed', { time: ts }, `Resumed at ${ts}`));
        };
        this.video.onloadedmetadata = applyResume;

        // Swap the source.
        this.video.src = url;
        try {
            this.video.load();
        } catch {}

        if (this.video.readyState >= 1) applyResume();

        this._showControls(true);

        // Honour the user's "Autoplay videos" setting (Settings → Video
        // Player). Browsers block autoplay-with-sound on first
        // interaction, so if we ever can't start with audio we fall back
        // to a muted start — the user can unmute with one click. The
        // mute state we already restored above wins when present.
        const shouldAutoplay =
            localStorage.getItem(AUTOPLAY_LS_KEY) === '1' ||
            localStorage.getItem('viewer-auto-advance') === '1';
        if (shouldAutoplay) {
            const tryPlay = () => {
                this.video.play().catch(() => {
                    // Browser refused (autoplay policy) — flip mute on
                    // and try once more. If that also fails we silently
                    // leave the centre play button up for the user.
                    if (!this.video.muted) {
                        this.video.muted = true;
                        this._refreshVolumeUi();
                        this.video.play().catch(() => {});
                    }
                });
            };
            // Wait for at least metadata so the play() promise resolves
            // cleanly on slow links; oncanplay covers cold cache too.
            if (this.video.readyState >= 2) tryPlay();
            else this.video.addEventListener('canplay', tryPlay, { once: true });
        }
    }

    /** Stop any in-flight network activity and reset playback. */
    unload() {
        this._watch?.stop();
        this._watch = null;
        try {
            this.video.pause();
        } catch {}
        // Suppress the `error` event that some browsers (mobile Safari
        // especially) fire when the in-flight fetch is aborted by
        // `removeAttribute('src') + load()`. Without this guard the
        // spurious teardown error trips `_showError()` and the next
        // .load() call sees a stale errorOverlay state racing against
        // the new src assignment — which is exactly how the "Error 4 →
        // tap Retry → plays fine" report happens.
        try {
            this.video.onerror = null;
        } catch {}
        try {
            this.video.removeAttribute('src');
        } catch {}
        try {
            this.video.load();
        } catch {}
        // Drop the metadata-loaded handler so a stale resume from the
        // previous clip can't seek the next file to the wrong position.
        try {
            this.video.onloadedmetadata = null;
        } catch {}
        // Re-arm the error handler so a future .load() on the same
        // VideoPlayer instance can still surface real errors. The
        // handler itself does the auto-retry-once dance.
        try {
            this.video.onerror = () => this._showError();
        } catch {}
        if (document.pictureInPictureElement) {
            document.exitPictureInPicture().catch(() => {});
        }
        this._currentUrl = null;
        this._file = null;
        this._copyAsked = null;
        this._hideCopy();
        this._storageKey = null;
        this._resumePlayed = false;
        if (this._hideTimer) {
            clearTimeout(this._hideTimer);
            this._hideTimer = null;
        }
        // Kill any in-flight sprite poll. The Symbol token already makes
        // late image-load callbacks no-op, but the timer would otherwise
        // keep firing for up to 60 s after the modal closed.
        if (this._spritePollTimer) {
            clearTimeout(this._spritePollTimer);
            this._spritePollTimer = null;
        }
        this._spriteRetry = null;
        this._spriteFileId = null;
        this._spriteState = 'disabled';
        this._chaptersDur = 0;
        this._barRect = null;
        this._lastMoveX = null;
        this._rafPending = false;
        if (this.chapterLayer) this.chapterLayer.innerHTML = '';
        if (this.spriteSnapshot) this.spriteSnapshot.classList.add('hidden');
        if (this.spriteProgress) this.spriteProgress.classList.add('hidden');
        if (this.spritePreview) {
            this.spritePreview.classList.add('hidden');
            this.spritePreview.dataset.state = 'disabled';
        }
        if (this.filmstrip) this.filmstrip.classList.add('hidden');
        if (this.filmstripTrack) this.filmstripTrack.innerHTML = '';
        if (this._filmstripTimeFloat) this._filmstripTimeFloat.classList.remove('visible');
        this._filmstripLastIdx = -1;
        this.speedMenu.classList.add('hidden');
        this._hideError();
        this._waiting = false;
        clearTimeout(this._spinnerTimer);
        this._showSpinner(false);
    }

    /** Permanently tear down — call when the player is being thrown away. */
    destroy() {
        this.unload();
        if (this._onFullscreenChange) {
            document.removeEventListener('fullscreenchange', this._onFullscreenChange);
            this.video.removeEventListener('webkitbeginfullscreen', this._onFullscreenChange);
            this.video.removeEventListener('webkitendfullscreen', this._onFullscreenChange);
            this._onFullscreenChange = null;
        }
    }

    togglePlay() {
        if (this.video.paused) this.video.play().catch(() => {});
        else this.video.pause();
    }

    seekRelative(delta) {
        if (!Number.isFinite(this.video.duration) || this.video.duration <= 0) return;
        const next = Math.max(0, Math.min(this.video.duration, this.video.currentTime + delta));
        this.video.currentTime = next;
    }

    seekToFraction(frac) {
        if (!Number.isFinite(this.video.duration) || this.video.duration <= 0) return;
        const f = Math.max(0, Math.min(1, frac));
        this.video.currentTime = f * this.video.duration;
    }

    async toggleFullscreen() {
        try {
            if (document.fullscreenElement) {
                await document.exitFullscreen();
            } else if (this.video.webkitDisplayingFullscreen) {
                this.video.webkitExitFullscreen();
            } else if (this.container.requestFullscreen) {
                await this.container.requestFullscreen();
            } else if (this.video.webkitEnterFullscreen) {
                this.video.webkitEnterFullscreen();
            }
        } catch (e) {
            if (this.video.webkitEnterFullscreen) {
                try {
                    this.video.webkitEnterFullscreen();
                    return;
                } catch {}
            }
            showToast(
                i18nTf(
                    'viewer.video.fullscreen_failed',
                    { msg: e.message },
                    `Fullscreen unavailable: ${e.message}`,
                ),
                'error',
            );
        }
    }

    /** Routes a viewer-scoped keydown event. Returns true if handled. */
    handleKey(e) {
        const v = this.video;
        switch (e.key) {
            case ' ':
            case 'k':
            case 'K':
                this.togglePlay();
                return true;
            case 'ArrowLeft': {
                // Configurable skip step (Settings → Video Player). Shift
                // jumps 2× the step for power users.
                const step = parseInt(localStorage.getItem('viewer-skip-step'), 10) || 5;
                this.seekRelative(e.shiftKey ? -step * 2 : -step);
                return true;
            }
            case 'ArrowRight': {
                const step = parseInt(localStorage.getItem('viewer-skip-step'), 10) || 5;
                this.seekRelative(e.shiftKey ? step * 2 : step);
                return true;
            }
            case 'ArrowUp':
                this._setVolume(Math.min(1, v.volume + 0.05));
                return true;
            case 'ArrowDown':
                this._setVolume(Math.max(0, v.volume - 0.05));
                return true;
            case 'm':
            case 'M':
                v.muted = !v.muted;
                if (!v.muted && v.volume === 0) this._setVolume(0.5);
                return true;
            case 'f':
            case 'F':
                this.toggleFullscreen();
                return true;
            case 'c':
            case 'C':
                return !(e.ctrlKey || e.metaKey) && toggleCaptions();
            case ',':
            case '<':
                this._setSpeed(Math.max(0.25, +(v.playbackRate - 0.25).toFixed(2)));
                return true;
            case '.':
            case '>':
                this._setSpeed(Math.min(2, +(v.playbackRate + 0.25).toFixed(2)));
                return true;
            default:
                if (/^[0-9]$/.test(e.key)) {
                    this.seekToFraction(parseInt(e.key, 10) / 10);
                    return true;
                }
                return false;
        }
    }

    // ----- internals ---------------------------------------------------------

    _wireSeekBar() {
        // Pointer events fire on the wider hit-zone (24 px tall) so the
        // user always finds the bar on touch — but we read geometry off
        // the visual track so the played fraction is computed against
        // what the eye actually sees.
        const hit = this.progressHitzone;
        const bar = this.progressBar;
        const seekTo = (clientX) => {
            if (!Number.isFinite(this.video.duration) || this.video.duration <= 0) return;
            const rect = bar.getBoundingClientRect();
            const ratio = Math.max(0, Math.min(1, (clientX - rect.left) / rect.width));
            this.video.currentTime = ratio * this.video.duration;
            try {
                hit.setAttribute('aria-valuenow', String(Math.round(ratio * 100)));
            } catch {}
        };
        hit.onpointerdown = (e) => {
            this._dragging = true;
            this._wasPlayingBeforeDrag = !this.video.paused;
            if (this._wasPlayingBeforeDrag) this.video.pause();
            try {
                hit.setPointerCapture?.(e.pointerId);
            } catch {}
            hit.classList.add('is-active');
            seekTo(e.clientX);
            this._renderHoverPreview(e.clientX);
            e.preventDefault();
        };
        hit.onpointermove = (e) => {
            if (this._dragging) {
                seekTo(e.clientX);
                this._renderHoverPreview(e.clientX);
            } else {
                // RAF-throttle hover preview when not dragging so we don't
                // force a layout recalc on every native pointer event.
                this._lastMoveX = e.clientX;
                if (!this._rafPending) {
                    this._rafPending = true;
                    requestAnimationFrame(() => {
                        this._rafPending = false;
                        if (this._lastMoveX !== null) {
                            this._renderHoverPreview(this._lastMoveX);
                        }
                    });
                }
            }
        };
        hit.onpointerleave = () => {
            if (!this._dragging) this._hideHoverPreview();
        };
        const endDrag = (e) => {
            hit.classList.remove('is-active');
            if (!this._dragging) {
                this._hideHoverPreview();
                return;
            }
            this._dragging = false;
            try {
                hit.releasePointerCapture?.(e.pointerId);
            } catch {}
            // On touch the user has lifted — preview should retreat so
            // the next tap shows it fresh. On mouse the cursor often
            // lingers, so leave preview visible until pointerleave.
            if (e.pointerType === 'touch' || e.pointerType === 'pen') {
                this._hideHoverPreview();
            }
            if (this._wasPlayingBeforeDrag) this.video.play().catch(() => {});
        };
        hit.onpointerup = endDrag;
        hit.onpointercancel = endDrag;
        // Keyboard scrub: arrow / page / home / end while the bar has
        // focus. Honours the same skip-step setting as the global
        // shortcuts so power users get a consistent step everywhere.
        hit.onkeydown = (e) => {
            const dur = this.video.duration;
            if (!Number.isFinite(dur) || dur <= 0) return;
            const step = parseInt(localStorage.getItem('viewer-skip-step'), 10) || 5;
            let delta = 0;
            switch (e.key) {
                case 'ArrowLeft':
                    delta = -(e.shiftKey ? step * 2 : step);
                    break;
                case 'ArrowRight':
                    delta = e.shiftKey ? step * 2 : step;
                    break;
                case 'PageDown':
                    delta = -dur / 10;
                    break;
                case 'PageUp':
                    delta = dur / 10;
                    break;
                case 'Home':
                    this.video.currentTime = 0;
                    e.preventDefault();
                    return;
                case 'End':
                    this.video.currentTime = Math.max(0, dur - 0.5);
                    e.preventDefault();
                    return;
                default:
                    return;
            }
            if (delta) {
                this.seekRelative(delta);
                e.preventDefault();
            }
        };
    }

    _renderHoverPreview(clientX) {
        if (!Number.isFinite(this.video.duration) || this.video.duration <= 0) return;
        // Cache the bar rect to avoid forced layout on every frame.
        // Invalidated by unload(), fullscreen change, and resize observer.
        if (!this._barRect) this._barRect = this.progressBar.getBoundingClientRect();
        const rect = this._barRect;
        const ratio = Math.max(0, Math.min(1, (clientX - rect.left) / rect.width));
        const x = clientX - rect.left;
        const sec = ratio * this.video.duration;
        const timeStr = formatTime(sec);

        const sp = this._sprite;
        const tileH = this._spriteTileH;
        const wrap = this.spritePreview;
        const frame = this.spriteFrame;
        const timeEl = this.spriteTime;
        const state = this._spriteState || 'disabled';

        // No wrapper / sidecar feature disabled → fall through to the
        // native time-only tooltip we've shipped since v1.
        if (!wrap || state === 'disabled') {
            this.hoverTime.textContent = timeStr;
            this.hoverTime.style.left = `${x}px`;
            this.hoverTime.classList.remove('hidden');
            if (wrap) wrap.classList.add('hidden');
            return;
        }

        // Sprite-aware path. Hide the native time pill — the wrapper
        // carries its own time chip below the frame.
        this.hoverTime.classList.add('hidden');
        if (timeEl) timeEl.textContent = timeStr;

        // Tile size: ready uses the real tile_w from sidecar meta;
        // pending uses 160 (or 128 on tiny phones — CSS media query
        // already shrinks the placeholder, but JS clamp uses 160 then
        // re-clamps to viewport for safety).
        const tileW = state === 'ready' && sp ? sp.tile_w || 160 : 160;
        const halfW = tileW / 2;

        // Clamp position to the VIEWPORT, not just the bar — this is
        // what fixes fullscreen + landscape mobile overflow. We compute
        // the cursor position in viewport coordinates, then clamp, then
        // translate back to bar-relative `left:` (the wrapper is
        // positioned relative to the seek-bar wrapper).
        const viewportClientX = clientX;
        const minClient = halfW + 8;
        const maxClient = window.innerWidth - halfW - 8;
        const clampedClient = Math.max(minClient, Math.min(maxClient, viewportClientX));
        const clampedX = clampedClient - rect.left;
        wrap.style.left = `${clampedX}px`;

        // State paint. `ready` swaps in the real sprite frame.
        // `pending` may either show the spinner (no <video> data yet)
        // or paint a live snapshot from the playing video element so
        // the user gets a real frame even before the sidecar finishes.
        if (state === 'ready' && sp && tileH && frame) {
            const interval =
                sp.interval_sec ||
                (Number.isFinite(sp.duration_sec) && sp.frames > 0
                    ? sp.duration_sec / sp.frames
                    : 1);
            // Use actual video.duration (not sp.duration_sec) so the hover
            // index tracks the seekbar's real timeline — ffprobe and the
            // browser sometimes disagree by a fraction of a second.
            const sourceSec = ratio * (this.video.duration || sp.duration_sec);
            const idx = Math.max(
                0,
                Math.min((sp.frames || 1) - 1, Math.round(sourceSec / interval)),
            );
            const col = idx % (sp.cols || 1);
            const row = Math.floor(idx / (sp.cols || 1));
            frame.style.width = `${tileW}px`;
            frame.style.height = `${tileH}px`;
            frame.style.backgroundPosition = `-${col * tileW}px -${row * tileH}px`;
            // Snapshot canvas was only used as the pending fallback —
            // hide it now that the real sprite has arrived.
            if (this.spriteSnapshot) this.spriteSnapshot.classList.add('hidden');
        } else if (state === 'pending') {
            this._paintLiveSnapshot(sec, tileW);
        }
        wrap.classList.remove('hidden');
    }

    /**
     * Paint a live frame snapshot into the sprite tile while the
     * sidecar is still pending. Best-effort: cross-origin / DRM /
     * non-CORS sources will throw on `drawImage`; we catch and leave
     * the spinner visible. Tile uses 16:9 default (160×90 / 128×72 on
     * mobile) — same dimensions as the CSS placeholder.
     */
    _paintLiveSnapshot(_sec, tileW) {
        const cv = this.spriteSnapshot;
        if (!cv || this.video.readyState < 2) return;
        const tileH = Math.round((tileW * 9) / 16);
        cv.width = tileW;
        cv.height = tileH;
        try {
            const ctx = cv.getContext('2d');
            // We can't seek the playing element to `_sec` (would jump
            // playback), so we draw the CURRENT frame as the
            // placeholder — better than a spinner, still honest about
            // "preview not ready". Sidecar arriving will swap us out.
            ctx.drawImage(this.video, 0, 0, tileW, tileH);
            cv.classList.remove('hidden');
            if (this.spritePending) this.spritePending.classList.add('hidden');
        } catch {
            cv.classList.add('hidden');
            if (this.spritePending) this.spritePending.classList.remove('hidden');
        }
    }

    _hideHoverPreview() {
        this.hoverTime.classList.add('hidden');
        if (this.spritePreview) this.spritePreview.classList.add('hidden');
    }

    /**
     * Fetch the per-clip sprite metadata sidecar. Three terminal states:
     *
     *   - `ready`     — sprite + meta exist on disk; render full preview.
     *   - `pending`   — feature enabled but sidecar hasn't generated yet
     *                   (404 / 202). Show the "Generating preview…"
     *                   shimmer and poll on a backoff schedule, plus
     *                   listen for the matching WS `seekbar_done` event
     *                   so a sidecar finish flips the state instantly.
     *   - `disabled`  — feature off, peer row, or no file id. Hide the
     *                   wrapper completely; the native time-only tooltip
     *                   takes over.
     */
    async _fetchSpriteMeta(file) {
        const wrap = this.spritePreview;
        // Cancel any in-flight poll from a previous clip before starting
        // a new one. The Symbol-based `_spriteReq` token already makes
        // late image-load callbacks no-op; clearing the timer kills any
        // pending retry.
        if (this._spritePollTimer) {
            clearTimeout(this._spritePollTimer);
            this._spritePollTimer = null;
        }
        this._spriteFileId = file?.id ? String(file.id) : null;
        this._sprite = null;
        this._spriteTileH = 0;
        this._spriteState = 'disabled';

        if (!wrap) return;
        wrap.classList.add('hidden');
        wrap.dataset.state = 'disabled';

        const id = file?.id;
        if (!id) return;
        // Layer 1 — peer rows skipped (federated sprite proxy is a
        // follow-up). Local rows fetch the sidecar once per clip; the
        // CSS `[data-state="disabled"]` rule keeps the wrapper out of
        // the layout entirely so peer videos just get the time-only
        // tooltip we shipped before sprites existed.
        if (file.peer_id && file.peer_id !== 'self') return;

        // Feature flag — module-scoped cached so repeated opens don't
        // hammer /api/config. Invalidated by WS `seekbar_config_changed`
        // / `config_updated` so a toggle takes effect on next open
        // without a page reload.
        const enabled = await _getSeekbarEnabled();
        if (!enabled) return;

        // Token + state flip into "pending" so the spinner overlay paints
        // while the meta request races with whatever sidecar work is in
        // flight. If meta arrives ready, we'll flip to "ready" below.
        const req = (this._spriteReq = Symbol('sprite-fetch'));
        this._spriteState = 'pending';
        wrap.dataset.state = 'pending';

        // Polling schedule for the 404 / pending branch. Bounded so we
        // don't poll forever for a clip the sidecar can't process at
        // all (missing source file, unsupported codec, etc.). Each
        // attempt is fire-and-forget; the WS listener below can short-
        // circuit if a sidecar finish fires before our next tick.
        const POLL_DELAYS_MS = [4000, 8000, 16000, 32000, 60000];
        let pollIdx = 0;

        const tryFetch = async () => {
            try {
                const r = await fetch(`/api/seekbar/meta/${encodeURIComponent(id)}`, {
                    credentials: 'same-origin',
                });
                if (this._spriteReq !== req) return; // clip switched
                if (r.status === 200) {
                    const meta = await r.json();
                    if (this._spriteReq !== req || !meta) return;
                    this._sprite = meta;
                    // Pre-load the sprite image to learn the real
                    // tile_h, then flip the state to ready. Until then
                    // we stay on "pending" so the spinner keeps
                    // surfacing — avoids the brief "checkered empty
                    // tile" flash that would happen if we flipped early.
                    const img = new Image();
                    img.onload = () => {
                        if (this._spriteReq !== req) return;
                        // Floor to integer — fractional tileH accumulates sub-pixel
                        // errors in backgroundPosition for rows past the first.
                        this._spriteTileH = Math.max(
                            1,
                            Math.floor(
                                meta.tile_h || (meta.rows > 0 ? img.naturalHeight / meta.rows : 0),
                            ),
                        );
                        if (this.spriteFrame) {
                            this.spriteFrame.style.backgroundImage = `url(/api/seekbar/sprite/${encodeURIComponent(id)})`;
                            this.spriteFrame.style.backgroundSize = `${img.naturalWidth}px ${img.naturalHeight}px`;
                        }
                        this._spriteState = 'ready';
                        if (wrap) wrap.dataset.state = 'ready';
                        this._renderFilmstrip();
                    };
                    img.onerror = () => {
                        if (this._spriteReq !== req) return;
                        // Image 404 even though meta was 200 — sidecar
                        // race where the JSON landed before the rename.
                        // Re-poll, the second pass usually succeeds.
                        this._sprite = null;
                        this._scheduleSpritePoll(req, tryFetch, POLL_DELAYS_MS, pollIdx++);
                    };
                    img.src = `/api/seekbar/sprite/${encodeURIComponent(id)}`;
                    return;
                }
                if (r.status === 404 || r.status === 204 || r.status === 202) {
                    // Pending — sidecar hasn't finished yet. Keep the
                    // spinner up and poll on a backoff. The WS listener
                    // in _wireOnce will also nudge tryFetch on a
                    // matching `seekbar_done`.
                    this._scheduleSpritePoll(req, tryFetch, POLL_DELAYS_MS, pollIdx++);
                    return;
                }
                // Other 4xx/5xx — disable so the operator just gets the
                // time-only tooltip. Don't burn battery polling.
                this._spriteState = 'disabled';
                if (wrap) wrap.dataset.state = 'disabled';
            } catch {
                // Network blip → schedule another poll.
                this._scheduleSpritePoll(req, tryFetch, POLL_DELAYS_MS, pollIdx++);
            }
        };
        this._spriteRetry = tryFetch;
        tryFetch();
    }

    /** Schedule the next sprite poll on a clamped backoff. */
    _scheduleSpritePoll(req, fn, delays, idx) {
        if (this._spriteReq !== req) return;
        if (idx >= delays.length) return; // gave up; only WS can revive
        if (this._spritePollTimer) clearTimeout(this._spritePollTimer);
        this._spritePollTimer = setTimeout(() => {
            this._spritePollTimer = null;
            if (this._spriteReq !== req) return;
            fn();
        }, delays[idx]);
    }

    _onTimeUpdate() {
        const v = this.video;
        this.curTime.textContent = formatTime(v.currentTime);
        if (Number.isFinite(v.duration) && v.duration > 0) {
            const pct = Math.max(0, Math.min(100, (v.currentTime / v.duration) * 100));
            this.progressFill.style.width = `${pct}%`;
            this.progressDot.style.left = `${pct}%`;
            this._updateFilmstripHighlight();
            // Save throttled progress; clear once we're past 95%.
            if (this._storageKey) {
                if (isFinished(v.currentTime, v.duration)) {
                    localStorage.removeItem(this._storageKey);
                } else {
                    const now = Date.now();
                    if (now - this._lastSavedAt >= 2000) {
                        this._lastSavedAt = now;
                        try {
                            localStorage.setItem(this._storageKey, String(v.currentTime));
                        } catch {}
                    }
                }
            }
        }
    }

    _renderBuffered() {
        const v = this.video;
        if (!this.bufferedLayer || !Number.isFinite(v.duration) || v.duration <= 0) return;
        let html = '';
        for (let i = 0; i < v.buffered.length; i++) {
            const start = (v.buffered.start(i) / v.duration) * 100;
            const end = (v.buffered.end(i) / v.duration) * 100;
            html += `<div class="buf" style="left:${start}%;width:${end - start}%"></div>`;
        }
        this.bufferedLayer.innerHTML = html;
        this._renderChapters();
    }

    /**
     * Render chapter ticks across the seekbar. We don't have real
     * chapter metadata yet (no MP4 chapter parsing), so for clips
     * ≥ 5 min we draw evenly-spaced subtle ticks at 10 % intervals
     * to give the operator a sense of where they're scrubbing. When
     * proper chapter parsing lands later, swap `marks` for the real
     * timestamps.
     */
    _renderChapters() {
        const layer = this.chapterLayer;
        const v = this.video;
        if (!layer || !Number.isFinite(v.duration) || v.duration <= 0) return;
        // Skip clips under 5 min — ticks add noise on shorts. Cache by
        // duration so we don't re-render on every progress event.
        const dur = Math.floor(v.duration);
        if (dur < 300) {
            if (this._chaptersDur !== 0) {
                layer.innerHTML = '';
                this._chaptersDur = 0;
            }
            return;
        }
        if (this._chaptersDur === dur) return;
        this._chaptersDur = dur;
        // 10 evenly-spaced ticks; skip 0% (overlaps the dot at start).
        let html = '';
        for (let i = 1; i < 10; i++) {
            html += `<div class="chapter-tick" style="left:${i * 10}%"></div>`;
        }
        layer.innerHTML = html;
    }

    _refreshPlayIcons() {
        const playing = !this.video.paused && !this.video.ended;
        this.playBtn.innerHTML = playing
            ? '<i class="ri-pause-fill text-2xl"></i>'
            : '<i class="ri-play-fill text-2xl"></i>';
        this.playBtn.setAttribute(
            'aria-label',
            playing ? i18nT('viewer.video.pause', 'Pause') : i18nT('viewer.video.play', 'Play'),
        );
        if (playing) this.centerPlay.classList.add('hidden');
        else this.centerPlay.classList.remove('hidden');
    }

    _refreshVolumeUi() {
        const v = this.video.muted ? 0 : this.video.volume;
        // Avoid stomping the slider while the user is dragging it.
        if (document.activeElement !== this.volume) {
            this.volume.value = String(v);
        }
        let icon;
        if (this.video.muted || this.video.volume === 0) icon = 'ri-volume-mute-line';
        else if (this.video.volume < 0.5) icon = 'ri-volume-down-line';
        else icon = 'ri-volume-up-line';
        this.muteBtn.innerHTML = `<i class="${icon} text-lg"></i>`;
    }

    _setVolume(v) {
        this.video.volume = Math.max(0, Math.min(1, v));
        if (this.video.volume > 0 && this.video.muted) this.video.muted = false;
        if (this.video.volume === 0 && !this.video.muted) this.video.muted = true;
    }

    _setSpeed(rate) {
        this.video.playbackRate = rate;
        try {
            localStorage.setItem(SPEED_LS_KEY, String(rate));
        } catch {}
        // _refreshSpeedUi() runs from the ratechange handler.
    }

    _refreshSpeedUi() {
        const rate = this.video.playbackRate || 1;
        this.speedBtn.textContent = rate === 1 ? '1x' : `${rate}x`;
        this.speedOpts.forEach((opt) => {
            const r = parseFloat(opt.dataset.speed);
            const active = r === rate;
            opt.classList.toggle('text-tg-blue', active);
            const check = opt.querySelector('i.ri-check-line');
            if (active && !check) {
                opt.insertAdjacentHTML('beforeend', '<i class="ri-check-line"></i>');
            } else if (!active && check) {
                check.remove();
            }
        });
    }

    _refreshFsIcon() {
        if (!this.fsBtn) return;
        const inFs = !!document.fullscreenElement || !!this.video?.webkitDisplayingFullscreen;
        this.fsBtn.innerHTML = inFs
            ? '<i class="ri-fullscreen-exit-line text-lg"></i>'
            : '<i class="ri-fullscreen-line text-lg"></i>';
    }

    // ---- visibility / spinner / error --------------------------------------

    _controlsVisible() {
        return (
            this.controls.style.opacity !== '0' && !this.controls.classList.contains('opacity-0')
        );
    }

    _showControls(force = false) {
        this.controls.style.opacity = '1';
        this.container.classList.add('has-controls'); // captions make room
        this.container.style.cursor = '';
        if (!force && SUPPORTS_HOVER && !this.video.paused) {
            this._scheduleHide();
        }
    }

    _scheduleHide(delay) {
        // Honour the user's "Hide controls after" setting on the
        // implicit-default code path; explicit callers (e.g. _scheduleHide(800)
        // for a fast post-seek hide) keep their literal value.
        if (delay === undefined) {
            const cfg = parseInt(localStorage.getItem('viewer-hide-delay'), 10);
            delay = Number.isFinite(cfg) && cfg > 0 ? cfg * 1000 : HOVER_TIMEOUT_MS;
        }
        return this.__scheduleHide(delay);
    }

    __scheduleHide(delay = HOVER_TIMEOUT_MS) {
        if (!SUPPORTS_HOVER) return; // touch devices: keep visible
        if (this.video.paused) return; // paused: keep visible
        if (this._hideTimer) clearTimeout(this._hideTimer);
        this._hideTimer = setTimeout(() => {
            if (this.video.paused) return;
            // Don't hide while the speed menu is open.
            if (!this.speedMenu.classList.contains('hidden')) return;
            this.controls.style.opacity = '0';
            this.container.classList.remove('has-controls');
            this.container.style.cursor = 'none';
        }, delay);
    }

    _flashSeekOverlay(isBack, step) {
        const show = isBack ? this.seekBackOverlay : this.seekFwdOverlay;
        const hide = isBack ? this.seekFwdOverlay : this.seekBackOverlay;
        const label = isBack ? this.seekBackLabel : this.seekFwdLabel;
        if (!show) return;
        if (hide) hide.style.opacity = '0';
        label.textContent = `${step}s`;
        show.style.opacity = '1';
        clearTimeout(this._seekOverlayTimer);
        this._seekOverlayTimer = setTimeout(() => {
            show.style.opacity = '0';
        }, 600);
    }

    _showSpinner(on) {
        this.spinner.classList.toggle('hidden', !on);
    }

    _markWaiting() {
        this._waiting = true;
        clearTimeout(this._spinnerTimer);
        if (this.video.paused && this.video.readyState >= 2) return;
        if (this.video.readyState < 2) {
            // Nothing to show yet (cold start / seek far outside the buffer).
            this._showSpinner(true);
            return;
        }
        this._spinnerTimer = setTimeout(() => {
            if (this._waiting && !this.video.paused) this._showSpinner(true);
        }, 200);
    }

    _clearWaiting() {
        this._waiting = false;
        clearTimeout(this._spinnerTimer);
        this._showSpinner(false);
    }

    _showError() {
        const err = this.video.error;
        // Mobile Safari (and occasionally Chrome on Android) fires a
        // spurious MEDIA_ERR_SRC_NOT_SUPPORTED right after the first
        // `src=` assignment, even when the URL serves a perfectly valid
        // MP4. The user-visible symptom is "Error 4: playback failed →
        // tap Retry → plays fine," because the retry button does
        // exactly the same thing the auto-retry below does: re-assign
        // the same URL and re-call load(). Silently retry once before
        // surfacing the overlay so the user never sees the flash.
        //
        // We bound retries (1 per clip) to avoid masking a genuine
        // unsupported-codec failure that would otherwise loop forever.
        const code = err?.code;
        const MEDIA_ERR_SRC_NOT_SUPPORTED = 4;
        if (
            code === MEDIA_ERR_SRC_NOT_SUPPORTED &&
            this._currentUrl &&
            (this._errorRetries || 0) < 1
        ) {
            this._errorRetries = (this._errorRetries || 0) + 1;
            try {
                this.video.src = this._currentUrl;
            } catch {}
            try {
                this.video.load();
            } catch {}
            return;
        }
        const msg = err
            ? `Error ${err.code}: ${err.message || 'playback failed'}`
            : 'Playback failed';
        // 3: it broke while decoding, 4: not a format this browser knows.
        if ((code === 3 || code === MEDIA_ERR_SRC_NOT_SUPPORTED) && this._askForCopy(msg)) return;
        this._errorText(msg);
    }

    _errorText(msg) {
        this.errorMsg.textContent = msg;
        this.errorOverlay.classList.remove('hidden');
        this.errorOverlay.classList.add('flex');
        this._waiting = false;
        clearTimeout(this._spinnerTimer);
        this._showSpinner(false);
    }

    /**
     * Have the server make a copy this browser can show, and go on in it.
     * `error` is what went wrong; without one the sound plays meanwhile.
     * Returns false when there is no use in asking.
     */
    _askForCopy(error = '') {
        const file = this._file;
        if (!canHaveCopy(file)) return false;
        if (this._copyAsked) return !!this._copyTurn;
        if (this._currentUrl === knownCopy(file)) {
            forgetCopy(file); // made room for another one since
            this._currentUrl = getMediaUrl(file);
        }
        this._copyAsked = file;
        const v = this.video;
        const play = !v.paused;
        const at = v.currentTime || 0;
        const mine = Symbol('copy');
        this._copyTurn = mine;
        const stale = () => this._copyTurn !== mine || this._file !== file;
        getCopy(file, {
            stale,
            onWork: ({ percent, ahead }) => {
                v.pause();
                this._clearWaiting();
                this._showCopy(percent, ahead);
            },
        }).then((got) => {
            if (!got || stale()) return;
            this._hideCopy();
            if (got.url) {
                this._hideError();
                this._currentUrl = got.url;
                this._resumePlayed = at > 0;
                if (at > 0) v.addEventListener('loadedmetadata', () => (v.currentTime = at), { once: true });
                v.src = got.url;
                v.load();
                if (play) v.play().catch(() => {});
                return;
            }
            const why = {
                no_ffmpeg: i18nT('viewer.copy.no_ffmpeg', 'This browser cannot play this video. The server could make a copy that it can, but FFmpeg is not installed there.'),
                no_room: i18nT('viewer.copy.no_room', 'This browser cannot play this video, and the disk has no room for a copy that it can.'),
            }[got.reason];
            if (why || error) this._errorText(why || `${i18nT('viewer.copy.none', 'This browser cannot play this video. Download it to open it in another app.')} (${error})`);
        });
        return true;
    }

    _showCopy(percent, ahead) {
        const box = this.copyOverlay;
        box.querySelector('[data-copy-state]').textContent = ahead
            ? i18nTf('viewer.copy.waiting', { n: ahead }, `Waiting for ${ahead} other`)
            : `${percent}%`;
        box.querySelector('[data-copy-bar]').style.width = `${ahead ? 0 : percent}%`;
        box.classList.remove('hidden');
    }

    _hideCopy() {
        this._copyTurn = null;
        this.copyOverlay?.classList.add('hidden');
    }

    _hideError() {
        this.errorOverlay.classList.add('hidden');
        this.errorOverlay.classList.remove('flex');
    }

    /**
     * Build the horizontal filmstrip from the loaded sprite sheet.
     * Called once per clip when the sprite image load succeeds.
     * Each cell is a background-position crop of the same sprite URL.
     */
    _renderFilmstrip() {
        const track = this.filmstripTrack;
        const wrap = this.filmstrip;
        const sp = this._sprite;
        if (!track || !wrap || !sp || this._spriteState !== 'ready') return;
        const id = this._spriteFileId;
        if (!id) return;
        const frames = sp.frames || 0;
        if (frames < 2) return;
        const tileW = sp.tile_w || 160;
        // tileH: integer pixels per tile row — floor avoids sub-pixel bleed
        // between rows when backgroundPosition accumulates fractional offsets.
        const tileH = Math.max(1, Math.floor(this._spriteTileH || sp.tile_h || 90));
        const cols = sp.cols || 1;
        const interval =
            sp.interval_sec ||
            (Number.isFinite(sp.duration_sec) && sp.frames > 0 ? sp.duration_sec / sp.frames : 1);
        const spriteUrl = `/api/seekbar/sprite/${encodeURIComponent(id)}`;

        const tileAR = tileW / Math.max(1, tileH);
        const vw = window.innerWidth;
        const isMobile = vw <= 640;
        const rows = Math.max(1, Math.ceil(frames / cols));

        // Reveal wrap BEFORE measuring so clientWidth is real.
        wrap.classList.remove('hidden');

        // Available width for the track (viewport minus arrows + padding).
        const arrowsW =
            (this.filmstripPrev?.offsetWidth ?? 26) + (this.filmstripNext?.offsetWidth ?? 26);
        const GAP = isMobile ? 1 : 2;
        const PAD = isMobile ? 4 : 8;
        const availW = Math.max(200, vw - arrowsW - PAD);

        // Thumb width: fill available space. If too many frames, cap width
        // and let the strip scroll. Min width ensures touch targets are usable.
        const minThumbW = isMobile ? 40 : 48;
        const maxThumbW = isMobile ? 80 : 120;
        const idealW = Math.round((availW - GAP * Math.max(0, frames - 1)) / frames);
        const thumbW = Math.max(minThumbW, Math.min(maxThumbW, idealW));

        // Thumb height: derived from actual tile aspect ratio to preserve
        // video proportions. Portrait (9:16) gets tall thumbs, landscape
        // (16:9) gets shorter ones — no blind cropping.
        const thumbH = Math.max(
            isMobile ? 44 : 56,
            Math.min(isMobile ? 90 : 110, Math.round(thumbW / Math.max(0.3, tileAR))),
        );

        // Track width: either fills viewport or overflows for scroll.
        const trackW = Math.max(availW, frames * thumbW + GAP * (frames - 1));

        // Object-fit: cover semantics for the sprite.
        // Scale so one sprite tile exactly fills thumbW; the tile will then be
        // renderedTileH pixels tall — possibly taller than thumbH, in which case
        // the excess is cropped symmetrically top and bottom (center crop).
        const coverScale = thumbW / Math.max(1, tileW);
        const renderedTileH = Math.round(tileH * coverScale);
        const vCrop = Math.max(0, Math.round((renderedTileH - thumbH) / 2));
        const bgW = Math.round(thumbW * cols);
        const bgH = Math.round(renderedTileH * rows);

        track.style.justifyContent = '';
        track.style.removeProperty('--filmstrip-thumb-natural-w');

        if (!this._filmstripTimeFloat) {
            this._filmstripTimeFloat = document.getElementById('filmstrip-time-float');
        }

        // Show timestamp chips at regular intervals when thumbs are wide enough.
        // Always label first + last; fill interior every ~10% of total frames.
        const showLabels = thumbW >= 48;
        const labelStep = showLabels ? Math.max(1, Math.round(frames / 10)) : frames + 1;

        let html = '';
        for (let i = 0; i < frames; i++) {
            const col = i % cols;
            const row = Math.floor(i / cols);
            const bpX = -Math.round(col * thumbW);
            const bpY = -(Math.round(row * renderedTileH) + vCrop);
            const sec = i * interval;
            const timeStr = formatTime(sec);
            const isLabelled = showLabels && (i === 0 || i === frames - 1 || i % labelStep === 0);
            html +=
                `<div class="filmstrip-thumb${isLabelled ? ' has-label' : ''}" style="width:${thumbW}px;height:${thumbH}px" data-idx="${i}" data-sec="${sec.toFixed(2)}" role="option" aria-label="${timeStr}">` +
                `<div class="filmstrip-thumb-inner" style="background-image:url(${spriteUrl});background-size:${bgW}px ${bgH}px;background-position:${bpX}px ${bpY}px"></div>` +
                `<span class="filmstrip-thumb-time">${timeStr}</span>` +
                `</div>`;
        }
        track.innerHTML = html;
        // wrap already revealed above

        // Click-to-seek (event delegation).
        track.onclick = (e) => {
            const thumb = e.target.closest?.('.filmstrip-thumb');
            if (!thumb) return;
            const sec = parseFloat(thumb.dataset.sec);
            if (!Number.isFinite(sec)) return;
            if (Number.isFinite(this.video.duration) && this.video.duration > 0) {
                this.video.currentTime = Math.min(sec, this.video.duration);
            }
            // Force-highlight the clicked thumb immediately — avoids the
            // off-by-one where Math.floor(sec/interval) rounds down to the
            // previous thumbnail when sec is stored with toFixed(2) precision.
            const clickedIdx = parseInt(thumb.dataset.idx, 10);
            if (Number.isInteger(clickedIdx)) {
                const thumbs = track.children;
                for (let i = 0; i < thumbs.length; i++) {
                    thumbs[i].classList.toggle('current', i === clickedIdx);
                }
                this._filmstripLastIdx = clickedIdx;
            }
        };

        // Scroll-arrow buttons.
        if (this.filmstripPrev) {
            this.filmstripPrev.onclick = () =>
                track.scrollBy({ left: -Math.round(track.clientWidth * 0.8), behavior: 'smooth' });
        }
        if (this.filmstripNext) {
            this.filmstripNext.onclick = () =>
                track.scrollBy({ left: Math.round(track.clientWidth * 0.8), behavior: 'smooth' });
        }

        this._filmstripLastIdx = -1;
        this._updateFilmstripHighlight();
        // Scroll filmstrip to current playback position on first render so
        // the user lands on the right chapter marker, not always frame 0.
        if (Number.isFinite(this.video.currentTime) && this.video.currentTime > 0) {
            const sp = this._sprite;
            const ivl = sp.interval_sec || (sp.duration_sec > 0 ? sp.duration_sec / frames : 1);
            const startIdx = Math.max(
                0,
                Math.min(frames - 1, Math.round(this.video.currentTime / ivl)),
            );
            const startThumb = track.children[startIdx];
            if (startThumb) {
                requestAnimationFrame(() => {
                    startThumb.scrollIntoView({
                        inline: 'center',
                        block: 'nearest',
                        behavior: 'smooth',
                    });
                });
            }
        }
    }

    /** Highlight the filmstrip cell that matches the current playback position. */
    _updateFilmstripHighlight() {
        if (!this.filmstripTrack || !this._sprite || this._spriteState !== 'ready') return;
        if (this.filmstrip?.classList.contains('hidden')) return;
        const sp = this._sprite;
        const v = this.video;
        if (!Number.isFinite(v.duration) || v.duration <= 0) return;
        const interval =
            sp.interval_sec ||
            (Number.isFinite(sp.duration_sec) && sp.frames > 0 ? sp.duration_sec / sp.frames : 1);
        const idx = Math.max(
            0,
            Math.min((sp.frames || 1) - 1, Math.round(v.currentTime / interval)),
        );
        if (idx === this._filmstripLastIdx) return;
        this._filmstripLastIdx = idx;
        const thumbs = this.filmstripTrack.children;
        for (let i = 0; i < thumbs.length; i++) {
            thumbs[i].classList.toggle('current', i === idx);
        }
        // Scroll current thumb into view within the track (no page scroll).
        const current = thumbs[idx];
        if (current) {
            const tLeft = this.filmstripTrack.scrollLeft;
            const tW = this.filmstripTrack.clientWidth;
            const cLeft = current.offsetLeft;
            const cW = current.offsetWidth;
            if (cLeft < tLeft + 30 || cLeft + cW > tLeft + tW - 30) {
                this.filmstripTrack.scrollTo({
                    left: Math.max(0, cLeft - tW / 2 + cW / 2),
                    behavior: 'smooth',
                });
            }
        }

        // Update floating time label above current thumb.
        // The float is absolutely positioned inside #video-filmstrip, so we
        // measure `left` relative to the filmstrip container element.
        const float = this._filmstripTimeFloat;
        if (float && current && this.filmstrip) {
            float.textContent = formatTime(idx * interval);
            const stripRect = this.filmstrip.getBoundingClientRect();
            const thumbRect = current.getBoundingClientRect();
            const centerX = thumbRect.left - stripRect.left + thumbRect.width / 2;
            float.style.left = `${centerX}px`;
            float.classList.add('visible');
        } else if (float) {
            float.classList.remove('visible');
        }
    }
}

// ============================================================================
// Close + boot-time wiring
// ============================================================================

export function closeMediaViewer() {
    if (actionMenuOwner()?.id === 'modal-telegram') closeTileMenu();
    const modal = document.getElementById('media-modal');
    // If the user is closing while a video is mid-playback, hand off to
    // the mini-player BEFORE we tear the modal video down so playback
    // continues seamlessly. Opt-in: only shrinks when the user has set
    // `viewer-shrink-on-close=1` (Settings → Video Player), so the
    // existing close-stops-everything behaviour stays the default.
    const big = document.getElementById('modal-video');
    const isVideoLive = big && !big.paused && (big.currentSrc || big.src);
    if (
        isVideoLive &&
        localStorage.getItem('viewer-shrink-on-close') === '1' &&
        typeof window.tgdlShrinkToMini === 'function'
    ) {
        try {
            window.tgdlShrinkToMini();
        } catch {}
    }
    _stopSlideshow();
    closeTranscript();
    modal.classList.add('hidden');
    document.body.style.overflow = '';
    if (_viewerOverlay != null) {
        const token = _viewerOverlay;
        _viewerOverlay = null;
        popOverlay(token);
    }
    resetZoom();
    if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
    if (videoPlayer) videoPlayer.unload();
    const image = document.getElementById('modal-image');
    if (image) image.removeAttribute('src');
    // Stop / blank every other preview container so an audio clip or
    // PDF iframe doesn't keep loading in the background after close.
    _resetAllPreviewContainers();
    // Drop review-mode wiring so the next normal open doesn't render
    // the action toolbar by mistake.
    _reviewActions = null;
    _reviewMetaRender = null;
    const onClose = _inListMode() ? _listOnClose : null;
    _listFiles = null;
    _listOnEdge = null;
    _listOnClose = null;
    onClose?.();
    document.getElementById('viewer-review-bar')?.classList.add('hidden');
    document.getElementById('viewer-review-actions')?.classList.add('hidden');
    document.getElementById('viewer-review-meta')?.classList.add('hidden');
}

// "Show in conversation" (#143): opens the archived message this file came
// from. Only local files that know their message id; admin only, like the
// conversation page itself. Per-chat gallery rows carry no groupId (the
// open chat is the group); cross-chat rows do.
function _syncConversationButton(file) {
    let btn = document.getElementById('modal-conversation');
    if (!btn) {
        const pin = document.getElementById('modal-pin');
        if (!pin?.parentElement) return;
        const label = i18nT('viewer.show_in_conversation', 'Show in conversation');
        btn = document.createElement('button');
        btn.id = 'modal-conversation';
        btn.type = 'button';
        btn.dataset.adminOnly = '';
        btn.className =
            'hidden min-w-[44px] min-h-[40px] justify-center px-2.5 sm:px-4 py-1.5 sm:py-2 bg-tg-panel hover:bg-tg-hover rounded-lg text-xs sm:text-sm text-tg-text items-center font-medium transition';
        btn.title = label;
        btn.setAttribute('aria-label', label);
        btn.dataset.i18nTitle = 'viewer.show_in_conversation';
        btn.dataset.i18nAriaLabel = 'viewer.show_in_conversation';
        btn.innerHTML = `<i class="ri-chat-quote-line sm:mr-1.5" aria-hidden="true"></i><span class="hidden sm:inline" data-i18n="viewer.show_in_conversation"></span>`;
        btn.querySelector('span').textContent = label;
        btn.addEventListener('click', () => {
            const { gid, mid } = btn.dataset;
            if (!gid || !mid) return;
            closeMediaViewer();
            navigate(`#/messages/${encodeURIComponent(gid)}?msg=${encodeURIComponent(mid)}`);
        });
        pin.parentElement.insertBefore(btn, pin);
    }
    const mid = Number(file?.messageId) || 0;
    const gid = mid ? String(file.groupId || file.group_id || state.currentGroupId || '') : '';
    const show = !!(mid && gid && !isPeerRow(file) && state.role === 'admin');
    // A catalog row with no real message id (#144): shown disabled with
    // the reason instead of vanishing, so the operator knows why.
    const unlinked = !show && file?.messageLink === 'unlinked' && !isPeerRow(file) && state.role === 'admin';
    const visible = show || unlinked;
    btn.classList.toggle('hidden', !visible);
    btn.classList.toggle('flex', visible);
    btn.disabled = unlinked;
    btn.classList.toggle('opacity-50', unlinked);
    btn.classList.toggle('cursor-not-allowed', unlinked);
    const label = unlinked
        ? i18nT('viewer.not_linked', 'Not linked to a Telegram message')
        : i18nT('viewer.show_in_conversation', 'Show in conversation');
    btn.title = label;
    btn.setAttribute('aria-label', label);
    btn.dataset.i18nTitle = btn.dataset.i18nAriaLabel = unlinked ? 'viewer.not_linked' : 'viewer.show_in_conversation';
    btn.dataset.gid = show ? gid : '';
    btn.dataset.mid = show ? String(mid) : '';
}

// Telegram actions (#147): open / copy the original message's link,
// download / redownload it from Telegram, verify the local file. One
// button opening the shared action menu keeps the bar short on phones.
function _syncTelegramButton(file) {
    let btn = document.getElementById('modal-telegram');
    if (!btn) {
        const pin = document.getElementById('modal-pin');
        if (!pin?.parentElement) return;
        const label = i18nT('media_actions.menu', 'Telegram actions');
        btn = document.createElement('button');
        btn.id = 'modal-telegram';
        btn.type = 'button';
        btn.dataset.actionMenu = '';
        btn.setAttribute('aria-haspopup', 'menu');
        btn.setAttribute('aria-expanded', 'false');
        btn.className =
            'hidden min-w-[44px] min-h-[40px] justify-center px-2.5 sm:px-4 py-1.5 sm:py-2 bg-tg-panel hover:bg-tg-hover rounded-lg text-xs sm:text-sm text-tg-text items-center font-medium transition';
        btn.title = label;
        btn.setAttribute('aria-label', label);
        btn.innerHTML = `<i class="ri-telegram-line sm:mr-1.5" aria-hidden="true"></i><span class="hidden sm:inline">Telegram</span>`;
        btn.addEventListener('click', (ev) => {
            ev.stopPropagation();
            if (actionMenuOwner() === btn) return void closeTileMenu();
            const current = state.files[state.currentFileIndex];
            const items = telegramMenuItems(telegramTarget(current));
            openActionMenu(items, { anchor: btn, label: current?.name || '' });
        });
        pin.parentElement.insertBefore(btn, pin);
    }
    const visible = telegramMenuItems(telegramTarget(file)).length > 0;
    syncLikeButton(file, btn);
    btn.classList.toggle('hidden', !visible);
    btn.classList.toggle('flex', visible);
}

// "More like this", next to the Telegram button.
function syncLikeButton(file, beside) {
    let btn = document.getElementById('viewer-like');
    if (!btn) {
        const label = i18nT('psearch.like', 'More like this');
        btn = document.createElement('button');
        btn.id = 'viewer-like';
        btn.type = 'button';
        btn.className = beside.className;
        btn.title = label;
        btn.setAttribute('aria-label', label);
        btn.innerHTML = '<i class="ri-search-eye-line" aria-hidden="true"></i>';
        btn.addEventListener('click', () => {
            const { id } = state.files[state.currentFileIndex];
            closeMediaViewer();
            findLike(id);
        });
        beside.before(btn);
    }
    const visible = canFindLike(file);
    btn.classList.toggle('hidden', !visible);
    btn.classList.toggle('flex', visible);
}

// Pin / unpin from the viewer's action bar — same endpoint + tile update
// as the gallery tile's pin chip. Hidden for rows without a local id
// (federated peer rows, synthetic queue files) and, via data-admin-only,
// for guests.
function _syncPinButton(file) {
    const btn = document.getElementById('modal-pin');
    if (!btn) return;
    const canPin = file && file.id != null && !isPeerRow(file) && state.role === 'admin';
    btn.classList.toggle('hidden', !canPin);
    btn.classList.toggle('flex', !!canPin);
    if (!canPin) return;
    const pinned = !!file.pinned;
    const label = pinned ? i18nT('favorites.unpin', 'Unpin') : i18nT('favorites.pin', 'Pin');
    btn.setAttribute('aria-pressed', pinned ? 'true' : 'false');
    btn.title = label;
    btn.classList.toggle('text-yellow-300', pinned);
    const icon = btn.querySelector('i');
    if (icon) {
        icon.classList.toggle('ri-pushpin-2-fill', pinned);
        icon.classList.toggle('ri-pushpin-2-line', !pinned);
    }
    const text = btn.querySelector('span');
    if (text) text.textContent = label;
}

async function _togglePinCurrent() {
    const file = state.files[state.currentFileIndex];
    if (!file || file.id == null || isPeerRow(file)) return;
    const btn = document.getElementById('modal-pin');
    if (btn?.dataset.busy === '1') return;
    if (btn) btn.dataset.busy = '1';
    const next = !file.pinned;
    try {
        await api.post(`/api/downloads/${encodeURIComponent(file.id)}/pin`, { pinned: next });
        file.pinned = next;
        _syncPinButton(file);
        // Keep the gallery tile (if rendered) in step.
        const tile = document.querySelector(
            `#media-grid .media-item[data-id="${CSS.escape(String(file.id))}"]`,
        );
        if (tile) {
            tile.classList.toggle('is-pinned', next);
            const ico = tile.querySelector('[data-tile-pin] i');
            if (ico) {
                ico.classList.toggle('ri-pushpin-2-fill', next);
                ico.classList.toggle('ri-pushpin-2-line', !next);
            }
        }
        showToast(
            next ? i18nT('favorites.pinned', 'Pinned') : i18nT('favorites.unpinned', 'Unpinned'),
            'success',
        );
    } catch (e) {
        showToast(e?.message || 'Pin failed', 'error');
    } finally {
        if (btn) delete btn.dataset.busy;
    }
}

export function setupViewerEvents() {
    document.getElementById('modal-close')?.addEventListener('click', closeMediaViewer);
    document.getElementById('modal-pin')?.addEventListener('click', _togglePinCurrent);
    document.getElementById('modal-prev')?.addEventListener('click', () => navigateMedia(-1));
    document.getElementById('modal-next')?.addEventListener('click', () => navigateMedia(1));

    // Share button — opens the share-link sheet for the current file.
    // Lazy-import keeps the module out of the cold-load path; it only
    // gets fetched the first time an admin opens this sheet.
    document.getElementById('modal-share')?.addEventListener('click', async () => {
        const file = state.files[state.currentFileIndex];
        if (!file?.id) {
            showToast(i18nT('share.error.no_id', 'No file selected'), 'error');
            return;
        }
        try {
            const m = await import('./share.js');
            await m.openShareSheet({ downloadId: file.id, name: file.name });
        } catch (e) {
            console.error('share sheet load:', e);
            showToast(i18nT('share.error.load', 'Could not open Share — try again'), 'error');
        }
    });

    // Modal-level fullscreen button (top-right). Picks the smallest
    // active container so we don't drag the full modal chrome (counter
    // pill, prev/next buttons) into the fullscreen surface unless we
    // have to. Walks the same container ids as the dispatcher; first
    // visible wins, falls back to the whole modal.
    document.getElementById('modal-fullscreen-btn')?.addEventListener('click', async () => {
        try {
            if (document.fullscreenElement) {
                await document.exitFullscreen();
                return;
            }
            const vid = document.getElementById('modal-video');
            if (vid?.webkitDisplayingFullscreen) {
                vid.webkitExitFullscreen();
                return;
            }
            const candidates = [
                'video-container',
                'image-container',
                'pdf-container',
                'text-container',
                'code-container',
                'markdown-container',
                'archive-container',
                'audio-container',
                'office-container',
                'fallback-container',
            ];
            let target = null;
            for (const id of candidates) {
                const el = document.getElementById(id);
                if (el && !el.classList.contains('hidden')) {
                    target = el;
                    break;
                }
            }
            if (!target) target = document.getElementById('media-modal');
            if (target?.requestFullscreen) {
                await target.requestFullscreen();
            } else if (vid?.webkitEnterFullscreen) {
                vid.webkitEnterFullscreen();
            }
        } catch (e) {
            const vid = document.getElementById('modal-video');
            if (vid?.webkitEnterFullscreen) {
                try {
                    vid.webkitEnterFullscreen();
                    return;
                } catch {}
            }
            showToast(
                i18nTf(
                    'viewer.video.fullscreen_failed',
                    { msg: e.message },
                    `Fullscreen unavailable: ${e.message}`,
                ),
                'error',
            );
        }
    });

    // Click outside the speed menu closes it. Wired ONCE here so it doesn't
    // accumulate per video open.
    document.addEventListener('pointerdown', (ev) => {
        const menu = document.getElementById('video-speed-menu');
        const trigger = document.getElementById('video-settings-btn');
        if (!menu || menu.classList.contains('hidden')) return;
        if (menu.contains(ev.target) || trigger?.contains(ev.target)) return;
        menu.classList.add('hidden');
    });

    // Wrap-toggle for the text + code preview panes. State is shared per
    // session (localStorage) so the operator's wrap preference survives
    // navigation between files in the same modal session.
    const wrapKey = 'viewer-text-wrap';
    function _applyWrapPref() {
        const wrap = localStorage.getItem(wrapKey) === '1';
        for (const id of ['text-block', 'code-block']) {
            const el = document.getElementById(id);
            if (!el) continue;
            // Toggle the wrap modifier class on the <pre> ancestor so
            // both the plain-text <pre> and the highlight.js code <pre>
            // (which wraps the <code> in #code-block) flip together.
            const target = el.tagName === 'PRE' ? el : el.parentElement;
            if (target) target.classList.toggle('wrap', wrap);
        }
    }
    _applyWrapPref();
    for (const id of ['text-wrap-toggle', 'code-wrap-toggle']) {
        const btn = document.getElementById(id);
        if (!btn) continue;
        btn.addEventListener('click', () => {
            const cur = localStorage.getItem(wrapKey) === '1';
            localStorage.setItem(wrapKey, cur ? '0' : '1');
            _applyWrapPref();
        });
    }

    // Keyboard shortcuts. Only fire when the modal is open AND focus isn't
    // inside an input / textarea / contenteditable. Esc / arrow nav stay
    // global; everything video-specific is delegated to the player.
    document.addEventListener('keydown', (e) => {
        if (document.getElementById('media-modal').classList.contains('hidden')) return;
        const tag = (e.target?.tagName || '').toLowerCase();
        if (
            tag === 'input' ||
            tag === 'textarea' ||
            tag === 'select' ||
            e.target?.isContentEditable
        )
            return;

        if (e.key === 'Escape') {
            closeMediaViewer();
            return;
        }
        // Don't gobble arrow-keys for nav while a video is loaded — those
        // shortcuts mean "seek" inside the player. Use the modal nav only
        // for image (and other) media.
        const videoActive = !document
            .getElementById('video-container')
            .classList.contains('hidden');
        if (!videoActive) {
            if (e.key === 'ArrowLeft') {
                navigateMedia(-1);
                return;
            }
            if (e.key === 'ArrowRight') {
                navigateMedia(1);
                return;
            }
        }

        // Review-mode action shortcuts — match by single-letter key
        // (case-insensitive) so j/k/w/d feel native. Skip when modifiers
        // are held so Cmd/Ctrl combos still bubble to the browser.
        if (
            _reviewActions?.length &&
            !e.metaKey &&
            !e.ctrlKey &&
            !e.altKey &&
            e.key &&
            e.key.length === 1
        ) {
            const want = e.key.toLowerCase();
            const action = _reviewActions.find(
                (a) => typeof a.key === 'string' && a.key.toLowerCase() === want,
            );
            if (action) {
                e.preventDefault();
                _runReviewAction(action);
                return;
            }
        }

        if (videoActive && videoPlayer) {
            if (videoPlayer.handleKey(e)) {
                e.preventDefault();
                return;
            }
        }
    });

    // Touch / pen gestures: swipe left/right = prev/next, drag down on the
    // empty area below the controls = dismiss (Telegram-style).
    const swipeArea = document.getElementById('modal-swipe');
    if (swipeArea) {
        attachSwipe(swipeArea, {
            shouldIgnore: _viewerGestureBlocked,
            onSwipe: (dir) => {
                // Swiping while dragging the seek bar would jump clips. The
                // controls' pointerdown already stops bubbling, so this is
                // belt-and-braces: the pointer-up fires on the controls
                // and never reaches the swipe handler in the first place.
                navigateMedia(dir === 'left' ? 1 : -1);
            },
            threshold: 60,
        });
        attachDragDismiss(swipeArea, {
            shouldIgnore: _viewerGestureBlocked,
            onDismiss: closeMediaViewer,
            threshold: 100,
        });
    }
}

// ---- Continuous Player ------------------------------------------------
// Photo slideshow timer + smooth crossfade transitions.
// Toggle: Settings > Video Player > Auto-advance (same key: 'viewer-auto-advance')
// Photo interval: 'viewer-slideshow-sec' (default 5)

let _slideshowTimer = null;
const SLIDESHOW_DEFAULT_SEC = 5;

function _slideshowSec() {
    const v = parseInt(localStorage.getItem('viewer-slideshow-sec'), 10);
    return Number.isFinite(v) && v >= 1 ? v : SLIDESHOW_DEFAULT_SEC;
}

function _isAutoAdvance() {
    return localStorage.getItem('viewer-auto-advance') === '1';
}

function _startSlideshow() {
    _stopSlideshow();
    if (!_isAutoAdvance()) return;
    const file = state.files[state.currentFileIndex];
    if (!file || file.type === 'videos' || file.type === 'audio') return;
    _slideshowTimer = setTimeout(() => {
        _slideshowTimer = null;
        navigateMedia(1);
    }, _slideshowSec() * 1000);
}

function _stopSlideshow() {
    if (_slideshowTimer) {
        clearTimeout(_slideshowTimer);
        _slideshowTimer = null;
    }
}

function _crossfadeTransition(callback) {
    const modal = document.getElementById('media-modal');
    const swipe = document.getElementById('modal-swipe');
    if (!swipe) return callback();
    swipe.style.transition = 'opacity 120ms ease-out';
    swipe.style.opacity = '0';
    setTimeout(() => {
        callback();
        requestAnimationFrame(() => {
            swipe.style.opacity = '1';
            setTimeout(() => {
                swipe.style.transition = '';
            }, 120);
        });
    }, 100);
}

function navigateMedia(dir) {
    if (_inListMode()) {
        const next = state.currentFileIndex + dir;
        if (next >= 0 && next < state.files.length) {
            _stopSlideshow();
            _crossfadeTransition(() => openMediaViewer(next));
        } else if (_listOnEdge) {
            _listStepPastEdge(dir);
        }
        return;
    }
    const currentFilter = state.currentFilter || 'all';
    const visible =
        currentFilter === 'all' ? state.files : state.files.filter((f) => f.type === currentFilter);

    const currentFile = state.files[state.currentFileIndex];
    const visibleIndex = currentFile ? visible.indexOf(currentFile) : -1;
    let newIndex;
    if (visibleIndex < 0) {
        newIndex = state.currentFileIndex + dir;
    } else {
        // Wrap around in continuous mode
        let nextVisIdx = visibleIndex + dir;
        if (_isAutoAdvance()) {
            if (nextVisIdx >= visible.length) nextVisIdx = 0;
            else if (nextVisIdx < 0) nextVisIdx = visible.length - 1;
        }
        const nextVisible = visible[nextVisIdx];
        if (!nextVisible) return;
        newIndex = state.files.indexOf(nextVisible);
    }
    if (newIndex < 0 || newIndex >= state.files.length) return;

    _stopSlideshow();
    _crossfadeTransition(() => openMediaViewer(newIndex));
}
