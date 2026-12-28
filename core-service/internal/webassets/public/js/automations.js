// Settings → Automations: what happens by itself with files that match. The
// form shows what it is about while it is filled in, and says how many files
// it would handle at once before it is saved (POST /api/automations/preview).

import { api } from './api.js';
import { state, getGroupName } from './store.js';
import { escapeHtml, showToast, formatRelativeTime, formatBytes } from './utils.js';
import { openSheet, confirmSheet } from './sheet.js';
import { cardHead, switchRow, fieldRow, button } from './setting-rows.js';
import { splitWords } from './chat-rules.js';
import { createAlbum } from './albums.js';
import { getThumbUrl } from './media-url.js';
import { ws } from './ws.js';
import { t as i18nT, tf as i18nTf, onLanguageChange } from './i18n.js';

const MB = 1024 * 1024;
const num = (n) => Number(n || 0).toLocaleString();
const filesText = (n) => (n === 1 ? i18nT('albums.files_one', '1 file') : i18nTf('albums.files', { n: num(n) }, `${num(n)} files`));

let card = null;
let data = null; // { automations, heard, trashDays, people, pictures }
let albums = [];
let failed = false;

const blank = () => ({ name: '', enabled: true, existing: false, days: 0, when: { chats: [], types: [], words: [], notWords: [], minSize: 0, maxSize: 0, people: [], shows: '', alike: '' }, do: { album: 0, pin: false, forward: '', tell: false, trash: false } });

// What people start with. Each is an ordinary automation, filled in a little.
const STARTS = {
    album: { icon: 'ri-folder-image-line', title: () => i18nT('auto.start.album', 'Collect in an album'), help: () => i18nT('auto.start.album_help', 'Files with a word, a person or a thing in the picture'), open: ['album'] },
    forward: { icon: 'ri-share-forward-line', title: () => i18nT('auto.start.forward', 'Forward on Telegram'), help: () => i18nT('auto.start.forward_help', 'Send matching files on to another chat'), open: ['forward'] },
    tell: { icon: 'ri-notification-3-line', title: () => i18nT('auto.start.tell', 'Tell me'), help: () => i18nT('auto.start.tell_help', 'A message when something you wait for arrives'), set: { tell: true } },
    trash: { icon: 'ri-delete-bin-line', title: () => i18nT('auto.start.trash', 'Tidy up'), help: () => i18nT('auto.start.trash_help', 'Old files go to the trash after some days'), set: { trash: true }, days: 30 },
};
const TYPES = [
    ['', () => i18nT('auto.type.all', 'Everything')],
    ['photo', () => i18nT('group.filter.photos', 'Photos')],
    ['video', () => i18nT('group.filter.videos', 'Videos')],
    ['photo,video', () => i18nT('auto.type.media', 'Photos and videos')],
    ['audio', () => i18nT('auto.type.audio', 'Music and voice')],
    ['document', () => i18nT('auto.type.documents', 'Documents')],
];
const typeName = (types) => TYPES.find(([id]) => id === types.join(','))?.[1]() || types.join(', ');
const daysText = (n) => (!n ? i18nT('auto.at_once', 'At once') : n === 1 ? i18nT('auto.day', 'After 1 day') : i18nTf('auto.days', { n }, `After ${n} days`));

const iconOf = (r) => (r.do.trash ? STARTS.trash : r.do.forward ? STARTS.forward : r.do.album ? STARTS.album : r.do.pin ? { icon: 'ri-pushpin-line' } : STARTS.tell).icon;

function chatName(id) {
    if (id === 'me') return i18nT('group.fwd.saved_messages', 'Saved Messages');
    if (id === 'storage') return i18nT('group.fwd.storage', 'Telegram Downloader Storage');
    return getGroupName(id, { fallback: (state.allDialogs || []).find((d) => String(d.id) === id)?.name || id });
}

