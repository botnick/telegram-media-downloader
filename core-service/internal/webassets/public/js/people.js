// Settings → People: who else may look at the library, at which chats and
// until when. Each signs in with a link (or the code in it) made here.

import { api } from './api.js';
import { state, getGroupName } from './store.js';
import { escapeHtml, showToast, copyText } from './utils.js';
import { openSheet, confirmSheet } from './sheet.js';
import { cardHead, switchRow, fieldRow, button } from './setting-rows.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';

let card = null;
let people = null;
let failed = false;

const errMsg = (e) =>
    ({
        NAME: i18nT('people.err.name', 'Give a name.'),
        CHATS: i18nT('hooks.err.chats', 'Tick at least one chat.'),
        NO_PERSON: i18nT('people.err.gone', 'This person was removed in the meantime.'),
        TOO_MANY: i18nT('people.err.many', 'There are 200 people already. Remove one first.'),
    })[e?.data?.code] ||
    e?.data?.error ||
    i18nT('alerts.err.failed', 'Something went wrong.');

const pad = (n) => String(n).padStart(2, '0');
/** The day a date input shows, in the time zone of this browser. */
const dayOf = (ms) => {
    const d = new Date(ms);
    return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
};
/** The end of that day. */
const endOf = (day) => {
    const [y, m, d] = day.split('-').map(Number);
    return new Date(y, m - 1, d + 1).getTime() - 1;
};
const showDay = (ms) => new Date(ms).toLocaleDateString(document.documentElement.lang || undefined, { day: 'numeric', month: 'short', year: 'numeric' });

/** "2 hours ago", in the language of the page. */
function ago(ms) {
    const words = new Intl.RelativeTimeFormat(document.documentElement.lang || undefined, { numeric: 'auto' });
    const minutes = Math.round((Date.now() - ms) / 60000);
    if (minutes < 60) return words.format(-Math.max(minutes, 1), 'minute');
    if (minutes < 24 * 60) return words.format(-Math.round(minutes / 60), 'hour');
    return words.format(-Math.round(minutes / 1440), 'day');
}

function rowHelp(p) {
    const chats = p.chats.length === 1 ? getGroupName(p.chats[0], { fallback: i18nT('people.chat_one', '1 chat') }) : i18nTf('people.chats_n', { n: p.chats.length }, `${p.chats.length} chats`);
    const parts = [chats];
    const over = p.until && p.until <= Date.now();
    if (p.until && !over) parts.push(i18nTf('people.until_day', { day: showDay(p.until) }, `until ${showDay(p.until)}`));
    parts.push(p.lastSeen ? i18nTf('people.seen', { when: ago(p.lastSeen) }, `last here ${ago(p.lastSeen)}`) : i18nT('people.never', 'not here yet'));
    return `${escapeHtml(parts.join(' · '))}${over ? `<br><span class="hk-error">${escapeHtml(i18nTf('people.over', { day: showDay(p.until) }, `Ended on ${showDay(p.until)}`))}</span>` : ''}`;
}

function listHtml() {
    if (!people) return failed ? button('data-pe-reload', i18nT('alerts.reload', 'Could not load. Try again')) : `<p class="cd-help">${escapeHtml(i18nT('common.loading', 'Loading…'))}</p>`;
    return people
        .map(
            (p) => `<button type="button" class="hk-row${p.until && p.until <= Date.now() ? ' is-off' : ''}" data-pe-edit="${p.id}">
            <i class="ri-user-line" aria-hidden="true"></i>
            <span class="st-text"><span class="st-label" dir="auto">${escapeHtml(p.name)}</span><span class="st-help">${rowHelp(p)}</span></span>
            <i class="ri-arrow-right-s-line" aria-hidden="true"></i></button>`,
        )
        .join('');
}

function render() {
    if (!card) return;
    card.innerHTML = `${cardHead({
        icon: 'ri-group-line',
        title: i18nT('people.title', 'People'),
        subtitle: i18nT('people.subtitle', 'Let someone look at the files of chosen chats. They see nothing of the others and cannot change anything.'),
    })}
        <div class="st-list" data-pe-list>${listHtml()}</div>
        <button type="button" class="tg-btn-secondary st-button hk-add" data-pe-add>${escapeHtml(i18nT('hooks.add', 'Add'))}</button>`;
}

async function refresh() {
    try {
        people = (await api.get('/api/people')).people;
        failed = false;
    } catch {
        failed = !people;
    }
    const list = card?.querySelector('[data-pe-list]');
    if (list) list.innerHTML = listHtml();
}

