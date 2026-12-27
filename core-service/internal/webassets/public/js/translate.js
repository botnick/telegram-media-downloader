// Messages and captions in another language, made by the connected model
// (Settings → AI) and kept on the server. Used by a conversation and by the
// viewer.

import { state } from './store.js';
import { showToast } from './utils.js';
import { stream, languageName } from './assistant.js';
import { t as i18nT, tf as i18nTf } from './i18n.js';

const LANG_KEY = 'tgdl-translate-lang';
const CHATS_KEY = 'tgdl-translate-chats';
const BATCH = 20;

const LANGUAGES = 'ar bn cs da de el en es fa fi fil fr he hi hu id it ja ko lo ms my nl no pl pt ro ru sv th tr uk ur vi zh-CN zh-TW'.split(' ');

export const targetLang = () => localStorage.getItem(LANG_KEY) || document.documentElement.lang || 'en';
export function setTargetLang(code) {
    localStorage.setItem(LANG_KEY, code);
}

/** Name of a language in the language of the page. */
export function languageLabel(code) {
    try {
        return new Intl.DisplayNames([document.documentElement.lang || 'en'], { type: 'language' }).of(code) || code;
    } catch {
        return code;
    }
}

export const languageChoices = () =>
    [...new Set([...LANGUAGES, targetLang()])].map((code) => [code, languageLabel(code)]).sort((a, b) => a[1].localeCompare(b[1], document.documentElement.lang || 'en'));

const chats = () => {
    try {
        const list = JSON.parse(localStorage.getItem(CHATS_KEY));
        return Array.isArray(list) ? list : [];
    } catch {
        return [];
    }
};
/** Whether a whole chat is read in translation; remembered in this browser. */
export const chatTranslated = (chat) => state.role === 'admin' && !!state.assistant && chats().includes(String(chat));
export function setChatTranslated(chat, on) {
    const rest = chats().filter((id) => id !== String(chat));
    localStorage.setItem(CHATS_KEY, JSON.stringify((on ? [...rest, String(chat)] : rest).slice(-200)));
}

// What is known of each message: { text, same, failed, busy }. source is the
// text it was made from, so an edited message is asked again.
const known = new Map();
const keyOf = (chat, id) => `${targetLang()}|${chat}|${id}`;

export function translationOf(chat, id, source) {
    const one = known.get(keyOf(chat, id));
    return one && one.source === source ? one : null;
}

/**
 * Translates messages ({ id, text }) of a chat, or the caption of a file with
 * chat 'file'. `changed(id)` is called whenever there is more to show.
 */
async function request(chat, messages, changed, signal) {
    const lang = targetLang();
    const entry = (id) => known.get(`${lang}|${chat}|${id}`);
    for (const m of messages) known.set(`${lang}|${chat}|${m.id}`, { source: m.text, text: '', busy: true });
    if (known.size > 5000) for (const key of [...known.keys()].slice(0, 1000)) known.delete(key);
    let writing = 0; // the message whose text comes in now
    // Most of a screen is known at once; only what takes time says so.
    const slow = setTimeout(() => messages.forEach((m) => entry(m.id)?.busy && changed(m.id)), 300);
    try {
        const what = chat === 'file' ? { file: messages[0].id } : { chat, ids: messages.map((m) => m.id) };
        await stream(
            '/api/assistant/translate',
            { ...what, lang: languageName(lang) },
            (event) => {
                const one = event.id && entry(event.id);
                if (!one) return;
                if (event.type === 'text') {
                    one.text += event.text;
                    if (writing && writing !== event.id && entry(writing)) {
                        entry(writing).busy = false;
                        changed(writing);
                    }
                    writing = event.id;
                } else if (event.type === 'again') {
                    Object.assign(one, { text: '', busy: true });
                    writing = 0;
                }
                else if (event.type === 'one') Object.assign(one, { text: event.text || '', same: !!event.same, failed: !!event.failed, busy: false });
                changed(event.id);
            },
            signal,
        );
    } finally {
        clearTimeout(slow);
        // Whatever did not finish may be asked again.
        for (const m of messages) {
            const one = entry(m.id);
            if (!one?.busy) continue;
            known.delete(`${lang}|${chat}|${m.id}`);
            changed(m.id);
        }
    }
}

/** One text, because a person asked for it. True when there is a translation. */
export async function translateOne(chat, message, changed) {
    const before = translationOf(chat, message.id, message.text);
    if (!before || before.failed) {
        try {
            await request(chat, [message], changed, new AbortController().signal);
        } catch (e) {
            showToast(e.message, 'error');
            return false;
        }
    }
    const one = translationOf(chat, message.id, message.text);
    if (one?.same) showToast(i18nTf('tr.same', { language: languageLabel(targetLang()) }, `Nothing to translate into ${languageLabel(targetLang())}.`), 'info');
    else if (one?.failed) showToast(i18nT('tr.failed', 'The model could not translate this.'), 'error');
    return !!one?.text;
}

/**
 * Translates what is on screen, a batch at a time, so a long chat costs only
 * what is read. `wanted()` lists the messages in view, `changed(id)` and
 * `problem(text)` show what happened.
 */
export function screenTranslator(chat, { wanted, changed, problem }) {
    const stop = new AbortController();
    let timer = 0;
    let working = false;
    let paused = false;
    const run = async () => {
        timer = 0;
        if (working || paused || stop.signal.aborted) return;
        const next = wanted()
            .filter((m) => m.text && !translationOf(chat, m.id, m.text))
            .slice(0, BATCH);
        if (!next.length) return;
        working = true;
        try {
            await request(chat, next, changed, stop.signal);
        } catch (e) {
            paused = true;
            problem(e.message);
        } finally {
            working = false;
        }
        run();
    };
    return {
        poke() {
            clearTimeout(timer);
            timer = setTimeout(run, 250);
        },
        again() {
            paused = false;
            problem('');
            run();
        },
        stop: () => {
            clearTimeout(timer);
            stop.abort();
        },
    };
}
