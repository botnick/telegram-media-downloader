// The settings on the NSFW review page: what is checked, how strictly, and
// where. Every change is saved at once; a server of one's own only after a
// test and its button.

import { api } from './api.js';
import { showToast, escapeHtml } from './utils.js';
import { t as i18nT, tf as i18nTf } from './i18n.js';
import { cardHead, switchRow, fieldRow, actionRow, button } from './setting-rows.js';
import { renderEnvNote, renderSidecarTest, syncTokenField } from './sidecar-ui.js';

const host = () => document.getElementById('nsfw-settings');
const el = (id) => document.getElementById(id);

let saved = {}; // advanced.nsfw of the settings
let sources = {}; // which of the sidecar's values come from the environment
let blocked = 0;
let away = false; // the form for another computer is open
let changed = () => {};

const videosToo = () => Array.isArray(saved.fileTypes) && saved.fileTypes.includes('video');

/** The kinds of file that are checked. */
export const nsfwKinds = () => (videosToo() ? ['photo', 'video'] : ['photo']);

async function save(patch) {
    try {
        await api.post('/api/config', { advanced: { nsfw: patch } });
        const { apiToken, ...rest } = patch;
        Object.assign(saved, rest, apiToken === undefined ? {} : { apiTokenSet: !!apiToken });
        showToast(i18nT('nsfw.saved', 'Saved'), 'success');
        changed();
    } catch (e) {
        showToast(e?.data?.error || e?.message || i18nT('nsfw.not_saved', 'Not saved'), 'error');
    }
    render();
}

const number = (id, value, min, max, step) =>
    `<input id="${id}" type="number" inputmode="decimal" class="tg-input st-field st-field--short" min="${min}" max="${max}" step="${step}" value="${value}" aria-describedby="${id}-help">`;

function elsewhere() {
    return `<div class="st-group" id="nsfw-elsewhere">
        <label class="cd-label" for="nsfw-url">${escapeHtml(i18nT('nsfw.url', 'Address of the tgdl-nsfw container'))}</label>
        <input id="nsfw-url" type="url" class="tg-input w-full" placeholder="http://192.168.1.20:8012" autocomplete="off" spellcheck="false" value="${escapeHtml(saved.sidecarUrl || '')}">
        <p id="nsfw-env" class="st-help hidden"></p>
        <label class="cd-label mt-3 block" for="nsfw-token">${escapeHtml(i18nT('maintenance.sidecar.token', 'API token'))}</label>
        <input id="nsfw-token" type="password" class="tg-input w-full" autocomplete="new-password" spellcheck="false">
        <label class="cd-label mt-3 block" for="nsfw-map">${escapeHtml(i18nT('maintenance.sidecar.path_map', 'Path mapping (optional)'))}</label>
        <textarea id="nsfw-map" rows="2" class="tg-input w-full font-mono" spellcheck="false" placeholder="/app/data/downloads=/mnt/media">${escapeHtml(saved.pathMap || '')}</textarea>
        <p class="st-help">${escapeHtml(i18nT('maintenance.sidecar.path_map_help', 'One rule per line: app path = the same folder as the sidecar sees it. Lets a sidecar with a shared mount read files directly; without it, files are uploaded to the sidecar.'))}</p>
        <span id="nsfw-test-result" role="status"></span>
        <div class="st-actions mt-3">
            ${button('data-nsfw-test', i18nT('maintenance.nsfw.sidecar_test', 'Test'))}
            ${button('data-nsfw-use disabled', i18nT('nsfw.use', 'Use this address'))}
            ${button('id="nsfw-token-clear" data-nsfw-forget', i18nT('maintenance.sidecar.token_clear', 'Clear saved token'))}
        </div>
    </div>`;
}

