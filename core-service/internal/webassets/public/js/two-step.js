// Settings → Dashboard security → Two-step sign-in: after the password, a code
// from an authenticator app (/api/auth/two-step*). Everything happens in one
// sheet: password → QR code → recovery codes.

import { api } from './api.js';
import { escapeHtml, showToast, copyText } from './utils.js';
import { openSheet } from './sheet.js';
import { actionRow, button } from './setting-rows.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';

let box = null;
let status = null;
let failed = false;

const LOW = 3; // recovery codes left from which the row says so

function errMsg(e) {
    const text = {
        BAD_PASSWORD: i18nT('login.wrong', 'Invalid password'),
        BAD_CODE: i18nT('twostep.err.code', 'Wrong code. Is the clock of your phone right?'),
        CODE_USED: i18nT('twostep.err.used', 'This code was already used. Wait for the next one.'),
        TOO_MANY_CODES: i18nT('twostep.err.many', 'Too many wrong codes. Try again in 15 minutes.'),
        NOT_STARTED: i18nT('twostep.err.expired', 'This took too long. Please start again.'),
    }[e?.data?.code];
    return text || e?.data?.error || e?.message || i18nT('alerts.err.failed', 'Something went wrong.');
}

function render() {
    if (!box) return;
    const title = i18nT('twostep.title', 'Two-step sign-in');
    if (!status) {
        box.innerHTML = actionRow(title, escapeHtml(failed ? '' : i18nT('common.loading', 'Loading…')), failed ? button('data-ts-reload', i18nT('alerts.reload', 'Could not load. Try again')) : '');
        return;
    }
    if (!status.enabled) {
        box.innerHTML = actionRow(title, escapeHtml(i18nT('twostep.off_help', 'A code from your phone is asked for after the password. Someone who knows the password still cannot get in.')), button('data-ts-on', i18nT('twostep.set_up', 'Set up')));
        return;
    }
    const left = i18nTf('twostep.left', { n: status.recoveryLeft }, `Recovery codes left: ${status.recoveryLeft}`);
    const help = `<span class="ts-on"><i class="ri-shield-check-line" aria-hidden="true"></i>${escapeHtml(i18nT('twostep.on', 'On'))}</span> · <span class="${status.recoveryLeft <= LOW ? 'ts-low' : ''}">${escapeHtml(left)}</span>`;
    box.innerHTML = actionRow(title, help, button('data-ts-codes', i18nT('twostep.new_codes', 'New recovery codes')) + button('data-ts-off', i18nT('speech.off', 'Turn off')));
}

async function refresh() {
    try {
        status = await api.get('/api/auth/two-step');
        failed = false;
    } catch {
        failed = !status;
    }
    render();
}

const footer = (label, cls = 'tg-btn aw-primary') =>
    `<div class="aw-footer"><button type="button" class="aw-cancel" data-ts-close>${escapeHtml(i18nT('common.cancel', 'Cancel'))}</button><button type="submit" class="${cls}">${escapeHtml(label)}</button></div>`;
const error = '<div class="aw-error hidden" role="alert" data-ts-error></div>';
const passwordField = () => `<div><label class="cd-label" for="ts-password">${escapeHtml(i18nT('twostep.password', 'Dashboard password'))}</label>
    <input id="ts-password" type="password" autocomplete="current-password" required class="tg-input cd-input w-full"></div>`;
const codeField = (label, any) => `<div><label class="cd-label" for="ts-code">${escapeHtml(label)}</label>
    <input id="ts-code" type="text" ${any ? 'autocapitalize="characters"' : 'inputmode="numeric"'} autocomplete="one-time-code" maxlength="16" spellcheck="false" required class="tg-input cd-input w-full ts-code"></div>`;

/** A sheet with one form at a time; `step` shows the next one. */
function wizard(title) {
    const form = document.createElement('form');
    form.className = 'aw-form';
    form.noValidate = true;
    const handle = openSheet({ title, content: form, size: 'sm', onClose: refresh });
    let submit = null;
    form.addEventListener('click', (e) => {
        if (e.target.closest('[data-ts-close]')) handle.close();
    });
    form.addEventListener('submit', async (e) => {
        e.preventDefault();
        const go = form.querySelector('[type="submit"]');
        const problem = form.querySelector('[data-ts-error]');
        if (!submit || go.disabled) return;
        const empty = [...form.querySelectorAll('input[required]')].find((i) => !i.value.trim());
        if (empty) return empty.focus();
        go.disabled = true;
        problem.classList.add('hidden');
        try {
            await submit((id) => form.querySelector(id).value);
        } catch (err) {
            problem.textContent = errMsg(err);
            problem.classList.remove('hidden');
            const field = form.querySelector(err?.data?.code === 'BAD_PASSWORD' ? '#ts-password' : '#ts-code') || form.querySelector('input');
            field?.focus();
            field?.select();
        }
        if (go.isConnected) go.disabled = false;
    });
    const step = (html, onSubmit) => {
        form.innerHTML = html;
        submit = onSubmit;
        setTimeout(() => form.querySelector('input, [data-ts-first]')?.focus(), 60);
    };
    return { form, handle, step };
}