function doesText(r) {
    const parts = [];
    if (r.do.album) parts.push(i18nTf('auto.does.album', { name: albums.find((a) => a.id === r.do.album)?.name || '?' }, `to the album ${albums.find((a) => a.id === r.do.album)?.name || '?'}`));
    if (r.do.pin) parts.push(i18nT('auto.does.pin', 'pin'));
    if (r.do.forward) parts.push(i18nTf('auto.does.forward', { name: chatName(r.do.forward) }, `forward to ${chatName(r.do.forward)}`));
    if (r.do.trash) parts.push(i18nT('auto.does.trash', 'to the trash'));
    if (r.do.tell) parts.push(i18nT('auto.does.tell', 'tell me'));
    return (r.days ? `${daysText(r.days)}: ` : '') + parts.join(', ');
}

function problemText(r) {
    return {
        album: i18nT('auto.problem.album', 'Its album is gone. Choose another one.'),
        trash: i18nT('auto.problem.trash', 'It waits, because the trash is switched off.'),
        account: i18nT('auto.problem.account', 'It waits: choose the account that forwards on the page of the chat.'),
        people: i18nT('auto.problem.people', 'Nobody has the name it looks for any more.'),
        pictures: i18nT('auto.problem.pictures', 'It waits, because search by picture is not ready.'),
    }[r.problem];
}

function rowHelp(r) {
    const last = !r.enabled
        ? i18nT('hooks.off', 'switched off')
        : r.lastAt
          ? i18nTf('auto.handled', { files: filesText(r.handled), when: formatRelativeTime(r.lastAt) }, `${filesText(r.handled)}, last ${formatRelativeTime(r.lastAt)}`)
          : i18nT('auto.never', 'nothing yet');
    const problem = r.enabled && problemText(r);
    return `${escapeHtml(doesText(r))}<br>${problem ? `<span class="hk-error">${escapeHtml(problem)}</span>` : escapeHtml(last)}`;
}

function listHtml() {
    if (!data) return failed ? button('data-au-reload', i18nT('alerts.reload', 'Could not load. Try again')) : `<p class="cd-help">${escapeHtml(i18nT('common.loading', 'Loading…'))}</p>`;
    return data.automations
        .map(
            (r) => `<button type="button" class="hk-row${r.enabled ? '' : ' is-off'}" data-au-edit="${r.id}">
            <i class="${iconOf(r)}" aria-hidden="true"></i>
            <span class="st-text"><span class="st-label">${escapeHtml(r.name)}</span><span class="st-help">${rowHelp(r)}</span></span>
            <i class="ri-arrow-right-s-line" aria-hidden="true"></i></button>`,
        )
        .join('');
}

function render() {
    if (!card) return;
    card.innerHTML = `${cardHead({
        icon: 'ri-magic-line',
        title: i18nT('auto.title', 'Automations'),
        subtitle: i18nT('auto.subtitle', 'When a file like this arrives, do that: collect it, forward it, tell you, or clear it away later.'),
    })}
        <div class="st-list" data-au-list>${listHtml()}</div>
        <button type="button" class="tg-btn-secondary st-button hk-add" data-au-add>${escapeHtml(i18nT('hooks.add', 'Add'))}</button>`;
}

async function refresh() {
    try {
        const [list, all] = await Promise.all([api.get('/api/automations'), api.get('/api/albums')]);
        data = list;
        albums = (all.albums || []).filter((a) => !a.search);
        failed = false;
    } catch {
        failed = !data;
    }
    const list = card?.querySelector('[data-au-list]');
    if (list) list.innerHTML = listHtml();
}

function pickStart() {
    const box = document.createElement('div');
    box.innerHTML = Object.entries(STARTS)
        .map(
            ([id, s]) => `<button type="button" class="hk-row" data-au-start="${id}"><i class="${s.icon}" aria-hidden="true"></i>
            <span class="st-text"><span class="st-label">${escapeHtml(s.title())}</span><span class="st-help">${escapeHtml(s.help())}</span></span>
            <i class="ri-arrow-right-s-line" aria-hidden="true"></i></button>`,
        )
        .join('');
    const handle = openSheet({ title: i18nT('auto.what', 'What should happen?'), content: box, size: 'sm' });
    box.addEventListener('click', (e) => {
        const start = STARTS[e.target.closest('[data-au-start]')?.dataset.auStart];
        if (!start) return;
        handle.close();
        const r = blank();
        r.days = start.days || 0;
        Object.assign(r.do, start.set);
        edit(r, start.open || [], start.title());
    });
}