function render() {
    const at = host();
    if (!at) return;
    const env = sources.url === 'env';
    const other = env || !!saved.sidecarUrl || away;
    const on = saved.enabled === true;
    let html = cardHead({
        icon: 'ri-shield-check-line',
        title: i18nT('nsfw.title', 'Check for adult content'),
        subtitle: other
            ? i18nT('nsfw.subtitle_other', 'New photos are checked as they arrive, the ones already here with Scan.')
            : i18nT('nsfw.subtitle', 'New photos are checked as they arrive, the ones already here with Scan. This runs on this server without a graphics card, and no picture leaves it.'),
        attrs: 'data-nsfw="enabled"',
        on,
    });
    if (on) {
        html += `<div class="st-list">
            ${switchRow('data-nsfw="video"', videosToo(), i18nT('nsfw.videos', 'Videos, too'), { help: i18nT('nsfw.videos_help', 'Looks at frames from the beginning to the end.') })}
            ${videosToo() ? fieldRow('nsfw-frames', i18nT('nsfw.frames', 'Frames of each video'), number('nsfw-frames', saved.videoMaxTiles || 48, 3, 200, 1), { help: i18nT('nsfw.frames_help', 'More frames find shorter scenes, but take longer.') }) : ''}
            ${fieldRow('nsfw-threshold', i18nT('nsfw.threshold', 'Counts as adult from'), number('nsfw-threshold', saved.threshold || 0.6, 0.1, 0.99, 0.05), { help: i18nT('nsfw.threshold_help', 'A score from 0.10 to 0.99. A lower one finds more, but is wrong more often.') })}
            ${switchRow('data-nsfw="blocklistEnabled"', saved.blocklistEnabled === true, i18nT('nsfw.block', 'Keep deleted files out'), { help: i18nT('nsfw.block_help', 'A file deleted on this page is deleted again when it is downloaded once more.') })}
            ${saved.blocklistEnabled === true && blocked > 0 ? actionRow(i18nT('nsfw.blocked', 'Files kept out'), escapeHtml(i18nTf('nsfw.blocked_n', { n: blocked }, `${blocked} remembered`)), button('data-nsfw-unblock', i18nT('nsfw.unblock', 'Forget them'))) : ''}
            ${fieldRow(
                'nsfw-where',
                i18nT('nsfw.where', 'Where it runs'),
                `<select id="nsfw-where" class="tg-input st-field" ${env ? 'disabled' : ''}>
                    <option value="here" ${other ? '' : 'selected'}>${escapeHtml(i18nT('nsfw.here', 'On this server'))}</option>
                    <option value="other" ${other ? 'selected' : ''}>${escapeHtml(i18nT('nsfw.other', 'In a container of its own'))}</option>
                </select>`,
            )}
            ${other ? fieldRow('nsfw-at-once', i18nT('nsfw.at_once', 'Pictures at a time'), number('nsfw-at-once', saved.concurrency || 2, 1, 4, 1)) : ''}
        </div>
        ${other ? elsewhere() : `<p class="st-foot">${credits()}</p>`}`;
    }
    at.innerHTML = html;
    if (!on || !other) return;
    syncTokenField(el('nsfw-token'), el('nsfw-token-clear'), saved.apiTokenSet === true);
    renderEnvNote(el('nsfw-env'), [
        env ? 'TGDL_NSFW_SIDECAR_URL' : null,
        sources.token === 'env' ? 'TGDL_NSFW_API_TOKEN' : null,
        sources.pathMap === 'env' ? 'TGDL_NSFW_PATH_MAP' : null,
    ]);
}

const credits = () =>
    i18nTf(
        'nsfw.credits',
        { model: '<a href="https://huggingface.co/Marqo/nsfw-image-detection-384" target="_blank" rel="noopener noreferrer" class="sp-link">nsfw-image-detection-384</a>' },
        'Model: {model} by Marqo, Apache 2.0. It can be wrong: look before you delete.',
    );

function transferText(r) {
    if (r.pathMode === true) return i18nT('maintenance.nsfw.sidecar_transfer_path', 'path mode (the sidecar reads files, uploads the rest)');
    if (r.transfer === 'upload') return i18nT('maintenance.nsfw.sidecar_transfer_upload', 'images uploaded to the sidecar');
    return i18nT('maintenance.nsfw.sidecar_transfer_b64', 'images sent as base64 (update the sidecar to nsfw-v1.2.0 for raw uploads)');
}

