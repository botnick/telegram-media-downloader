// Settings → Dashboard security → Passkeys: sign in with the fingerprint, face
// or PIN of a device (/api/auth/passkeys). A passkey belongs to one address.

import { api } from './api.js';
import { escapeHtml, showToast } from './utils.js';
import { openSheet, confirmSheet } from './sheet.js';
import { actionRow, button } from './setting-rows.js';
import { supported, make } from './passkey.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';

let box = null;
let data = null; // { passkeys, host }
let failed = false;

function errMsg(e) {
    if (e?.name === 'InvalidStateError') return i18nT('passkey.err.there', 'This device has a passkey for this address already.');
    if (e?.name === 'NotAllowedError' || e?.name === 'AbortError') return i18nT('passkey.err.stopped', 'It was cancelled, or took too long.');
    const text = {
        BAD_PASSWORD: i18nT('login.wrong', 'Invalid password'),
        TWO_STEP_REQUIRED: i18nT('login.code_lead', 'Enter the 6-digit code from your authenticator app.'),
        BAD_CODE: i18nT('twostep.err.code', 'Wrong code. Is the clock of your phone right?'),
        CODE_USED: i18nT('twostep.err.used', 'This code was already used. Wait for the next one.'),
        TOO_MANY_CODES: i18nT('twostep.err.many', 'Too many wrong codes. Try again in 15 minutes.'),
        NOT_STARTED: i18nT('twostep.err.expired', 'This took too long. Please start again.'),
        NO_PASSKEYS_HERE: i18nT('passkey.need', 'Open this page over HTTPS at an address with a name to use them.'),
        TOO_MANY: i18nT('passkey.err.many', 'There are 20 passkeys already. Remove one first.'),
    }[e?.data?.code];
    return text || e?.data?.error || e?.message || i18nT('alerts.err.failed', 'Something went wrong.');
}

const day = (ms) => new Date(ms).toLocaleDateString(document.documentElement.lang || undefined, { day: 'numeric', month: 'short', year: 'numeric' });

function render() {
    if (!box) return;
    const title = i18nT('passkey.title', 'Passkeys');
    if (!data) {
        box.innerHTML = actionRow(title, escapeHtml(failed ? '' : i18nT('common.loading', 'Loading…')), failed ? button('data-pk-reload', i18nT('alerts.reload', 'Could not load. Try again')) : '');
        return;
    }
    const help = supported()
        ? i18nT('passkey.help', 'Sign in with the fingerprint, face or PIN of your device. The password keeps working.')
        : i18nT('passkey.need', 'Open this page over HTTPS at an address with a name to use them.');
    box.innerHTML =
        actionRow(title, escapeHtml(help), supported() ? button('data-pk-add', i18nT('hooks.add', 'Add')) : '') +
        data.passkeys
            .map((k) => {
                const used = k.lastUsed ? i18nTf('passkey.used', { day: day(k.lastUsed) }, `last used ${day(k.lastUsed)}`) : i18nTf('passkey.made', { day: day(k.created) }, `made ${day(k.created)}`);
                const where = k.host === data.host ? '' : `${k.host} · `;
                return actionRow(k.name, escapeHtml(where + used), button(`data-pk-remove="${escapeHtml(k.id)}" aria-label="${escapeHtml(`${i18nT('apps.remove', 'Remove')}: ${k.name}`)}"`, i18nT('apps.remove', 'Remove')));
            })
            .join('');
}

async function refresh() {
    try {
        data = await api.get('/api/auth/passkeys');
        failed = false;
    } catch {
        failed = !data;
    }
    render();
}

/** What to call this device, until someone knows better. */
function deviceName() {
    const ua = navigator.userAgent;
    const system = [
        [/iPhone/, 'iPhone'],
        [/iPad/, 'iPad'],
        [/Android/, 'Android'],
        [/Mac OS X/, 'Mac'],
        [/Windows/, 'Windows'],
        [/CrOS/, 'Chromebook'],
        [/Linux/, 'Linux'],
    ].find(([re]) => re.test(ua))?.[1];
    return system || 'Passkey';
}

