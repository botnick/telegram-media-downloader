// Settings → Text in pictures: reads photos and videos with the built-in
// engine, so that their text can be searched. One press switches it on
// (PUT /api/picture-text) and downloads the models; every other control saves
// itself.

import { api } from './api.js';
import { ws } from './ws.js';
import { showToast, escapeHtml } from './utils.js';
import { confirmSheet } from './sheet.js';
import { cardHead, switchRow, fieldRow, actionRow, button } from './setting-rows.js';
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
    if (left()) lines.push(i18nTf('ptext.left', { photos: number(status.leftPhotos), videos: number(status.leftVideos) }, `Not read yet: ${status.leftPhotos} photos, ${status.leftVideos} videos`));
    if (status.failed) lines.push(i18nTf('speech.failed', { n: number(status.failed) }, `Failed: ${status.failed}`));
    return lines.map((l) => `<span>${escapeHtml(l)}</span>`).join('');
}

const olderButton = () => (status.existing ? button('data-pt-older="stop"', i18nT('speech.older_stop', 'Stop')) : left() ? button('data-pt-older="start"', i18nT('ptext.older_start', 'Read them')) : '');

const languages = (chosen) =>
    fieldRow(
        'pt-pack',
        i18nT('ptext.packs', 'Languages'),
        `<select id="pt-pack" class="tg-input st-field">${['all', 'th-en']
            .map((pack) => {
                const name = pack === 'th-en' ? i18nT('speech.pack_th', 'Thai and English') : i18nT('ptext.pack_all', 'Thai, English, Chinese, Japanese and more');
                return `<option value="${pack}" ${pack === chosen ? 'selected' : ''}>${escapeHtml(name)} · ${escapeHtml(megabytes(status.sizes[pack]))}</option>`;
            })
            .join('')}</select>`,
    );

/** Who made the models; their licence asks for it. */
function credits() {
    const link = (url, name) => `<a href="${url}" target="_blank" rel="noopener noreferrer" class="sp-link">${name}</a>`;
    return escapeHtml(i18nT('ptext.credits', 'Models: {paddle}, {iapp}.'))
        .replace('{paddle}', link('https://github.com/PaddlePaddle/PaddleOCR', 'PaddleOCR'))
        .replace('{iapp}', link('https://huggingface.co/iapp/OpenThai2.2-OCR-Text-20261127', 'OpenThai OCR (iApp)'));
}

function render() {
    if (!card) return;
    const heading = cardHead({
        icon: 'ri-character-recognition-line',
        title: i18nT('ptext.title', 'Text in pictures'),
        subtitle: i18nT('ptext.subtitle', 'Find photos and videos by the words in them: signs, screenshots, memes, captions.'),
        attrs: status ? 'data-pt-on' : '',
        on: !!status?.pack,
    });
    if (!status) {
        card.innerHTML =
            heading +
            (failed
                ? button('data-pt-reload', i18nT('alerts.reload', 'Could not load. Try again'))
                : `<p class="cd-help">${escapeHtml(i18nT('common.loading', 'Loading…'))}</p>`);
        return;
    }
    if (!status.pack) {
        card.innerHTML = `${heading}
            <div class="st-list">${languages('all')}</div>
            <p class="st-foot">${escapeHtml(i18nT('ptext.start_help', 'Runs on this server without a graphics card, and no picture leaves it. The engine is downloaded once.'))}</p>`;
        return;
    }
    card.innerHTML = `${heading}
        ${status.error ? `<p class="sp-problem" role="alert">${escapeHtml(i18nTf('speech.paused', { error: status.error }, `The engine does not work right now; it is tried again soon. ${status.error}`))}</p>` : ''}
        <div class="st-list">
            ${switchRow('data-pt-check="photo"', status.photo, i18nT('ptext.photos', 'Photos'))}
            ${switchRow('data-pt-check="video"', status.video && status.ffmpeg, i18nT('speech.video', 'Videos'), { disabled: !status.ffmpeg, help: status.ffmpeg ? '' : i18nT('ptext.no_ffmpeg', 'Videos need ffmpeg, which is not installed on the server.') })}
            ${switchRow('data-pt-check="auto"', status.auto, i18nT('ptext.auto', 'Read new files as they arrive'))}
            ${languages(status.pack)}
            ${actionRow(i18nT('speech.older_title', 'Files already here'), `<span class="st-progress" data-pt-progress>${progressHtml()}</span>`, olderButton())}
        </div>
        <p class="st-foot">${credits()}</p>`;
}

/** Re-render without losing the control the keyboard is on. */
function renderKeepingFocus() {
    const el = document.activeElement;
    let selector = '';
    if (card?.contains(el)) {
        const [name, value] = [...el.attributes].map((a) => [a.name, a.value]).find(([n]) => n.startsWith('data-pt-')) || [];
        if (name) selector = name === 'data-pt-older' ? '[data-pt-older]' : value ? `[${name}="${value}"]` : `[${name}]`;
        else if (el.id) selector = `#${el.id}`;
    }
    const chosen = !status?.pack && card.querySelector('#pt-pack')?.value;
    render();
    if (chosen && card.querySelector('#pt-pack')) card.querySelector('#pt-pack').value = chosen;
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
    if (ok) {
        try {
            status = await api.delete('/api/picture-text');
        } catch (e) {
            showToast(errMsg(e), 'error');
        }
    }
    renderKeepingFocus(); // also puts the switch back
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
            const pressed = e.target.closest('button');
            if (!pressed) return;
            if ('ptReload' in pressed.dataset) refresh();
            else if (pressed.dataset.ptOlder) older(pressed.dataset.ptOlder === 'start');
        });
        card.addEventListener('change', (e) => {
            const el = e.target;
            if (el.dataset.ptCheck) save({ [el.dataset.ptCheck]: el.checked });
            else if ('ptOn' in el.dataset) el.checked ? save({ pack: card.querySelector('#pt-pack').value, auto: true }) : turnOff();
            else if (el.id === 'pt-pack' && status?.pack) save({ pack: el.value });
        });
        ws.on('picture_text_status', onProgress);
        onLanguageChange(() => render());
        render();
    }
    await refresh();
}