async function test() {
    const result = el('nsfw-test-result');
    const use = host().querySelector('[data-nsfw-use]');
    const url = el('nsfw-url').value.trim();
    const token = el('nsfw-token').value.trim();
    use.disabled = true;
    result.className = 'text-[11px] mt-1.5 block text-tg-textSecondary';
    if (!url) {
        result.textContent = i18nT('maintenance.nsfw.sidecar_test_empty', 'Enter a URL first');
        return;
    }
    result.textContent = i18nT('maintenance.nsfw.sidecar_testing', 'Testing…');
    try {
        const r = await api.post('/api/maintenance/nsfw/sidecar-test', { url, ...(token ? { token } : {}) });
        if (!result.isConnected) return;
        use.disabled = !renderSidecarTest(result, r, { url, parts: [r.model, r.device], transferText: transferText(r) });
    } catch (e) {
        result.textContent = `✗ ${e?.data?.error || e?.message || ''}`;
        result.className = 'text-[11px] mt-1.5 block text-red-400';
    }
}

async function unblock() {
    try {
        await api.delete('/api/maintenance/nsfw/blocklist', { confirm: true });
        showToast(i18nT('maintenance.nsfw.blocklist_cleared', 'Blocklist cleared'), 'success');
    } catch (e) {
        showToast(e?.data?.error || e?.message || i18nT('nsfw.not_saved', 'Not saved'), 'error');
    }
    await loadNsfwSettings();
}

function onChange(ev) {
    const { target } = ev;
    const between = (least, most, or) => {
        const v = Number(target.value);
        return target.value.trim() && Number.isFinite(v) ? Math.min(most, Math.max(least, v)) : or;
    };
    if (target.dataset.nsfw === 'video') save({ fileTypes: [...(saved.fileTypes || ['photo']).filter((k) => k !== 'video'), ...(target.checked ? ['video'] : [])] });
    else if (target.dataset.nsfw) save({ [target.dataset.nsfw]: target.checked });
    else if (target.id === 'nsfw-frames') save({ videoMaxTiles: Math.round(between(3, 200, 48)) });
    else if (target.id === 'nsfw-threshold') save({ threshold: between(0.1, 0.99, 0.6) });
    else if (target.id === 'nsfw-at-once') save({ concurrency: Math.round(between(1, 4, 2)) });
    else if (target.id === 'nsfw-where') {
        away = target.value === 'other';
        if (!away && saved.sidecarUrl) save({ sidecarUrl: '' });
        else render();
    }
}

function onClick(ev) {
    const { target } = ev;
    if (target.closest('[data-nsfw-test]')) test();
    else if (target.closest('[data-nsfw-unblock]')) unblock();
    else if (target.closest('[data-nsfw-forget]')) save({ apiToken: '' });
    else if (target.closest('[data-nsfw-use]')) {
        const token = el('nsfw-token').value.trim();
        save({ sidecarUrl: el('nsfw-url').value.trim(), pathMap: el('nsfw-map').value, ...(token ? { apiToken: token } : {}) });
    }
}

/** Shows what is saved. onSaved hears of every change that was kept. */
export async function loadNsfwSettings(onSaved = changed) {
    const at = host();
    if (!at) return;
    changed = onSaved;
    if (!at.dataset.wired) {
        at.dataset.wired = '1';
        at.addEventListener('change', onChange);
        at.addEventListener('click', onClick);
        at.addEventListener('input', (ev) => {
            const use = ['nsfw-url', 'nsfw-token', 'nsfw-map'].includes(ev.target.id) && at.querySelector('[data-nsfw-use]');
            if (use) use.disabled = true;
        });
    }
    try {
        const [config, model, block] = await Promise.all([api.get('/api/config'), api.get('/api/maintenance/nsfw/model-status'), api.get('/api/maintenance/nsfw/blocklist/stats')]);
        saved = config?.advanced?.nsfw || {};
        sources = model?.sidecar?.sources || {};
        blocked = Number(block?.count) || 0;
    } catch (e) {
        showToast(e?.data?.error || e?.message || i18nT('nsfw.not_loaded', 'The settings could not be loaded'), 'error');
        return;
    }
    // Once it is on, the files come first.
    if (saved.enabled === true) at.parentElement.append(at);
    else at.parentElement.firstElementChild.after(at);
    render();
}
