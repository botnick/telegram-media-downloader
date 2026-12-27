// Settings → Text in pictures: reads photos and videos with the built-in
// engine, so that their text can be searched. One press switches it on
// (PUT /api/picture-text) and downloads the models; every other control saves
// itself.

import { api } from './api.js';
import { ws } from './ws.js';
import { showToast, escapeHtml } from './utils.js';
import { confirmSheet } from './sheet.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';

const REFRESH_MS = 3000;

let card = null;
let status = null;
let failed = false;
let timer = 0;

const number = (n) => Number(n || 0).toLocaleString();
const megabytes = (bytes) => i18nTf('speech.mb', { n: Math.round(bytes / 1e6).toLocaleString() }, `${Math.round(bytes / 1e6)} MB`);
const errMsg = (e) => e?.data?.error || e?.message || i18nT('alerts.err.failed', 'Something went wrong.');
const left = () => status.leftPhotos + status.leftVideos;

const check = (name, on, label, off = false) =>
    `<label class="cd-topic-option"><input type="checkbox" class="cd-checkbox-input" data-pt-check="${name}" ${on ? 'checked' : ''} ${off ? 'disabled' : ''}><span class="cd-checkbox-control" aria-hidden="true"><i class="ri-check-line"></i></span><span class="cd-topic-name">${escapeHtml(label)}</span></label>`;