/** The last step of setting up and of new codes. */
function showCodes(w, codes, lead) {
    const text = `${i18nT('twostep.file_title', 'Recovery codes for Telegram Downloader')} (${location.host})\n\n${codes.join('\n')}\n`;
    w.step(
        `<p class="aw-lead">${escapeHtml(lead)}</p>
        <ol class="ts-codes">${codes.map((c) => `<li>${escapeHtml(c)}</li>`).join('')}</ol>
        <div class="ts-keep">${button('data-ts-copy', i18nT('common.copy', 'Copy'))}<a class="tg-btn-secondary st-button" download="tgdl-recovery-codes.txt" href="data:text/plain;charset=utf-8,${encodeURIComponent(text)}">${escapeHtml(i18nT('twostep.download', 'Download'))}</a></div>
        ${error}<div class="aw-footer"><button type="submit" class="tg-btn aw-primary" data-ts-first>${escapeHtml(i18nT('twostep.saved', 'I have kept them'))}</button></div>`,
        async () => w.handle.close(),
    );
    w.form.querySelector('[data-ts-copy]').addEventListener('click', async () => {
        (await copyText(text)) ? showToast(i18nT('maintenance.export.copied', 'Copied'), 'success', 1500) : showToast(i18nT('speech.copy_failed', 'Could not copy. Select the text instead.'), 'error');
    });
}

function setUp() {
    const w = wizard(i18nT('twostep.title', 'Two-step sign-in'));
    w.step(`<p class="aw-lead">${escapeHtml(i18nT('twostep.start', 'You need an authenticator app on your phone, such as Google Authenticator, Aegis, 2FAS, or Passwords on an iPhone.'))}</p>${passwordField()}${error}${footer(i18nT('common.next', 'Next'))}`, async (value) => {
        const r = await api.post('/api/auth/two-step/start', { password: value('#ts-password') });
        w.step(
            `<p class="aw-lead">${escapeHtml(i18nT('twostep.scan', 'Scan this with the app, then enter the code it shows.'))}</p>
            <div class="aw-qr"><img src="${escapeHtml(r.qrImage)}" width="200" height="200" alt="${escapeHtml(i18nT('twostep.qr', 'QR code for the authenticator app'))}"></div>
            <p class="ts-links"><a class="sp-link" href="${escapeHtml(r.uri)}">${escapeHtml(i18nT('twostep.open', 'Open the app on this device'))}</a><button type="button" class="cr-link" data-ts-key>${escapeHtml(i18nT('twostep.copy_key', 'Copy the key instead'))}</button></p>
            ${codeField(i18nT('twostep.code', 'Code from the app'))}${error}${footer(i18nT('speech.start', 'Turn on'))}`,
            async (value2) => {
                const done = await api.post('/api/auth/two-step/confirm', { code: value2('#ts-code') });
                showCodes(w, done.recoveryCodes, i18nT('twostep.keep', 'It is on. Keep these codes somewhere other than your phone: each one lets you in once if the phone is lost. They are not shown again.'));
            },
        );
        w.form.querySelector('[data-ts-key]').addEventListener('click', async () => {
            (await copyText(r.secret)) ? showToast(i18nT('maintenance.export.copied', 'Copied'), 'success', 1500) : showToast(r.secret, 'info', 20000);
        });
    });
}

const both = (label, cls) => `${passwordField()}${codeField(i18nT('twostep.any_code', 'Code from the app, or a recovery code'), true)}${error}${footer(label, cls)}`;

function newCodes() {
    const w = wizard(i18nT('twostep.new_codes', 'New recovery codes'));
    w.step(`<p class="aw-lead">${escapeHtml(i18nT('twostep.new_help', 'The old codes stop working.'))}</p>${both(i18nT('common.next', 'Next'))}`, async (value) => {
        const r = await api.post('/api/auth/two-step/recovery-codes', { password: value('#ts-password'), code: value('#ts-code') });
        showCodes(w, r.recoveryCodes, i18nT('twostep.keep_new', 'Keep these codes somewhere other than your phone. Each one works once. They are not shown again.'));
    });
}

function turnOff() {
    const w = wizard(i18nT('twostep.off_title', 'Turn off two-step sign-in?'));
    w.step(`<p class="aw-lead">${escapeHtml(i18nT('twostep.off_body', 'The password alone is then enough to get in.'))}</p>${both(i18nT('speech.off', 'Turn off'), 'tg-btn aw-primary ts-danger')}`, async (value) => {
        await api.post('/api/auth/two-step/off', { password: value('#ts-password'), code: value('#ts-code') });
        showToast(i18nT('twostep.off_done', 'Two-step sign-in is off'), 'success');
        w.handle.close();
    });
}

export async function init() {
    box = document.getElementById('two-step');
    if (!box) return;
    if (!box.dataset.wired) {
        box.dataset.wired = '1';
        box.addEventListener('click', (e) => {
            const d = e.target.closest('button')?.dataset;
            if (!d) return;
            if ('tsOn' in d) setUp();
            else if ('tsCodes' in d) newCodes();
            else if ('tsOff' in d) turnOff();
            else if ('tsReload' in d) refresh();
        });
        onLanguageChange(() => render());
        render();
    }
    await refresh();
}