const options = (list, chosen) => list.map(([id, label]) => `<option value="${escapeHtml(String(id))}" ${String(id) === String(chosen) ? 'selected' : ''}>${escapeHtml(label)}</option>`).join('');

function chatsHtml(chats) {
    const known = (state.groups || []).map((g) => ({ id: String(g.id), name: g.name || String(g.id) }));
    for (const id of chats) if (!known.some((g) => g.id === id)) known.push({ id, name: chatName(id) });
    known.sort((a, b) => a.name.localeCompare(b.name));
    return known.map((g) => `<label><input type="checkbox" value="${escapeHtml(g.id)}" ${chats.includes(g.id) ? 'checked' : ''}><span>${escapeHtml(g.name)}</span></label>`).join('');
}

// Who can be chosen, and names that are gone but still chosen.
function peopleHtml(chosen) {
    const same = (a, b) => a.toLowerCase() === b.toLowerCase();
    const names = [...data.people, ...chosen.filter((n) => !data.people.some((p) => same(p, n)))].sort((a, b) => a.localeCompare(b));
    return names.map((n) => `<label><input type="checkbox" value="${escapeHtml(n)}" ${chosen.some((c) => same(c, n)) ? 'checked' : ''}><span>${escapeHtml(n)}</span></label>`).join('');
}

function albumOptions(chosen) {
    return options([['', i18nT('auto.choose', 'Choose…')], ...albums.map((a) => [a.id, a.name]), ['new', i18nT('auto.new_album', 'New album…')]], chosen || '');
}

function forwardOptions(chosen) {
    const dialogs = (state.allDialogs || []).map((d) => [String(d.id), getGroupName(d.id, { fallback: d.name || d.title || String(d.id) })]);
    const list = [['', i18nT('auto.choose', 'Choose…')], ['me', chatName('me')], ['storage', chatName('storage')], ...dialogs];
    if (chosen && !list.some(([id]) => id === chosen)) list.push([chosen, chatName(chosen)]);
    return options(list, chosen);
}