async function add() {
    const twoStep = await api.get('/api/auth/two-step').then((r) => r.enabled).catch(() => false);
    const form = document.createElement('form');
    form.className = 'aw-form';
    form.noValidate = true;
    const field = (id, label, attrs) => `<div><label class="cd-label" for="${id}">${escapeHtml(label)}</label><input id="${id}" class="tg-input cd-input w-full" required ${attrs}></div>`;
    form.innerHTML = `<p class="aw-lead">${escapeHtml(i18nT('passkey.lead', 'Your device then asks for your fingerprint, face or PIN.'))}</p>
        ${field('pk-name', i18nT('apps.name', 'Name'), `type="text" maxlength="60" autocomplete="off" value="${escapeHtml(deviceName())}"`)}
        ${field('pk-password', i18nT('twostep.password', 'Dashboard password'), 'type="password" autocomplete="current-password"')}
        ${twoStep ? field('pk-code', i18nT('twostep.any_code', 'Code from the app, or a recovery code'), 'type="text" autocapitalize="characters" autocomplete="one-time-code" maxlength="16" spellcheck="false"') : ''}
        <div class="aw-error hidden" role="alert" data-pk-error></div>
        <div class="aw-footer"><button type="button" class="aw-cancel" data-pk-close>${escapeHtml(i18nT('common.cancel', 'Cancel'))}</button><button type="submit" class="tg-btn aw-primary">${escapeHtml(i18nT('common.next', 'Next'))}</button></div>`;
    const handle = openSheet({ title: i18nT('passkey.add', 'Add a passkey'), content: form, size: 'sm', onClose: refresh });
    setTimeout(() => form.querySelector('#pk-password')?.focus(), 60);
    form.addEventListener('click', (e) => e.target.closest('[data-pk-close]') && handle.close());
    form.addEventListener('submit', async (e) => {
        e.preventDefault();
        const go = form.querySelector('[type="submit"]');
        const problem = form.querySelector('[data-pk-error]');
        if (go.disabled) return;
        const empty = [...form.querySelectorAll('input')].find((i) => !i.value.trim());
        if (empty) return empty.focus();
        go.disabled = true;
        problem.classList.add('hidden');
        try {
            const options = await api.post('/api/auth/passkeys/start', { password: form.querySelector('#pk-password').value, code: form.querySelector('#pk-code')?.value });
            const credential = await make(options);
            await api.post('/api/auth/passkeys', { name: form.querySelector('#pk-name').value, credential });
            showToast(i18nT('passkey.done', 'Passkey added'), 'success');
            handle.close();
        } catch (err) {
            problem.textContent = errMsg(err);
            problem.classList.remove('hidden');
        }
        go.disabled = false;
    });
}

async function remove(id) {
    const key = data.passkeys.find((k) => k.id === id);
    const ok = await confirmSheet({
        title: i18nTf('apps.remove_title', { name: key.name }, `Remove “${key.name}”?`),
        message: i18nT('passkey.remove_body', 'It no longer opens the dashboard. Delete it on the device too, or it is still offered there.'),
        confirmLabel: i18nT('apps.remove', 'Remove'),
        danger: true,
    });
    if (!ok) return;
    try {
        await api.delete(`/api/auth/passkeys/${encodeURIComponent(id)}`);
    } catch (e) {
        showToast(errMsg(e), 'error');
    }
    await refresh();
}

export async function init() {
    box = document.getElementById('passkeys');
    if (!box) return;
    if (!box.dataset.wired) {
        box.dataset.wired = '1';
        box.addEventListener('click', (e) => {
            const d = e.target.closest('button')?.dataset;
            if (!d) return;
            if ('pkAdd' in d) add();
            else if ('pkReload' in d) refresh();
            else if (d.pkRemove) remove(d.pkRemove);
        });
        onLanguageChange(render);
        render();
    }
    await refresh();
}
