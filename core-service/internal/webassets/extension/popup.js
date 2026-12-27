/* global tgdlText, tgdlClient */
const $ = (id) => document.getElementById(id);
const t = tgdlText;
document.documentElement.lang = navigator.language;
$('help').textContent = t('help');
$('paste').placeholder = $('paste').ariaLabel = t('paste');
$('go').textContent = t('go');
$('link').placeholder = $('link').ariaLabel = t('link');
$('send').textContent = t('send');
$('off').textContent = t('disconnect');
$('unsent').textContent = t('unsent');

function say(text, kind = '') {
    $('message').textContent = text;
    $('message').className = kind;
}

async function show() {
    const { connection } = await chrome.storage.local.get('connection');
    $('connect').hidden = !!connection;
    $('save').hidden = $('off').hidden = $('unsent').hidden = !connection;
    $('title').textContent = connection ? t('connected', { host: new URL(connection.server).host }) : t('connect');
    if (!connection) return $('paste').focus();
    // The post that is open, when the page is one.
    const [tab] = await chrome.tabs.query({ active: true, currentWindow: true }).catch(() => []);
    if (/^https:\/\/(t\.me|telegram\.(me|dog))\/.+\/\d+/.test(tab?.url || '')) $('link').value = tab.url;
    // The dashboard shows it, behind its own login: the connection may only save.
    const chat = tab?.url?.match(/^https:\/\/web\.telegram\.org\/.*#(-?\d+)/)?.[1];
    $('unsent').href = `${connection.server}/#/unsent${chat ? `/${chat}` : ''}`;
    $('link').focus();
    $('link').select();
}

$('connect').addEventListener('submit', async (e) => {
    e.preventDefault();
    const connection = tgdlClient.parse($('paste').value);
    if (!connection) return say(t('BAD_PASTE'), 'bad');
    // Only this one address, and the question must follow the click directly.
    const allowed = chrome.permissions.request({ origins: [`${new URL(connection.server).origin.replace(/:\d+$/, '')}/*`] });
    // The question may close this window; what was pasted must survive it.
    await chrome.storage.local.set({ pending: connection });
    if (!(await allowed.catch(() => false))) return say(t('NO_ACCESS'), 'bad');
    await finish(connection);
});

async function finish(connection) {
    $('go').disabled = true;
    const { connection: before } = await chrome.storage.local.get('connection');
    await chrome.storage.local.set({ connection });
    await chrome.storage.local.remove('pending');
    const result = await chrome.runtime.sendMessage({ type: 'ping' });
    $('go').disabled = false;
    if (!result?.ok) {
        before ? await chrome.storage.local.set({ connection: before }) : await chrome.storage.local.remove('connection');
        return say(t(result?.code || 'OFFLINE'), 'bad');
    }
    $('paste').value = '';
    say('');
    show();
}

$('save').addEventListener('submit', async (e) => {
    e.preventDefault();
    $('send').disabled = true;
    say(t('saving'));
    const result = await chrome.runtime.sendMessage({ type: 'save', post: { url: $('link').value } });
    $('send').disabled = false;
    result?.ok ? say(`${t(result.queued.length ? 'queued' : 'have')} · ${result.name}`, 'good') : say(t(result?.code || 'FAILED'), 'bad');
});

$('off').addEventListener('click', async () => {
    const { connection } = await chrome.storage.local.get('connection');
    await chrome.storage.local.remove('connection');
    chrome.permissions.remove({ origins: [`${new URL(connection.server).origin.replace(/:\d+$/, '')}/*`] }).catch(() => {});
    say('');
    show();
});

(async () => {
    const { pending } = await chrome.storage.local.get('pending');
    await show();
    if (pending && (await chrome.permissions.contains({ origins: [`${new URL(pending.server).origin.replace(/:\d+$/, '')}/*`] }))) await finish(pending);
    else if (pending) await chrome.storage.local.remove('pending');
})();
