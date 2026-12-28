// Settings → Text in pictures and → Search by picture: a built-in engine reads
// photos and videos, or looks at what they show, so that they can be found.
// One press switches it on (PUT) and downloads the models; every other control
// saves itself. The two cards differ in their words only.

import { api } from './api.js';
import { ws } from './ws.js';
import { state } from './store.js';
import { showToast, escapeHtml } from './utils.js';
import { confirmSheet } from './sheet.js';
import { cardHead, switchRow, fieldRow, actionRow, button } from './setting-rows.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';

const REFRESH_MS = 3000;

const number = (n) => Number(n || 0).toLocaleString();
const megabytes = (bytes) => i18nTf('speech.mb', { n: Math.round(bytes / 1e6).toLocaleString() }, `${Math.round(bytes / 1e6)} MB`);
const errMsg = (e) => e?.data?.error || e?.message || i18nT('alerts.err.failed', 'Something went wrong.');

const link = (url, name) => `<a href="${url}" target="_blank" rel="noopener noreferrer" class="sp-link">${name}</a>`;

const TEXT = {
    id: 'ptext',
    url: '/api/picture-text',
    event: 'picture_text_status',
    icon: 'ri-character-recognition-line',
    packs: ['all', 'th-en'],
    title: () => i18nT('ptext.title', 'Text in pictures'),
    subtitle: () => i18nT('ptext.subtitle', 'Find photos and videos by the words in them: signs, screenshots, memes, captions.'),
    auto: () => i18nT('ptext.auto', 'Read new files as they arrive'),
    done: (status) => i18nTf('ptext.done', { n: number(status.done), text: number(status.withText) }, `Files read: ${status.done}, with text: ${status.withText}`),
    left: (status) => i18nTf('ptext.left', { photos: number(status.leftPhotos), videos: number(status.leftVideos) }, `Not read yet: ${status.leftPhotos} photos, ${status.leftVideos} videos`),
    start: () => i18nT('ptext.older_start', 'Read them'),
    offTitle: () => i18nT('ptext.off_title', 'Stop reading text in pictures?'),
    offBody: () => i18nT('ptext.off_body', 'The downloaded engine is deleted. The text found so far stays and can be searched.'),
    // Who made the models; their licence asks for it.
    credits: () =>
        escapeHtml(i18nT('ptext.credits', 'Models: {paddle}, {iapp}.'))
            .replace('{paddle}', link('https://github.com/PaddlePaddle/PaddleOCR', 'PaddleOCR'))
            .replace('{iapp}', link('https://huggingface.co/iapp/OpenThai2.2-OCR-Text-20261127', 'OpenThai OCR (iApp)')),
};

const SHOWN = {
    id: 'psearch',
    url: '/api/picture-search',
    event: 'picture_search_status',
    icon: 'ri-search-eye-line',
    packs: ['standard'],
    title: () => i18nT('psearch.title', 'Search by picture'),
    subtitle: () => i18nT('psearch.subtitle', 'Describe what you remember, like “dog on a beach”, and the library finds the photo or the moment in a video.'),
    auto: () => i18nT('psearch.auto', 'Look at new files as they arrive'),
    done: (status) => i18nTf('psearch.done', { n: number(status.done) }, `Files looked at: ${status.done}`),
    left: (status) => i18nTf('psearch.left', { photos: number(status.leftPhotos), videos: number(status.leftVideos) }, `Not looked at yet: ${status.leftPhotos} photos, ${status.leftVideos} videos`),
    start: () => i18nT('psearch.older_start', 'Look at them'),
    offTitle: () => i18nT('psearch.off_title', 'Stop searching by picture?'),
    offBody: () => i18nT('psearch.off_body', 'The downloaded engine is deleted. What was found out about your files stays for when you turn it on again.'),
    credits: () => escapeHtml(i18nT('psearch.credits', 'Model: {model}.')).replace('{model}', link('https://huggingface.co/laion/CLIP-ViT-B-32-xlm-roberta-base-laion5B-s13B-b90k', 'CLIP by LAION')),
    // The library shows its buttons for it.
    changed: (status) => {
        state.pictureSearch = status.ready;
    },
};