function chatsHtml(chosen, filed) {
    const known = (state.groups || []).filter((g) => !g.peerId).map((g) => ({ id: String(g.id), name: g.name || String(g.id) }));
    // An imported chat has files but no settings.
    for (const g of filed) if (!known.some((k) => k.id === String(g.id))) known.push({ id: String(g.id), name: getGroupName(g.id, { fallback: g.name || String(g.id) }) });
    for (const id of chosen) if (!known.some((g) => g.id === id)) known.push({ id, name: getGroupName(id, { fallback: id }) });
    known.sort((a, b) => chosen.includes(b.id) - chosen.includes(a.id) || a.name.localeCompare(b.name));
    if (!known.length) return `<p class="cd-help">${escapeHtml(i18nT('people.no_chats', 'There are no chats yet. Add one first.'))}</p>`;
    const find = known.length > 8 ? `<input type="search" class="tg-input cd-input w-full" data-pe-find autocomplete="off" placeholder="${escapeHtml(i18nT('people.find', 'Find a chat'))}" aria-label="${escapeHtml(i18nT('people.find', 'Find a chat'))}">` : '';
    return `${find}<div class="hk-chats">${known.map((g) => `<label><input type="checkbox" value="${escapeHtml(g.id)}" ${chosen.includes(g.id) ? 'checked' : ''}><span dir="auto">${escapeHtml(g.name)}</span></label>`).join('')}</div>`;
}

async function edit(p) {
    const filed = await api.get('/api/downloads').catch(() => []);
    const form = document.createElement('form');
    form.className = 'aw-form au-form';
    form.noValidate = true;
    const today = dayOf(Date.now());
    form.innerHTML = `
        <div><label class="cd-label" for="pe-name">${escapeHtml(i18nT('apps.name', 'Name'))}</label>
            <input id="pe-name" type="text" maxlength="60" autocomplete="off" dir="auto" class="tg-input cd-input w-full" value="${escapeHtml(p?.name || '')}"></div>
        <section class="st-group" role="group" aria-labelledby="pe-chats"><h4 id="pe-chats">${escapeHtml(i18nT('people.sees', 'Sees the files of'))}</h4>${chatsHtml(p?.chats || [], filed)}</section>
        <section class="st-group"><div class="st-list">
            ${switchRow('data-pe-download', p ? p.download : true, i18nT('people.download', 'May download files'), { help: i18nT('people.download_help', 'Without it there is no download button. What someone sees they can still record.') })}
            ${fieldRow('pe-until', i18nT('people.until', 'Until'), `<input id="pe-until" type="date" class="tg-input st-field" ${p?.until ? `value="${dayOf(p.until)}"` : ''} min="${p?.until && dayOf(p.until) < today ? dayOf(p.until) : today}" aria-describedby="pe-until-help">`, { help: i18nT('people.until_help', 'Empty: no end') })}
        </div></section>
        <div class="aw-error hidden" role="alert" data-pe-error></div>
        ${p ? `<div class="pe-more">${button('data-pe-code', i18nT('people.new_link', 'New link'))}${button('data-pe-remove', i18nT('apps.remove', 'Remove'))}</div>` : ''}
        <div class="aw-footer"><button type="button" class="aw-cancel" data-pe-close>${escapeHtml(i18nT('common.cancel', 'Cancel'))}</button><button type="submit" class="tg-btn aw-primary">${escapeHtml(p ? i18nT('common.save', 'Save') : i18nT('apps.create', 'Create'))}</button></div>`;
    const handle = openSheet({ title: p ? p.name : i18nT('people.add', 'Add someone'), content: form, size: 'sm', onClose: refresh });
    if (!p) setTimeout(() => form.querySelector('#pe-name')?.focus(), 60);
    const say = (text) => {
        const box = form.querySelector('[data-pe-error]');
        box.textContent = text;
        box.classList.toggle('hidden', !text);
        if (text) box.scrollIntoView({ block: 'nearest' });
    };
    form.addEventListener('input', (e) => {
        if (!('peFind' in e.target.dataset)) return;
        const want = e.target.value.trim().toLocaleLowerCase();
        for (const row of form.querySelectorAll('.hk-chats label')) row.hidden = !row.textContent.toLocaleLowerCase().includes(want);
    });
    form.addEventListener('click', async (e) => {
        const d = e.target.closest('button')?.dataset;
        if (!d) return;
        if ('peClose' in d) handle.close();
        else if ('peCode' in d) {
            const ok = await confirmSheet({
                title: i18nTf('people.new_link_title', { name: p.name }, `Make a new link for ${p.name}?`),
                message: i18nT('people.new_link_body', 'The old one stops working and they are signed out everywhere.'),
                confirmLabel: i18nT('people.new_link', 'New link'),
            });
            if (!ok) return;
            try {
                const { code } = await api.post(`/api/people/${p.id}/code`, {});
                handle.close();
                showLink(p.name, code);
            } catch (err) {
                say(errMsg(err));
            }
        } else if ('peRemove' in d) {
            const ok = await confirmSheet({
                title: i18nTf('apps.remove_title', { name: p.name }, `Remove “${p.name}”?`),
                message: i18nT('people.remove_body', 'They are signed out at once and their link stops working.'),
                confirmLabel: i18nT('apps.remove', 'Remove'),
                danger: true,
            });
            if (!ok) return;
            try {
                await api.delete(`/api/people/${p.id}`);
                handle.close();
            } catch (err) {
                say(errMsg(err));
            }
        }
    });
    let busy = false;
    form.addEventListener('submit', async (e) => {
        e.preventDefault();
        if (busy) return;
        const day = form.querySelector('#pe-until').value;
        const body = {
            name: form.querySelector('#pe-name').value.trim(),
            chats: [...form.querySelectorAll('.hk-chats input:checked')].map((el) => el.value),
            download: form.querySelector('[data-pe-download]').checked,
            until: day ? endOf(day) : 0,
        };
        if (!body.name) return say(i18nT('people.err.name', 'Give a name.'));
        if (!body.chats.length) return say(i18nT('hooks.err.chats', 'Tick at least one chat.'));
        busy = true;
        form.querySelector('[type="submit"]').disabled = true;
        try {
            if (p) {
                await api.put(`/api/people/${p.id}`, body);
                showToast(i18nT('common.saved', 'Saved'), 'success', 1500);
                handle.close();
            } else {
                const { code } = await api.post('/api/people', body);
                handle.close();
                showLink(body.name, code);
            }
        } catch (err) {
            say(errMsg(err));
        } finally {
            busy = false;
            form.querySelector('[type="submit"]').disabled = false;
        }
    });
}

