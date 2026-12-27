// Captions over the video: what is said, at the moment it is said.
//
// The lines come from the transcript (viewer-transcript.js). They are drawn
// over the picture inside the player, so they move up for the controls and
// stay in full screen. Players the browser draws itself (full screen on an
// iPhone, picture in picture) get the same lines as a text track.

const ON_KEY = 'viewer-captions';
const LINE = 42; // letters of a comfortable line; two lines at a time
const WIDE_LINE = 20; // the same for Chinese, Japanese and Korean
const LINGER_MS = 400; // a line does not vanish on the last sound

let cues = [];
let track = null;
let shown = null;
let wired = false;

const video = () => document.getElementById('modal-video');
const box = () => document.getElementById('video-captions');
const button = () => document.getElementById('video-captions-btn');

function isOn() {
    try {
        return localStorage.getItem(ON_KEY) === '1';
    } catch {
        return false;
    }
}

/** Words with their spaces; Thai, Chinese and Japanese have none of their own. */
function words(text) {
    if (typeof Intl.Segmenter === 'function') return [...new Intl.Segmenter(undefined, { granularity: 'word' }).segment(text)].map((s) => s.segment);
    return text.split(/(?<=\s)/);
}

/**
 * Cuts long transcript lines into pieces that fit two lines on the screen.
 * The time is shared out by length. Segments are {s, e, t} in milliseconds.
 */
export function captionLines(segments) {
    const out = [];
    for (const { s, e, t } of segments || []) {
        const text = String(t || '').trim();
        if (!text) continue;
        const wide = /[\u3040-\u30ff\u3400-\u9fff\uac00-\ud7af]/.test(text);
        const most = (wide ? WIDE_LINE : LINE) * 2;
        const parts = Math.ceil(text.length / most);
        if (parts <= 1) {
            out.push({ s, e, t: text });
            continue;
        }
        const aim = text.length / parts;
        const pieces = [''];
        for (const word of words(text)) {
            const last = pieces[pieces.length - 1];
            // Marks never start a piece.
            if (last && pieces.length < parts && last.length + word.length / 2 > aim && /[\p{L}\p{N}]/u.test(word)) pieces.push(word);
            else pieces[pieces.length - 1] += word;
        }
        let at = s;
        let done = 0;
        for (const piece of pieces) {
            done += piece.length;
            const end = Math.round(s + ((e - s) * done) / text.length);
            out.push({ s: at, e: end, t: piece.trim() });
            at = end;
        }
    }
    return out;
}

function draw() {
    const el = box();
    if (!el) return;
    const now = (video()?.currentTime || 0) * 1000;
    let hit = null;
    if (cues.length && isOn()) {
        for (let i = 0; i < cues.length && cues[i].s <= now + 50; i++) {
            if (now < Math.min(cues[i].e + LINGER_MS, cues[i + 1]?.s ?? Infinity)) hit = cues[i];
        }
    }
    if (hit === shown) return;
    shown = hit;
    el.hidden = !hit;
    el.replaceChildren();
    if (!hit) return;
    const line = document.createElement('span');
    line.textContent = hit.t;
    el.append(line);
}

// The browser's own player shows the text track, ours the box.
function syncTrack() {
    if (!track) return;
    const own = video()?.webkitDisplayingFullscreen || document.pictureInPictureElement === video();
    track.mode = isOn() && own ? 'showing' : 'hidden';
}

function fillTrack() {
    const el = video();
    if (!el?.addTextTrack || typeof VTTCue === 'undefined') return;
    if (!track && !cues.length) return;
    track ||= el.addTextTrack('captions', 'tgdl');
    track.mode = 'hidden'; // a disabled track has no list of cues
    for (const cue of [...(track.cues || [])]) track.removeCue(cue);
    for (const c of cues) track.addCue(new VTTCue(c.s / 1000, Math.max(c.e, c.s + 1) / 1000, c.t));
    syncTrack();
}

function syncButton() {
    const btn = button();
    if (!btn) return;
    btn.hidden = !cues.length;
    btn.setAttribute('aria-pressed', String(isOn()));
}

/** Turns captions on or off; false when this video has none. */
export function toggleCaptions() {
    if (!cues.length) return false;
    try {
        localStorage.setItem(ON_KEY, isOn() ? '0' : '1');
    } catch {}
    syncButton();
    syncTrack();
    draw();
    return true;
}

function wire() {
    if (wired || !video()) return;
    wired = true;
    const el = video();
    for (const event of ['timeupdate', 'seeking', 'seeked']) el.addEventListener(event, draw);
    for (const event of ['webkitbeginfullscreen', 'webkitendfullscreen', 'enterpictureinpicture', 'leavepictureinpicture']) el.addEventListener(event, syncTrack);
    button()?.addEventListener('click', toggleCaptions);
}

/** The transcript of the video on screen; an empty list when it has none. */
export function setCaptions(segments) {
    wire();
    cues = captionLines(segments);
    shown = undefined; // draw again whatever is there
    fillTrack();
    syncButton();
    draw();
}
