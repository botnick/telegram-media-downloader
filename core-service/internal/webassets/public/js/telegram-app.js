// The dashboard opened inside Telegram, from the button of the bot
// (Settings → Telegram bot). Telegram is asked directly; its own script would
// have to come from another site.
// https://docs.telegram-mini-apps.com/platform/methods
//
// The sign-in page finds in its address who opened it and marks the tab;
// every page after it calls start().

const MARK = 'tgdl-in-telegram';

/** Who opened the page, signed by Telegram; '' anywhere else. */
export function launchData() {
    if (!window.TelegramWebviewProxy) return '';
    const data = new URLSearchParams(location.hash.slice(1)).get('tgWebAppData') || '';
    try {
        if (data) sessionStorage.setItem(MARK, '1');
    } catch {
        /* the pages after this one look like in a browser */
    }
    return data;
}

export function inTelegram() {
    try {
        return !!window.TelegramWebviewProxy && !!sessionStorage.getItem(MARK);
    } catch {
        return false;
    }
}

const post = (method, params) => window.TelegramWebviewProxy.postEvent(method, params ? JSON.stringify(params) : '');

/** Telegram's Back leads through the pages, and out of the first one. */
function back() {
    if (history.state?.tgdlFirst && !history.state.tgdlOverlayDepth) return post('web_app_close');
    let moved = false;
    const seen = () => (moved = true);
    window.addEventListener('popstate', seen, { once: true });
    history.back();
    setTimeout(() => {
        window.removeEventListener('popstate', seen);
        if (!moved) post('web_app_close');
    }, 400);
}

function receive(event) {
    if (event === 'back_button_pressed') back();
}

/** The browser is not signed in; a fresh token (15 minutes) lets it have the file. */
async function openFile(url) {
    try {
        const { token } = await fetch('/api/files/token').then((r) => r.json());
        url.searchParams.set('token', token);
    } catch {
        /* perhaps the one in the address still does */
    }
    post('web_app_open_link', { url: url.href });
}

/** Opens in Telegram or the browser what this page cannot. True if it did. */
function openOutside(href) {
    const url = new URL(href, location.href);
    if (!/^https?:$/.test(url.protocol)) return false;
    if (/^(t|telegram)\.me$/.test(url.hostname)) post('web_app_open_tg_link', { path_full: url.pathname + url.search });
    else if (url.origin !== location.origin || url.pathname.startsWith('/share/')) post('web_app_open_link', { url: url.href });
    else if (url.pathname.startsWith('/files/')) openFile(url);
    else return false;
    return true;
}

function paint() {
    const [r, g, b] = getComputedStyle(document.body).backgroundColor.match(/\d+/g) || [];
    if (b === undefined) return;
    const color = `#${[r, g, b].map((n) => Number(n).toString(16).padStart(2, '0')).join('')}`;
    post('web_app_set_header_color', { color });
    post('web_app_set_background_color', { color });
}

/** Marks the page the sign-in led to, where Back leaves. */
function markFirst() {
    if (location.pathname !== '/' || sessionStorage.getItem(MARK) !== '1') return;
    sessionStorage.setItem(MARK, '2');
    history.replaceState({ ...history.state, tgdlFirst: true }, '');
}

/** `noDownload` is told about a download that only works in a browser. */
export function start({ noDownload } = {}) {
    if (!inTelegram()) return;
    window.Telegram = { ...window.Telegram, WebView: { ...window.Telegram?.WebView, receiveEvent: receive } }; // phones
    window.TelegramGameProxy = { ...window.TelegramGameProxy, receiveEvent: receive }; // Telegram Desktop
    markFirst();
    post('web_app_ready');
    post('web_app_expand');
    post('web_app_setup_swipe_behavior', { allow_vertical_swipe: false }); // scrolling up would close the page
    post('web_app_setup_back_button', { is_visible: true });
    paint();
    new MutationObserver(paint).observe(document.documentElement, { attributes: true, attributeFilter: ['class'] });

    // Telegram saves no files from a page: the browser does.
    document.addEventListener('click', (e) => {
        const a = e.target.closest?.('a[href]');
        if (!a || !(a.hasAttribute('download') || a.target === '_blank')) return;
        if (openOutside(a.href)) e.preventDefault();
        else if (a.hasAttribute('download')) {
            e.preventDefault();
            noDownload?.();
        }
    });
    const open = window.open;
    window.open = (url, ...rest) => (url && openOutside(url) ? null : open.call(window, url, ...rest));
}