function edit(r, open = [], fallbackName = '') {
    const form = document.createElement('form');
    form.className = 'aw-form au-form';
    form.noValidate = true;
    const people = r.when.people || [];
    const shows = r.when.shows || '';
    const types = TYPES.map(([id, label]) => [id, label()]);
    const chosenTypes = r.when.types.join(',');
    if (!types.some(([id]) => id === chosenTypes)) types.push([chosenTypes, chosenTypes]);
    const days = [...new Set([0, 1, 7, 30, 90, 180, 365, r.days])].sort((a, b) => a - b).map((n) => [n, daysText(n)]);
    const size = (v) => (v ? String(Math.round((v / MB) * 100) / 100) : '');
    const word = (id, label, list, example) => `<div><label class="cd-label" for="${id}">${escapeHtml(label)}</label>
            <input id="${id}" type="text" class="tg-input cd-input w-full" autocomplete="off" autocapitalize="off" spellcheck="false" dir="auto" value="${escapeHtml(list.join(', '))}" placeholder="${escapeHtml(example)}" aria-describedby="au-words-help"></div>`;
    const sizeInput = (id, value, label) => `<input id="${id}" type="number" min="0" step="any" inputmode="decimal" class="tg-input st-field st-field--short" value="${size(value)}" placeholder="${escapeHtml(label)}" aria-label="${escapeHtml(`${i18nT('chat.rules.size', 'Size (MB)')}: ${label}`)}">`;
    form.innerHTML = `
        <section class="st-group"><h4>${escapeHtml(i18nT('auto.when', 'Which files'))}</h4>
            <div class="st-list">
                ${fieldRow('au-chats', i18nT('auto.chats', 'From'), `<select id="au-chats" class="tg-input st-field">${options([['all', i18nT('hooks.all_chats', 'All chats')], ['some', i18nT('hooks.some_chats', 'Chosen chats only')]], r.when.chats.length ? 'some' : 'all')}</select>`)}
                <div class="hk-chats" ${r.when.chats.length ? '' : 'hidden'}>${chatsHtml(r.when.chats)}</div>
                ${fieldRow('au-types', i18nT('auto.types', 'Kind'), `<select id="au-types" class="tg-input st-field">${options(types, chosenTypes)}</select>`)}
                <div class="st-row st-row--field"><span class="st-text"><span class="st-label">${escapeHtml(i18nT('chat.rules.size', 'Size (MB)'))}</span></span>
                    <span class="au-size">${sizeInput('au-min', r.when.minSize, i18nT('chat.rules.from', 'From'))}<span aria-hidden="true">–</span>${sizeInput('au-max', r.when.maxSize, i18nT('chat.rules.to', 'To'))}</span></div>
            </div>
            <div class="st-list">
                ${
                    data.people.length || people.length
                        ? `${fieldRow('au-people', i18nT('auto.people', 'Who is in the picture'), `<select id="au-people" class="tg-input st-field">${options([['all', i18nT('auto.people.any', 'Does not matter')], ['some', i18nT('auto.people.some', 'One of these people')]], people.length ? 'some' : 'all')}</select>`)}
                <div class="hk-chats au-who" ${people.length ? '' : 'hidden'}>${peopleHtml(people)}</div>`
                        : ''
                }
            </div>
            <div><label class="cd-label" for="au-shows">${escapeHtml(i18nT('auto.shows', 'What the picture shows'))}</label>
                <input id="au-shows" type="text" maxlength="200" class="tg-input cd-input w-full" autocomplete="off" dir="auto" value="${escapeHtml(shows)}" placeholder="${escapeHtml(i18nT('auto.shows_example', 'a receipt on a table'))}" aria-describedby="au-shows-help" ${data.pictures || shows ? '' : 'disabled'}></div>
            <p class="cd-help" id="au-shows-help">${escapeHtml(data.pictures ? i18nT('auto.shows_help', 'One thing, in your own words. Photos and videos count once the server has looked at them.') : i18nT('auto.shows_off', 'Switch on Search by picture in the settings to use this.'))}</p>
            <div class="st-list" data-au-alike>${fieldRow('au-alike', i18nT('auto.alike', 'How well it must fit'), `<select id="au-alike" class="tg-input st-field">${options([['less', i18nT('auto.alike.less', 'Roughly')], ['', i18nT('auto.alike.normal', 'Normal')], ['more', i18nT('auto.alike.more', 'Very well')]], r.when.alike || '')}</select>`)}</div>
            ${word('au-words', i18nT('chat.rules.words', 'Only with one of these words'), r.when.words, i18nT('auto.words_example', 'invoice, .pdf, #recipe'))}
            ${word('au-not', i18nT('chat.rules.not_words', 'Skip with one of these words'), r.when.notWords, i18nT('chat.rules.not_words_example', 'trailer, sample'))}
            <p class="cd-help" id="au-words-help">${escapeHtml(i18nT('auto.words_help', 'Looks in file names and captions, and in speech and text in pictures where that is switched on. Put a comma between words.'))}</p>
        </section>
        <section class="st-group"><h4>${escapeHtml(i18nT('auto.do', 'Do this'))}</h4>
            <div class="st-list">
                ${fieldRow('au-days', i18nT('auto.wait', 'When'), `<select id="au-days" class="tg-input st-field" aria-describedby="au-days-help">${options(days, r.days)}</select>`, { help: i18nT('auto.wait_help', 'Counted from the download') })}
                <div data-au-keep>
                    ${switchRow('data-au="album"', !!r.do.album || open.includes('album'), i18nT('auto.do.album', 'Put it into an album'))}
                    <div class="au-more" data-au-for="album"><select id="au-album" class="tg-input st-field w-full" aria-label="${escapeHtml(i18nT('auto.do.album', 'Put it into an album'))}">${albumOptions(r.do.album)}</select></div>
                    ${switchRow('data-au="pin"', r.do.pin, i18nT('auto.do.pin', 'Pin it'))}
                    ${switchRow('data-au="forward"', !!r.do.forward || open.includes('forward'), i18nT('auto.do.forward', 'Forward it'))}
                    <div class="au-more" data-au-for="forward"><select id="au-forward" class="tg-input st-field w-full" aria-label="${escapeHtml(i18nT('group.fwd.destination', 'Destination'))}">${forwardOptions(r.do.forward)}</select></div>
                </div>
                ${switchRow('data-au="trash"', r.do.trash, i18nT('auto.do.trash', 'Move it to the trash'), {
                    help: data.trashDays
                        ? i18nTf('auto.do.trash_help', { n: data.trashDays }, `You can bring it back for ${data.trashDays} days. Pinned files stay.`)
                        : i18nT('auto.do.trash_off', 'The trash is switched off in the settings.'),
                    disabled: !data.trashDays && !r.do.trash,
                })}
                ${switchRow('data-au="tell"', r.do.tell, i18nT('auto.do.tell', 'Tell me'), { help: data.heard ? i18nT('auto.do.tell_help', 'Through your bot and the apps you connected') : i18nT('auto.do.tell_none', 'Connect a Telegram bot or another app in the settings first.') })}
            </div>
        </section>
        <section class="st-group">
            <div class="st-list">
                ${switchRow('data-au-existing', r.existing, i18nT('auto.existing', 'Also for the files that are here already'))}
                ${r.id ? switchRow('data-au-enabled', r.enabled, i18nT('hooks.enabled', 'Switched on')) : ''}
            </div>
            <div><label class="cd-label" for="au-name">${escapeHtml(i18nT('apps.name', 'Name'))}</label>
                <input id="au-name" type="text" maxlength="60" class="tg-input cd-input w-full" autocomplete="off" value="${escapeHtml(r.name)}" placeholder="${escapeHtml(fallbackName || r.name)}"></div>
        </section>
        <div class="au-preview" aria-live="polite" data-au-preview></div>
        <div class="aw-error hidden" role="alert" data-au-error></div>
        <div class="aw-footer">
            ${r.id ? `<button type="button" class="aw-cancel hk-remove" data-au-remove>${escapeHtml(i18nT('apps.remove', 'Remove'))}</button>` : `<button type="button" class="aw-cancel" data-au-close>${escapeHtml(i18nT('common.cancel', 'Cancel'))}</button>`}
            <button type="submit" class="tg-btn aw-primary">${escapeHtml(i18nT('common.save', 'Save'))}</button></div>`;
    let timer = 0;
    let seq = 0;
    let closed = false;
    const handle = openSheet({
        title: r.id ? r.name : fallbackName,
        content: form,
        size: 'md',
        onClose: () => {
            closed = true;
            clearTimeout(timer);
            refresh();
        },
    });
    const $ = (selector) => form.querySelector(selector);
    const on = (name) => $(`[data-au="${name}"]`).checked;
    const say = (text) => {
        const box = $('[data-au-error]');
        box.textContent = text;
        box.classList.toggle('hidden', !text);
        if (text) box.scrollIntoView({ block: 'nearest' });
    };
    const values = () => {
        const mb = (id) => Math.max(0, Math.round((Number($(id).value) || 0) * MB));
        const trash = on('trash');
        const body = {
            name: $('#au-name').value.trim() || $('#au-name').placeholder,
            enabled: $('[data-au-enabled]')?.checked ?? true,
            existing: $('[data-au-existing]').checked,
            days: Number($('#au-days').value),
            when: {
                chats: $('#au-chats').value === 'some' ? [...form.querySelectorAll('.hk-chats:not(.au-who) input:checked')].map((el) => el.value) : [],
                types: $('#au-types').value.split(',').filter(Boolean),
                words: splitWords($('#au-words').value),
                notWords: splitWords($('#au-not').value),
                minSize: mb('#au-min'),
                maxSize: mb('#au-max'),
                people: $('#au-people')?.value === 'some' ? [...form.querySelectorAll('.au-who input:checked')].map((el) => el.value) : [],
                shows: $('#au-shows').value.trim(),
                alike: $('#au-alike').value,
            },
            do: {
                album: !trash && on('album') ? Number($('#au-album').value) || 0 : 0,
                pin: !trash && on('pin'),
                forward: !trash && on('forward') ? $('#au-forward').value : '',
                tell: on('tell'),
                trash,
            },
        };
        if (r.id) body.id = r.id;
        return body;
    };
    // What is missing or cannot be, '' when it can be saved.
    const problem = (body) => {
        if ($('#au-chats').value === 'some' && !body.when.chats.length) return i18nT('hooks.err.chats', 'Tick at least one chat.');
        if ($('#au-people')?.value === 'some' && !body.when.people.length) return i18nT('auto.err.people', 'Tick at least one person.');
        if (body.when.maxSize && body.when.minSize > body.when.maxSize) return i18nT('auto.err.size', 'The first size is larger than the second one.');
        if (body.do.trash) return '';
        if (on('album') && !body.do.album) return i18nT('auto.err.album', 'Choose the album.');
        if (on('forward') && !body.do.forward) return i18nT('auto.err.forward', 'Choose the chat to forward to.');
        if (!Object.values(body.do).some(Boolean)) return i18nT('auto.err.nothing', 'Choose what to do with the files.');
        return '';
    };
    const sync = () => {
        $('.hk-chats:not(.au-who)').hidden = $('#au-chats').value !== 'some';
        if ($('#au-people')) $('.au-who').hidden = $('#au-people').value !== 'some';
        $('[data-au-alike]').hidden = !$('#au-shows').value.trim();
        $('[data-au-keep]').hidden = on('trash');
        // A name of its own, so that several are easy to tell apart.
        const album = !on('trash') && on('album') && albums.find((a) => a.id === Number($('#au-album').value));
        const about = album ? album.name : $('#au-shows').value.trim() || splitWords($('#au-words').value)[0] || form.querySelector('.au-who:not([hidden]) input:checked')?.value;
        $('#au-name').placeholder = [r.id ? r.name : fallbackName, r.id ? '' : about].filter(Boolean).join(': ').slice(0, 60);
        for (const more of form.querySelectorAll('[data-au-for]')) more.hidden = !on(more.dataset.auFor);
    };
    const preview = async () => {
        const mine = ++seq;
        const body = values();
        const box = $('[data-au-preview]');
        if (body.when.maxSize && body.when.minSize > body.when.maxSize) return (box.innerHTML = '');
        if (!Object.values(body.do).some(Boolean)) body.do.tell = true;
        let seen;
        try {
            seen = await api.post('/api/automations/preview', body);
        } catch {
            seen = null;
        }
        if (mine !== seq || closed) return;
        if (!seen) return (box.innerHTML = '');
        const text = seen.total
            ? i18nTf('auto.matches', { files: filesText(seen.total), size: formatBytes(seen.bytes) }, `Fits ${filesText(seen.total)} of your library (${formatBytes(seen.bytes)})`)
            : i18nT('auto.matches_none', 'Nothing in your library fits yet');
        box.innerHTML = `<p class="au-found">${escapeHtml(text)}</p>
            ${seen.files.length ? `<div class="au-files">${seen.files.map((f) => `<span title="${escapeHtml(f.name)}"><i class="${{ audio: 'ri-music-2-line', document: 'ri-file-text-line' }[f.type] || 'ri-image-line'}" aria-hidden="true"></i><img loading="lazy" decoding="async" alt="" src="${escapeHtml(getThumbUrl({ id: f.id }, 160))}"></span>`).join('')}</div>` : ''}`;
        for (const img of box.querySelectorAll('img')) img.addEventListener('error', () => img.remove(), { once: true });
    };
    const later = () => {
        clearTimeout(timer);
        timer = setTimeout(preview, 400);
    };
    form.addEventListener('input', (e) => {
        if (e.target.id === 'au-shows') sync();
        if (e.target.id !== 'au-name') later();
    });
    form.addEventListener('change', async (e) => {
        sync();
        say('');
        if (e.target.id === 'au-album' && e.target.value === 'new') {
            e.target.value = '';
            const made = await createAlbum({ name: $('#au-name').value.trim() });
            if (made) {
                albums.push({ id: made.id, name: made.name });
                e.target.innerHTML = albumOptions(made.id);
                sync();
            }
        }
    });
    form.addEventListener('click', (e) => {
        const d = e.target.closest('button')?.dataset;
        if (!d) return;
        if ('auClose' in d) handle.close();
        else if ('auRemove' in d) remove(r, handle);
    });
    let busy = false;
    form.addEventListener('submit', async (e) => {
        e.preventDefault();
        if (busy) return;
        const body = values();
        const wrong = problem(body);
        say(wrong);
        if (wrong) return;
        busy = true;
        $('[type="submit"]').disabled = true;
        try {
            if (body.enabled) {
                const { now } = await api.post('/api/automations/preview', body);
                if (now && !(await confirmNow(body, now))) return;
            }
            await (r.id ? api.put(`/api/automations/${r.id}`, body) : api.post('/api/automations', body));
            showToast(i18nT('common.saved', 'Saved'), 'success', 1500);
            handle.close();
        } catch (err) {
            const code = err?.data?.code;
            say(
                code === 'TRASH_OFF'
                    ? i18nT('auto.do.trash_off', 'The trash is switched off in the settings.')
                    : code === 'TOO_MANY'
                      ? i18nT('auto.err.many', 'There are 50 already. Remove one first.')
                      : err?.data?.error || i18nT('alerts.err.failed', 'Something went wrong.'),
            );
        } finally {
            busy = false;
            $('[type="submit"]').disabled = false;
        }
    });
    sync();
    preview();
    if (!state.allDialogs) {
        api.get('/api/dialogs')
            .then((all) => {
                state.allDialogs = all.dialogs || [];
                const select = $('#au-forward');
                select.innerHTML = forwardOptions(select.value);
            })
            .catch(() => {});
    }
}