// An address only this network knows.
const atHome = () => /^(localhost|127\.|10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|169\.254\.|\[)|\.(local|lan|home)$/.test(location.hostname) || !location.hostname.includes('.');

/** The code is behind #, so it reaches no server and no log on the way. */
function showLink(name, code) {
    const link = `${location.origin}/login.html#${code}`;
    const line = (text, what) => `<div class="sp-command"><code tabindex="0">${escapeHtml(text)}</code>${button(`data-pe-copy="${what}"`, i18nT('common.copy', 'Copy'))}</div>`;
    const box = document.createElement('div');
    box.className = 'aw-form';
    box.innerHTML = `<p class="aw-lead">${escapeHtml(i18nTf('people.link', { name }, `Send this link to ${name}. Copy it now, it is not shown again.`))}</p>${line(link, 'link')}
        ${atHome() ? `<p class="cd-help">${escapeHtml(i18nT('people.at_home', 'This address works in your own network only. For someone outside, open this page at its public address and make a new link there.'))}</p>` : ''}
        <p class="cd-help">${escapeHtml(i18nT('people.code', 'Or they open your address and type this code instead of a password:'))}</p>${line(code, 'code')}
        <div class="aw-footer"><button type="button" class="tg-btn aw-primary" data-pe-close>${escapeHtml(i18nT('apps.done', 'Done'))}</button></div>`;
    const handle = openSheet({ title: name, content: box, size: 'sm' });
    box.addEventListener('click', async (e) => {
        const d = e.target.closest('button')?.dataset;
        if (!d) return;
        if ('peClose' in d) handle.close();
        else if (d.peCopy)
            (await copyText(d.peCopy === 'link' ? link : code))
                ? showToast(i18nT('maintenance.export.copied', 'Copied'), 'success', 1500)
                : showToast(i18nT('speech.copy_failed', 'Could not copy. Select the text instead.'), 'error');
    });
}

export async function init() {
    card = document.getElementById('settings-card-people');
    if (!card) return;
    if (!card.dataset.wired) {
        card.dataset.wired = '1';
        card.addEventListener('click', (e) => {
            const d = e.target.closest('button')?.dataset;
            if (!d) return;
            if ('peAdd' in d) edit(null);
            else if ('peReload' in d) refresh();
            else if (d.peEdit) edit(people.find((p) => p.id === Number(d.peEdit)));
        });
        onLanguageChange(render);
        render();
    }
    await refresh();
}
