// Settings → Download → File names (download.nameTemplate): ready-made
// choices or a template of one's own, shown on real files before it is saved,
// and renaming what is already here (POST /api/maintenance/file-names).
// Saves itself.

import { api } from './api.js';
import { ws } from './ws.js';
import { escapeHtml, showToast } from './utils.js';
import { confirmSheet } from './sheet.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';

const READY = ['{name}', '{date} {name}', '{date} {caption}', '{year}-{month}/{date} {caption}'];
const PIECES = ['date', 'time', 'year', 'month', 'day', 'caption', 'name', 'chat', 'topic', 'id'];
const PREVIEW_DELAY_MS = 300;
const SAVE_DELAY_MS = 1200;

let box = null;
let saved = '';
let own = false; // the field is open
let files = 0;
let seq = 0;
let previewTimer = 0;
let saveTimer = 0;

const piece = (name) =>
    ({
        date: i18nT('names.piece.date', 'Date'),
        time: i18nT('names.piece.time', 'Time'),
        year: i18nT('names.piece.year', 'Year'),
        month: i18nT('names.piece.month', 'Month'),
        day: i18nT('names.piece.day', 'Day'),
        caption: i18nT('names.piece.caption', 'Caption'),
        name: i18nT('names.piece.name', 'Name on Telegram'),
        chat: i18nT('names.piece.chat', 'Chat'),
        topic: i18nT('names.piece.topic', 'Topic'),
        id: i18nT('names.piece.id', 'Message ID'),
    })[name] || name;