function progressHtml() {
    const lines = [];
    if (status.download) {
        const { done, total } = status.download;
        const p = total ? Math.floor((done / total) * 100) : 0;
        lines.push(i18nTf('speech.downloading', { p, size: megabytes(total) }, `Downloading the engine: ${p}% of ${megabytes(total)}. Files wait until it is here.`));
    }
    if (status.current) {
        const p = status.current.progress;
        lines.push(`${i18nT('speech.working', 'Working on')} ${status.current.name || `#${status.current.id}`}${p >= 0 ? ` · ${p}%` : ''}`);
    }
    if (status.queued > (status.current ? 1 : 0)) lines.push(i18nTf('speech.queued', { n: number(status.queued) }, `Asked for by hand: ${status.queued}`));
    lines.push(i18nTf('ptext.done', { n: number(status.done), text: number(status.withText) }, `Files read: ${status.done}, with text: ${status.withText}`));
    if (status.failed) lines.push(i18nTf('speech.failed', { n: number(status.failed) }, `Failed: ${status.failed}`));
    return lines.map((l) => `<li>${escapeHtml(l)}</li>`).join('');
}

function olderHtml() {
    const count = i18nTf('ptext.left', { photos: number(status.leftPhotos), videos: number(status.leftVideos) }, `Not read yet: ${status.leftPhotos} photos, ${status.leftVideos} videos`);
    if (status.existing) {
        return `<p class="cd-help">${escapeHtml(count)}</p>
            <button type="button" class="tg-btn-secondary text-sm px-3 py-2 rounded-lg" data-pt-older="stop">${escapeHtml(i18nT('speech.older_stop', 'Stop'))}</button>`;
    }
    if (!left()) return `<p class="cd-help">${escapeHtml(i18nT('speech.older_none', 'Every file has been done.'))}</p>`;
    return `<p class="cd-help">${escapeHtml(count)}</p>
        <button type="button" class="tg-btn-secondary text-sm px-3 py-2 rounded-lg" data-pt-older="start">${escapeHtml(i18nT('ptext.older_start', 'Read them'))}</button>`;
}

const packs = (chosen) =>
    ['all', 'th-en']
        .map((pack) => {
            const name = pack === 'th-en' ? i18nT('speech.pack_th', 'Thai and English') : i18nT('ptext.pack_all', 'Thai, English, Chinese, Japanese and more');
            return `<label class="cd-topic-option"><input type="radio" name="pt-pack" class="cd-checkbox-input" value="${pack}" ${pack === chosen ? 'checked' : ''}><span class="cd-checkbox-control sp-radio" aria-hidden="true"><i class="ri-check-line"></i></span><span class="cd-topic-name">${escapeHtml(name)} · ${escapeHtml(megabytes(status.sizes[pack]))}</span></label>`;
        })
        .join('');

/** Who made the models; their licence asks for it. */
function credits() {
    const link = (url, name) => `<a href="${url}" target="_blank" rel="noopener noreferrer" class="sp-link">${name}</a>`;
    return escapeHtml(i18nT('ptext.credits', 'Models: {paddle}, {iapp}.'))
        .replace('{paddle}', link('https://github.com/PaddlePaddle/PaddleOCR', 'PaddleOCR'))
        .replace('{iapp}', link('https://huggingface.co/iapp/OpenThai2.2-OCR-Text-20261127', 'OpenThai OCR (iApp)'));
}

function render() {
    if (!card) return;
    const heading = `<h3 class="text-tg-text font-medium mb-2 flex items-center gap-2">
            <i class="ri-character-recognition-line text-tg-blue" aria-hidden="true"></i>
            <span>${escapeHtml(i18nT('ptext.title', 'Text in pictures'))}</span>
        </h3>
        <p class="text-xs text-tg-textSecondary mb-3">${escapeHtml(i18nT('ptext.subtitle', 'Find photos and videos by the words in them: signs, screenshots, memes, captions.'))}</p>`;
    if (!status) {
        card.innerHTML =
            heading +
            (failed
                ? `<button type="button" class="tg-btn-secondary text-sm px-3 py-2 rounded-lg" data-pt-reload>${escapeHtml(i18nT('alerts.reload', 'Could not load. Try again'))}</button>`
                : `<p class="cd-help">${escapeHtml(i18nT('common.loading', 'Loading…'))}</p>`);
        return;
    }
    const legend = `<legend class="cd-label">${escapeHtml(i18nT('ptext.packs', 'Languages'))}</legend>`;
    if (!status.pack) {
        card.innerHTML = `${heading}
            <p class="cd-help">${escapeHtml(i18nT('ptext.start_help', 'Runs on this server without a graphics card, and no picture leaves it. The engine is downloaded once.'))}</p>
            <fieldset class="sp-packs">${legend}${packs('all')}</fieldset>
            <div class="al-bot-actions sp-start"><button type="button" class="tg-btn text-sm px-4 py-2" data-pt-start>${escapeHtml(i18nT('speech.start', 'Turn on'))}</button></div>`;
        return;
    }
    card.innerHTML = `${heading}
        ${status.error ? `<p class="sp-problem" role="alert">${escapeHtml(i18nTf('speech.paused', { error: status.error }, `The engine does not work right now; it is tried again soon. ${status.error}`))}</p>` : ''}
        <fieldset class="al-events">
            <legend class="cd-label">${escapeHtml(i18nT('speech.which', 'Which files'))}</legend>
            ${check('auto', status.auto, i18nT('ptext.auto', 'Read new files as they arrive'))}
            ${check('photo', status.photo, i18nT('ptext.photos', 'Photos'))}
            ${check('video', status.video && status.ffmpeg, i18nT('speech.video', 'Videos'), !status.ffmpeg)}
            ${status.ffmpeg ? '' : `<p class="cd-help">${escapeHtml(i18nT('ptext.no_ffmpeg', 'Videos need ffmpeg, which is not installed on the server.'))}</p>`}
        </fieldset>
        <div class="al-fields">
            <fieldset class="sp-packs">${legend}${packs(status.pack)}</fieldset>
            <div>
                <p class="cd-label">${escapeHtml(i18nT('speech.older_title', 'Files already here'))}</p>
                <div data-pt-older-box>${olderHtml()}</div>
            </div>
        </div>
        <ul class="sp-progress" data-pt-progress>${progressHtml()}</ul>
        <p class="cd-help mt-2">${credits()}</p>
        <button type="button" class="tg-btn-secondary text-sm px-3 py-2 rounded-lg mt-3" data-pt-off>${escapeHtml(i18nT('speech.off', 'Turn off'))}</button>`;
}

/** Re-render without losing the control the keyboard is on. */
function renderKeepingFocus() {
    const el = document.activeElement;
    let selector = '';
    if (card?.contains(el)) {
        const [name, value] = [...el.attributes].map((a) => [a.name, a.value]).find(([n]) => n.startsWith('data-pt-')) || [];
        if (name) selector = name === 'data-pt-older' ? '[data-pt-older]' : `[${name}="${value}"]`;
        else if (el.name === 'pt-pack') selector = `[name="pt-pack"][value="${el.value}"]`;
    }
    const chosen = !status?.pack && card.querySelector('[name="pt-pack"]:checked')?.value;
    render();
    if (chosen) card.querySelector(`[name="pt-pack"][value="${chosen}"]`).checked = true;
    if (selector) card.querySelector(selector)?.focus({ preventScroll: true });
}

async function refresh() {
    clearTimeout(timer);
    timer = 0;
    try {
        status = await api.get('/api/picture-text');
        failed = false;
    } catch {
        failed = !status;
    }
    renderKeepingFocus();
}

async function save(patch) {
    try {
        status = await api.put('/api/picture-text', patch);
        showToast(i18nT('common.saved', 'Saved'), 'success', 1500);
    } catch (e) {
        showToast(errMsg(e), 'error');
    }
    renderKeepingFocus();
}

async function older(run) {
    if (run) {
        const ok = await confirmSheet({
            title: i18nT('speech.older_title', 'Files already here'),
            message: `${i18nTf('speech.confirm_local', { n: number(left()) }, `${left()} files, one after the other on this server.`)} ${i18nT('speech.confirm_local_end', 'You can stop at any time.')}`,
            confirmLabel: i18nT('speech.older_go', 'Start'),
        });
        if (!ok) return;
    }
    try {
        status = await api.post('/api/picture-text/existing', { run });
    } catch (e) {
        showToast(errMsg(e), 'error');
    }
    renderKeepingFocus();
}

async function turnOff() {
    const ok = await confirmSheet({
        title: i18nT('ptext.off_title', 'Stop reading text in pictures?'),
        message: i18nT('ptext.off_body', 'The downloaded engine is deleted. The text found so far stays and can be searched.'),
        confirmLabel: i18nT('speech.off', 'Turn off'),
        danger: true,
    });
    if (!ok) return;
    try {
        status = await api.delete('/api/picture-text');
        render();
        card.querySelector('[data-pt-start]')?.focus({ preventScroll: true });
    } catch (e) {
        showToast(errMsg(e), 'error');
    }
}

async function start(button) {
    button.disabled = true;
    await save({ pack: card.querySelector('[name="pt-pack"]:checked').value, auto: true });
    card.querySelector('[data-pt-check="auto"]')?.focus({ preventScroll: true });
}

function onProgress(m) {
    if (!status || !card?.offsetParent) return;
    status.current = m.current || null;
    status.download = m.download || null;
    const list = card.querySelector('[data-pt-progress]');
    if (list) list.innerHTML = progressHtml();
    timer ||= setTimeout(refresh, REFRESH_MS); // the counts, not on every step
}

export async function init() {
    card = document.getElementById('settings-card-ptext');
    if (!card) return;
    if (!card.dataset.wired) {
        card.dataset.wired = '1';
        card.addEventListener('click', (e) => {
            const button = e.target.closest('button');
            if (!button) return;
            if ('ptStart' in button.dataset) start(button);
            else if ('ptOff' in button.dataset) turnOff();
            else if ('ptReload' in button.dataset) refresh();
            else if (button.dataset.ptOlder) older(button.dataset.ptOlder === 'start');
        });
        card.addEventListener('change', (e) => {
            const el = e.target;
            if (el.dataset.ptCheck) save({ [el.dataset.ptCheck]: el.checked });
            else if (el.name === 'pt-pack' && status?.pack) save({ pack: el.value });
        });
        ws.on('picture_text_status', onProgress);
        onLanguageChange(() => render());
        render();
    }
    await refresh();
}
