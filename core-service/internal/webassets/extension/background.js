// Holds the connection, talks to the server for the pages, and has the entry
// in the right-click menu.
/* global tgdlClient, tgdlText, importScripts */
if (typeof tgdlClient === 'undefined') importScripts('strings.js', 'client.js'); // Chrome; Firefox loads them itself

const LINKS = ['*://t.me/*', '*://telegram.me/*', '*://telegram.dog/*'];

async function request(url, options) {
    const res = await fetch(url, { ...options, credentials: 'omit', cache: 'no-store', signal: AbortSignal.timeout(130000) });
    return { status: res.status, data: await res.json().catch(() => null) };
}

async function ask(message) {
    const { connection } = await chrome.storage.local.get('connection');
    return tgdlClient.ask(request, connection, message);
}

/** The right-click menu has no page of its own to answer on. */
function answer(result) {
    chrome.action.setBadgeBackgroundColor({ color: result.ok ? '#4fae4e' : '#e53935' });
    chrome.action.setBadgeText({ text: result.ok ? '✓' : '!' });
    chrome.action.setTitle({ title: tgdlText(result.ok ? (result.queued?.length ? 'queued' : 'have') : result.code) });
    setTimeout(() => {
        chrome.action.setBadgeText({ text: '' });
        chrome.action.setTitle({ title: '' });
    }, 6000);
}

chrome.runtime.onInstalled.addListener(() => {
    chrome.contextMenus.removeAll(() => {
        chrome.contextMenus.create({ id: 'link', title: tgdlText('menu'), contexts: ['link'], targetUrlPatterns: LINKS });
        chrome.contextMenus.create({ id: 'page', title: tgdlText('menu'), contexts: ['page'], documentUrlPatterns: LINKS });
    });
});
chrome.contextMenus?.onClicked.addListener(async (info) => {
    answer(await ask({ type: 'save', post: { url: info.linkUrl || info.pageUrl } }));
});

chrome.runtime.onMessage.addListener((message, sender, reply) => {
    if (sender.id !== chrome.runtime.id || !['save', 'have', 'ping'].includes(message?.type)) return false;
    ask(message).then(reply);
    return true; // the answer comes later
});
