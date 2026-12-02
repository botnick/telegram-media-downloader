// Tiny i18n. Loads `/locales/<lang>.json` lazily, exposes `t(key)`, and
// updates every element marked `data-i18n="key"` (or attribute-shaped:
// `data-i18n-aria-label="key"` etc.) so the SPA can flip language without
// reloading.

const LS_KEY = 'tgdl-lang';
const SUPPORTED = ['auto', 'en', 'th', 'id', 'zh-CN'];
const FALLBACK = 'en';

let dict = {};
let active = 'en';
let listeners = new Set();
let requestId = 0;

function detect() {
    const stored = localStorage.getItem(LS_KEY);
    if (stored && SUPPORTED.includes(stored) && stored !== 'auto') return stored;
    const language = (navigator.language || 'en').toLowerCase();
    if (language === 'zh' || language === 'zh-cn' || language === 'zh-sg' || language.startsWith('zh-hans')) return 'zh-CN';
    const guess = language.slice(0, 2);
    return SUPPORTED.includes(guess) && guess !== 'auto' ? guess : FALLBACK;
}

async function load(lang) {
    const read = async (name) => {
        try {
            const res = await fetch(`/locales/${encodeURIComponent(name)}.json`);
            if (!res.ok) throw new Error('not found');
            return await res.json();
        } catch {
            return {};
        }
    };
    const english = await read(FALLBACK);
    return lang === FALLBACK ? english : { ...english, ...(await read(lang)) };
}

export function t(key, fallback) {
    return (dict && dict[key]) || fallback || key;
}

/**
 * Translate + interpolate `{name}` placeholders against `vars`.
 *   tf('viewer.bulk.confirm', { count: 3 }, 'Delete 3 file(s)?')
 * The fallback string is used (and interpolated) when the key is missing,
 * so callers can keep an English string inline as a safety net during a
 * translation roll-out.
 */
export function tf(key, vars, fallback) {
    const tpl = (dict && dict[key]) || fallback || key;
    if (!vars) return tpl;
    return tpl.replace(/\{(\w+)\}/g, (_, k) => (vars[k] != null ? String(vars[k]) : `{${k}}`));
}

export function getLang() {
    const stored = localStorage.getItem(LS_KEY);
    return SUPPORTED.includes(stored) ? stored : 'auto';
}

async function applyLanguage(lang) {
    const id = ++requestId;
    const loaded = await load(lang);
    if (id !== requestId) return false;
    dict = loaded;
    active = lang;
    document.documentElement.lang = active;
    applyToDOM();
    return true;
}

export async function setLang(lang) {
    if (!SUPPORTED.includes(lang)) return;
    localStorage.setItem(LS_KEY, lang);
    if (!await applyLanguage(lang === 'auto' ? detect() : lang)) return;
    for (const fn of listeners)
        try {
            fn(active);
        } catch {}
}

export function onLanguageChange(fn) {
    listeners.add(fn);
    return () => listeners.delete(fn);
}

/** Re-translate every element under `root` that has a data-i18n* attribute.
 * Keys ending with `_html` are rendered as innerHTML so embedded `<code>`
 * / `<b>` / `<a>` markup in the translation actually formats — using
 * textContent would surface literal angle brackets in the UI.
 */
export function applyToDOM(root = document) {
    root.querySelectorAll('[data-i18n]').forEach((el) => {
        const key = el.dataset.i18n;
        const isHtml = key && key.endsWith('_html');
        const fallback = el.dataset.i18nFallback || (isHtml ? el.innerHTML : el.textContent.trim());
        const value = t(key, fallback);
        if (isHtml) el.innerHTML = value;
        else el.textContent = value;
    });
    // Attribute-shaped translations: data-i18n-aria-label, data-i18n-placeholder, data-i18n-title
    for (const attr of ['aria-label', 'placeholder', 'title']) {
        const dataAttr = `i18n${attr.replace(/-([a-z])/g, (_, c) => c.toUpperCase()).replace(/^./, (c) => c.toUpperCase())}`;
        // dataset key is camelCased: aria-label → i18nAriaLabel
        root.querySelectorAll(
            `[data-${attr === 'aria-label' ? 'i18n-aria-label' : `i18n-${attr}`}]`,
        ).forEach((el) => {
            const key = el.dataset[dataAttr] || el.getAttribute(`data-i18n-${attr}`);
            if (!key) return;
            el.setAttribute(attr, t(key, el.getAttribute(attr) || ''));
        });
    }
}

// Module-level promise so consumers that translate during early bootstrap
// (before initI18n() has resolved) can `await ready` to avoid getting an
// empty dict. `initI18n()` assigns this on first call.
let _readyResolve;
export const ready = new Promise((resolve) => {
    _readyResolve = resolve;
});

export async function initI18n() {
    const stored = getLang();
    await applyLanguage(stored === 'auto' ? detect() : stored);
    try {
        _readyResolve?.(active);
    } catch {}
}
