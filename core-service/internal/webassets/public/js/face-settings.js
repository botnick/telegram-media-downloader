// The settings on the faces page: what is looked through, how alike the faces
// of one person must be, and where the work is done. Every change is saved at
// once; a container of one's own only after a test and its button.

import { api } from './api.js';
import { showToast, escapeHtml } from './utils.js';
import { t as i18nT } from './i18n.js';
import { cardHead, switchRow, fieldRow, button } from './setting-rows.js';
import { renderEnvNote, renderSidecarTest, syncTokenField } from './sidecar-ui.js';

const host = () => document.getElementById('face-settings');
const el = (id) => document.getElementById(id);

let config = null; // of /api/ai/status
let model = {};
let away = false; // the form for a container is open
let after = { changed: () => {}, recluster: () => {} };

const outside = () => model.builtIn !== true;

// How far apart two faces of one person may be. The two models measure
// differently.
const ALIKE = {
    builtIn: { strict: 0.75, normal: 0.85, loose: 0.95 },
    outside: { strict: 0.9, normal: 1.05, loose: 1.2 },
};
const alike = () => ALIKE[outside() ? 'outside' : 'builtIn'];
const apart = () => (outside() ? config.facesEpsilon : config.faces?.builtInEpsilon);

async function save(ai, { again = false } = {}) {
    try {
        await api.post('/api/config', { advanced: { ai } });
        if (ai.faces && 'sidecarUrl' in ai.faces) await api.post('/api/ai/faces/restart', {});
        showToast(i18nT('common.saved', 'Saved'), 'success');
        if (again) after.recluster();
    } catch (e) {
        showToast(e?.data?.error || e?.message || i18nT('common.save_failed', 'Save failed'), 'error');
    }
    after.changed();
}

function elsewhere() {
    return `<div class="st-group">
        <label class="cd-label" for="face-url">${escapeHtml(i18nT('faces.url', 'Address of the tgdl-faces container'))}</label>
        <input id="face-url" type="url" class="tg-input w-full" placeholder="http://192.168.1.20:8011" autocomplete="off" spellcheck="false" value="${escapeHtml(config.faces?.sidecarUrl || '')}">
        <p id="face-env" class="st-help hidden"></p>
        <label class="cd-label mt-3 block" for="face-token">${escapeHtml(i18nT('maintenance.sidecar.token', 'API token'))}</label>
        <input id="face-token" type="password" class="tg-input w-full" autocomplete="new-password" spellcheck="false">
        <label class="cd-label mt-3 block" for="face-map">${escapeHtml(i18nT('maintenance.sidecar.path_map', 'Path mapping (optional)'))}</label>
        <textarea id="face-map" rows="2" class="tg-input w-full font-mono" spellcheck="false" placeholder="/app/data/downloads=/mnt/media">${escapeHtml(config.faces?.pathMap || '')}</textarea>
        <p class="st-help">${escapeHtml(i18nT('maintenance.sidecar.path_map_help', 'One rule per line: app path = the same folder as the sidecar sees it. Lets a sidecar with a shared mount read files directly; without it, files are uploaded to the sidecar.'))}</p>
        <span id="face-test-result" role="status"></span>
        <div class="st-actions mt-3">
            ${button('data-face-test', i18nT('maintenance.ai.sidecar_test', 'Test'))}
            ${button('data-face-use disabled', i18nT('nsfw.use', 'Use this address'))}
            ${button('id="face-token-clear" data-face-forget', i18nT('maintenance.sidecar.token_clear', 'Clear saved token'))}
        </div>
    </div>`;
}

function render() {
    const at = host();
    if (!at || !config) return;
    const sources = config.faces?.sources || {};
    const on = config.enabled === true;
    const other = outside() || away;
    const fixed = outside() && !config.faces?.sidecarUrl; // set where the server starts
    const steps = alike();
    const now = Object.keys(steps).find((k) => Math.abs(steps[k] - apart()) < 0.005);
    const choice = (value, label) => `<option value="${value}" ${value === (now || 'own') ? 'selected' : ''}>${escapeHtml(label)}</option>`;
    let html = cardHead({
        icon: 'ri-user-smile-line',
        title: i18nT('faces.title', 'Recognise people'),
        subtitle: other
            ? i18nT('faces.subtitle_other', 'Finds the faces in your photos and puts those of one person together. Give them a name below.')
            : i18nT('faces.subtitle', 'Finds the faces in your photos and puts those of one person together. This runs on this server without a graphics card, and no picture leaves it.'),
        attrs: 'data-face="enabled"',
        on,
    });
    if (on) {
        html += `<div class="st-list">
            ${switchRow('data-face="faceClustering"', config.faceClustering !== false, i18nT('faces.new', 'New photos as they arrive'), { help: i18nT('faces.new_help', 'Otherwise only when you press Scan. A scan also sorts new faces to their people.') })}
            ${switchRow('data-face="scanVideos"', config.faces?.scanVideos === true, i18nT('faces.videos', 'Videos, too'), { help: i18nT('faces.videos_help', 'With a scan. It takes longer.') })}
            ${fieldRow(
                'face-alike',
                i18nT('faces.alike', 'How alike faces must be'),
                `<select id="face-alike" class="tg-input st-field">
                    ${choice('strict', i18nT('faces.strict', 'Very: rather one person twice'))}
                    ${choice('normal', i18nT('faces.normal', 'Normal'))}
                    ${choice('loose', i18nT('faces.loose', 'Less: rather two people as one'))}
                    ${now ? '' : choice('own', String(apart()))}
                </select>`,
            )}
            ${fieldRow('face-least', i18nT('faces.least', 'Photos that make a person'), `<input id="face-least" type="number" inputmode="numeric" class="tg-input st-field st-field--short" min="2" max="20" step="1" value="${Number(config.facesMinPoints) || 2}" aria-describedby="face-least-help">`, { help: i18nT('faces.least_help', 'Whoever is seen less often stays out of the list.') })}
            ${fieldRow(
                'face-where',
                i18nT('nsfw.where', 'Where it runs'),
                `<select id="face-where" class="tg-input st-field" ${fixed ? 'disabled' : ''}>
                    <option value="here" ${other ? '' : 'selected'}>${escapeHtml(i18nT('nsfw.here', 'On this server'))}</option>
                    <option value="other" ${other ? 'selected' : ''}>${escapeHtml(i18nT('nsfw.other', 'In a container of its own'))}</option>
                </select>`,
            )}
        </div>
        ${other ? elsewhere() : `<p class="st-foot">${escapeHtml(i18nT('faces.credits', 'Models: YuNet by Shiqi Yu (MIT) and SFace by Yaoyao Zhong (Apache 2.0).'))}</p>`}`;
    }
    at.innerHTML = html;
    if (!on || !other) return;
    syncTokenField(el('face-token'), el('face-token-clear'), config.faces?.sidecarTokenSet === true);
    renderEnvNote(el('face-env'), [
        sources.url === 'env' ? 'TGDL_FACES_SIDECAR_URL' : fixed ? 'FACES_SERVICE_URL' : null,
        sources.token === 'env' ? 'TGDL_FACES_SIDECAR_TOKEN' : null,
        sources.pathMap === 'env' ? 'TGDL_FACES_PATH_MAP' : null,
    ]);
}