function confirmNow(body, n) {
    const files = filesText(n);
    return confirmSheet({
        title: body.do.trash
            ? i18nTf('auto.now.trash', { files }, `Move ${files} to the trash now?`)
            : body.do.forward
              ? i18nTf('auto.now.forward', { files, name: chatName(body.do.forward) }, `Forward ${files} to ${chatName(body.do.forward)} now?`)
              : i18nTf('auto.now.other', { files }, `Do this with ${files} now?`),
        message: body.do.trash
            ? i18nTf('auto.now.trash_body', { n: data.trashDays }, `They are in your library already. You can bring them back from the trash for ${data.trashDays} days.`)
            : i18nT('auto.now.body', 'They are in your library already. New files follow by themselves.'),
        confirmLabel: i18nT('auto.now.yes', 'Yes, start'),
        danger: body.do.trash,
    });
}

async function remove(r, handle) {
    const ok = await confirmSheet({
        title: i18nTf('apps.remove_title', { name: r.name }, `Remove “${r.name}”?`),
        message: i18nT('auto.remove_body', 'What it did so far stays as it is.'),
        confirmLabel: i18nT('apps.remove', 'Remove'),
        danger: true,
    });
    if (!ok) return;
    try {
        await api.delete(`/api/automations/${r.id}`);
        handle.close();
    } catch (e) {
        showToast(e?.data?.error || i18nT('alerts.err.failed', 'Something went wrong.'), 'error');
    }
}

export async function init() {
    card = document.getElementById('settings-card-automations');
    if (!card) return;
    if (!card.dataset.wired) {
        card.dataset.wired = '1';
        card.addEventListener('click', (e) => {
            const d = e.target.closest('button')?.dataset;
            if (!d) return;
            if ('auAdd' in d) data && pickStart();
            else if ('auReload' in d) refresh();
            else if (d.auEdit) edit(data.automations.find((r) => r.id === Number(d.auEdit)));
        });
        ws.on('automations', refresh);
        onLanguageChange(render);
        render();
    }
    await refresh();
}