function pictureCard(kind) {
    let card = null;
    let status = null;
    let failed = false;
    let timer = 0;

    const left = () => status.leftPhotos + status.leftVideos;
    const todo = () => left() + (status.again || 0);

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
        lines.push(kind.done(status));
        if (left()) lines.push(kind.left(status));
        if (status.again) lines.push(i18nTf('ptext.again', { n: number(status.again) }, `Read before with fewer languages: ${status.again}`));
        if (status.failed) lines.push(i18nTf('speech.failed', { n: number(status.failed) }, `Failed: ${status.failed}`));
        return lines.map((l) => `<span>${escapeHtml(l)}</span>`).join('');
    }

    const olderButton = () => (status.existing ? button('data-pt-older="stop"', i18nT('speech.older_stop', 'Stop')) : todo() ? button('data-pt-older="start"', kind.start()) : '');

    const languages = (chosen) =>
        kind.packs.length > 1 &&
        fieldRow(
            `${kind.id}-pack`,
            i18nT('ptext.packs', 'Languages'),
            `<select id="${kind.id}-pack" class="tg-input st-field">${kind.packs
                .map((pack) => {
                    const name = pack === 'th-en' ? i18nT('speech.pack_th', 'Thai and English') : i18nT('ptext.pack_all', 'Thai, English and more');
                    return `<option value="${pack}" ${pack === chosen ? 'selected' : ''}>${escapeHtml(name)} · ${escapeHtml(megabytes(status.sizes[pack]))}</option>`;
                })
                .join('')}</select>`,
            { help: i18nT('ptext.packs_help', 'More: languages in Latin letters, Chinese, Japanese, Korean, Russian and others in Cyrillic, Arabic, Hindi, Marathi, Tamil, Telugu, Greek.') },
        );

    function render() {
        if (status) kind.changed?.(status);
        if (!card) return;
        const heading = cardHead({
            icon: kind.icon,
            title: kind.title(),
            subtitle: kind.subtitle(),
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
                ${kind.packs.length > 1 ? `<div class="st-list">${languages(kind.packs[0])}</div>` : ''}
                <p class="st-foot">${escapeHtml(i18nT('ptext.start_help', 'Runs on this server without a graphics card, and no picture leaves it. The engine is downloaded once.'))}${kind.packs.length > 1 ? '' : ` ${escapeHtml(megabytes(status.sizes[kind.packs[0]]))}`}</p>`;
            return;
        }
        card.innerHTML = `${heading}
            ${status.error ? `<p class="sp-problem" role="alert">${escapeHtml(i18nTf('speech.paused', { error: status.error }, `The engine does not work right now; it is tried again soon. ${status.error}`))}</p>` : ''}
            <div class="st-list">
                ${switchRow('data-pt-check="photo"', status.photo, i18nT('ptext.photos', 'Photos'))}
                ${switchRow('data-pt-check="video"', status.video && status.ffmpeg, i18nT('speech.video', 'Videos'), { disabled: !status.ffmpeg, help: status.ffmpeg ? '' : i18nT('ptext.no_ffmpeg', 'Videos need ffmpeg, which is not installed on the server.') })}
                ${switchRow('data-pt-check="auto"', status.auto, kind.auto())}
                ${languages(status.pack) || ''}
                ${actionRow(i18nT('speech.older_title', 'Files already here'), `<span class="st-progress" data-pt-progress>${progressHtml()}</span>`, olderButton())}
            </div>
            <p class="st-foot">${kind.credits()}</p>`;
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
        const picker = () => card.querySelector(`#${kind.id}-pack`);
        const chosen = !status?.pack && picker()?.value;
        render();
        if (chosen && picker()) picker().value = chosen;
        if (selector) card.querySelector(selector)?.focus({ preventScroll: true });
    }

    async function refresh() {
        clearTimeout(timer);
        timer = 0;
        try {
            status = await api.get(kind.url);
            failed = false;
        } catch {
            failed = !status;
        }
        renderKeepingFocus();
    }

    async function save(patch) {
        try {
            status = await api.put(kind.url, patch);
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
                message: `${i18nTf('speech.confirm_local', { n: number(todo()) }, `${todo()} files, one after the other on this server.`)} ${i18nT('speech.confirm_local_end', 'You can stop at any time.')}`,
                confirmLabel: i18nT('speech.older_go', 'Start'),
            });
            if (!ok) return;
        }
        try {
            status = await api.post(`${kind.url}/existing`, { run });
        } catch (e) {
            showToast(errMsg(e), 'error');
        }
        renderKeepingFocus();
    }

    async function turnOff() {
        const ok = await confirmSheet({
            title: kind.offTitle(),
            message: kind.offBody(),
            confirmLabel: i18nT('speech.off', 'Turn off'),
            danger: true,
        });
        if (ok) {
            try {
                status = await api.delete(kind.url);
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

    return async function init() {
        card = document.getElementById(`settings-card-${kind.id}`);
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
                else if ('ptOn' in el.dataset) el.checked ? save({ pack: card.querySelector(`#${kind.id}-pack`)?.value || kind.packs[0], auto: true }) : turnOff();
                else if (el.id === `${kind.id}-pack` && status?.pack) save({ pack: el.value });
            });
            ws.on(kind.event, onProgress);
            onLanguageChange(() => render());
            render();
        }
        await refresh();
    };
}

const cards = [pictureCard(TEXT), pictureCard(SHOWN)];

export const init = () => Promise.all(cards.map((start) => start()));