async function test() {
    const result = el('face-test-result');
    const use = host().querySelector('[data-face-use]');
    const url = el('face-url').value.trim();
    const token = el('face-token').value.trim();
    use.disabled = true;
    result.className = 'text-[11px] mt-1.5 block text-tg-textSecondary';
    if (!url) {
        result.textContent = i18nT('maintenance.ai.sidecar_test_empty', 'Enter a URL first');
        return;
    }
    result.textContent = i18nT('maintenance.ai.sidecar_testing', 'Testing…');
    try {
        const r = await api.post('/api/ai/faces/health-test', { url, ...(token ? { token } : {}) });
        if (!result.isConnected) return;
        const provider = Array.isArray(r.providers) ? String(r.providers[0] || '').replace(/ExecutionProvider$/, '') : null;
        use.disabled = !renderSidecarTest(result, r, {
            url,
            parts: [r.model, provider],
            transferText:
                r.transfer === 'upload'
                    ? i18nT('maintenance.ai.sidecar_transfer_upload', 'files it can’t read are uploaded')
                    : i18nT('maintenance.ai.sidecar_transfer_b64', 'files it can’t read are sent as base64 (faces-service 0.5.1 uploads them raw)'),
        });
    } catch (e) {
        result.textContent = `✗ ${e?.data?.error || e?.message || ''}`;
        result.className = 'text-[11px] mt-1.5 block text-red-400';
    }
}

function onChange(ev) {
    const { target } = ev;
    switch (target.dataset.face || target.id) {
        case 'enabled':
        case 'faceClustering':
            save({ [target.dataset.face]: target.checked });
            break;
        case 'scanVideos':
            save({ faces: { scanVideos: target.checked } });
            break;
        case 'face-alike': {
            const by = alike()[target.value];
            if (by) save(outside() ? { facesEpsilon: by, faces: { epsilon: by } } : { faces: { builtInEpsilon: by } }, { again: true });
            break;
        }
        case 'face-least': {
            const least = Math.min(20, Math.max(2, Math.round(Number(target.value)) || 2));
            save({ facesMinPoints: least, faces: { minPoints: least } }, { again: true });
            break;
        }
        case 'face-where':
            away = target.value === 'other';
            if (!away && config.faces?.sidecarUrl) save({ faces: { sidecarUrl: '' } });
            else render();
            break;
        default:
    }
}

function onClick(ev) {
    const { target } = ev;
    if (target.closest('[data-face-test]')) test();
    else if (target.closest('[data-face-forget]')) save({ faces: { sidecarToken: '' } });
    else if (target.closest('[data-face-use]')) {
        const token = el('face-token').value.trim();
        save({ faces: { sidecarUrl: el('face-url').value.trim(), pathMap: el('face-map').value, ...(token ? { sidecarToken: token } : {}) } });
    }
}

/** Shows what is saved, as /api/ai/status has it. `hooks.changed` runs after
 *  every change, `hooks.recluster` when people have to be put together anew. */
export function showFaceSettings(status, hooks) {
    const at = host();
    if (!at) return;
    after = hooks;
    if (!at.dataset.wired) {
        at.dataset.wired = '1';
        at.addEventListener('change', onChange);
        at.addEventListener('click', onClick);
        at.addEventListener('input', (ev) => {
            const use = ['face-url', 'face-token', 'face-map'].includes(ev.target.id) && at.querySelector('[data-face-use]');
            if (use) use.disabled = true;
        });
        // Once it is on, the people come first.
        if (status.config?.enabled === true) at.parentElement.append(at);
    }
    const next = JSON.stringify([status.config, status.models?.faces?.builtIn]);
    if (next === at.dataset.shown) return; // somebody may be typing
    at.dataset.shown = next;
    config = status.config || {};
    model = status.models?.faces || {};
    if (outside()) away = false;
    render();
}