const readable = (template) => template.replace(/\{([a-z]+)\}/g, (_, name) => piece(name)).replace(/\//g, ' / ');
const field = () => box.querySelector('#name-template');
const current = () => {
    const choice = box.querySelector('#setting-file-names').value;
    return choice === 'own' ? field().value.trim() : choice;
};

function render() {
    if (!box) return;
    const choice = own || (saved && !READY.includes(saved)) ? 'own' : saved;
    const option = (value, label) => `<option value="${escapeHtml(value)}" ${value === choice ? 'selected' : ''}>${escapeHtml(label)}</option>`;
    box.innerHTML = `
        <label for="setting-file-names" class="block text-tg-text text-sm mb-1">${escapeHtml(i18nT('names.title', 'File names'))}</label>
        <select id="setting-file-names" class="tg-input w-full text-sm">
            ${option('', i18nT('names.default', 'Name on Telegram and a random code (default)'))}
            ${READY.map((t) => option(t, readable(t))).join('')}
            ${option('own', i18nT('names.own', 'Your own…'))}
        </select>
        <div class="fn-own" ${choice === 'own' ? '' : 'hidden'}>
            <input id="name-template" type="text" class="tg-input w-full text-sm" maxlength="200" autocomplete="off" autocapitalize="off" spellcheck="false" aria-label="${escapeHtml(i18nT('names.own_label', 'Your own file name'))}" aria-describedby="name-template-help name-template-error" value="${escapeHtml(saved || READY[2])}">
            <div class="fn-pieces" role="group" aria-label="${escapeHtml(i18nT('names.add', 'Add'))}">${PIECES.map((name) => `<button type="button" class="fn-piece" data-fn-piece="${name}"><i class="ri-add-line" aria-hidden="true"></i>${escapeHtml(piece(name))}</button>`).join('')}</div>
            <p class="text-xs text-tg-textSecondary mt-1" id="name-template-help">${escapeHtml(i18nT('names.own_help', 'A / makes a folder. What a file does not have is left out.'))}</p>
        </div>
        <p class="sp-problem" role="alert" id="name-template-error" hidden></p>
        <ul class="fn-examples" aria-live="polite" data-fn-examples></ul>
        <p class="text-xs text-tg-textSecondary mt-1">${escapeHtml(i18nT('names.help', 'For new downloads. If two files would get the same name, the second gets a (2).'))}</p>
        <div data-fn-rename ${saved ? '' : 'hidden'}>
            <button type="button" class="tg-btn-secondary text-sm px-3 py-2 rounded-lg mt-2" data-fn-apply>${escapeHtml(i18nT('names.rename', 'Rename the files already here'))}</button>
            <p class="text-xs text-tg-textSecondary mt-1" role="status" data-fn-status></p>
        </div>`;
    preview();
}

function showError(text) {
    const el = box.querySelector('#name-template-error');
    el.textContent = text || '';
    el.hidden = !text;
}

async function preview() {
    clearTimeout(previewTimer);
    const id = ++seq;
    const list = box.querySelector('[data-fn-examples]');
    const template = current();
    if (!template) {
        list.innerHTML = '';
        showError(box.querySelector('#setting-file-names').value === 'own' ? i18nT('names.err.empty', 'Enter a name.') : '');
        return false;
    }
    try {
        const r = await api.post('/api/maintenance/file-names/preview', { template });
        if (id !== seq) return false;
        files = r.files;
        showError('');
        list.innerHTML = (r.examples || []).map((e) => `<li><span class="fn-to" dir="auto">${escapeHtml(e.to)}</span></li>`).join('');
        return true;
    } catch (e) {
        if (id !== seq) return false;
        list.innerHTML = '';
        showError(e?.data?.code === 'BAD_TEMPLATE' ? i18nTf('names.err.bad', { error: e.data.error }, `This cannot be a name: ${e.data.error}`) : e?.data?.error || e?.message);
        return false;
    }
}

async function save() {
    clearTimeout(saveTimer);
    const template = current();
    if (template === saved || (box.querySelector('#setting-file-names').value === 'own' && !template)) return true;
    if (template && !(await preview())) return false;
    try {
        await api.post('/api/config', { download: { nameTemplate: template } });
        saved = template;
        box.querySelector('[data-fn-rename]').hidden = !saved;
        showToast(i18nT('common.saved', 'Saved'), 'success', 1500);
        return true;
    } catch (e) {
        showError(e?.data?.error || e?.message);
        return false;
    }
}

async function rename() {
    if (!(await save()) || !saved) return;
    const ok = await confirmSheet({
        title: i18nT('names.confirm_title', 'Rename the files already here?'),
        message: i18nTf('names.confirm_body', { n: files.toLocaleString(), name: readable(saved) }, `Up to ${files} files get names like “${readable(saved)}”. Downloads pause meanwhile. The old names are not kept.`),
        confirmLabel: i18nT('names.confirm', 'Rename'),
    });
    if (!ok) return;
    try {
        await api.post('/api/maintenance/file-names', { confirm: true });
        running({});
    } catch (e) {
        showToast(e?.data?.error || e?.message, 'error');
    }
}

function running(m) {
    const button = box?.querySelector('[data-fn-apply]');
    if (!button) return;
    button.disabled = true;
    const total = Number(m.total || 0);
    box.querySelector('[data-fn-status]').textContent = total
        ? i18nTf('names.running', { n: Number(m.processed || 0).toLocaleString(), total: total.toLocaleString() }, `Renaming… ${m.processed} of ${total}`)
        : i18nT('names.pausing', 'Pausing downloads…');
}

function finished(m) {
    const button = box?.querySelector('[data-fn-apply]');
    if (!button) return;
    button.disabled = false;
    const left = Object.values(m.skipped || {}).reduce((a, b) => a + b, 0);
    box.querySelector('[data-fn-status]').textContent = m.error
        ? i18nTf('maintenance.failed', { msg: m.error }, `Failed: ${m.error}`)
        : i18nTf('names.done', { n: Number(m.moved || 0).toLocaleString() }, `Files renamed: ${m.moved || 0}`) + (left ? ` · ${i18nTf('names.left', { n: left.toLocaleString() }, `left as they were: ${left}`)}` : '');
}

/** Called whenever the settings are opened. */
export async function init(download = {}) {
    box = document.getElementById('file-names');
    if (!box) return;
    if (!box.contains(document.activeElement)) {
        saved = download.nameTemplate || '';
        own = false;
        render();
    }
    if (!box.dataset.wired) {
        box.dataset.wired = '1';
        box.addEventListener('change', (e) => {
            if (e.target.id === 'name-template') return void save();
            if (e.target.id !== 'setting-file-names') return;
            own = e.target.value === 'own';
            box.querySelector('.fn-own').hidden = !own;
            if (own) {
                field().focus();
                preview();
            } else save();
        });
        box.addEventListener('input', (e) => {
            if (e.target.id !== 'name-template') return;
            clearTimeout(previewTimer);
            clearTimeout(saveTimer);
            previewTimer = setTimeout(preview, PREVIEW_DELAY_MS);
            saveTimer = setTimeout(save, SAVE_DELAY_MS);
        });
        box.addEventListener('click', (e) => {
            const name = e.target.closest('[data-fn-piece]')?.dataset.fnPiece;
            if (name) {
                const input = field();
                const at = input.selectionStart ?? input.value.length;
                const before = input.value.slice(0, at);
                input.setRangeText(`${before && !/[\s/_([-]$/.test(before) ? ' ' : ''}{${name}}`, at, input.selectionEnd ?? at, 'end');
                input.focus();
                input.dispatchEvent(new Event('input', { bubbles: true }));
            } else if (e.target.closest('[data-fn-apply]')) rename();
        });
        ws.on('file_names_progress', (m) => running(m.progress || m));
        ws.on('file_names_done', finished);
        onLanguageChange(() => render());
    }
    try {
        const s = await api.get('/api/maintenance/file-names/status');
        if (s?.running) running(s.progress || {});
    } catch {
        /* status is informational only */
    }
}
