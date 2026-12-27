// Our own round button on the post under the mouse. It lives in a shadow
// root above the page, so neither side's styles reach the other, and nothing
// is put into Telegram's own controls.
/* global tgdlText, tgdlPosts, tgdlSend */
(() => {
    if (window.__tgdlButton) return;
    window.__tgdlButton = true;

    const send = typeof tgdlSend === 'function' ? tgdlSend : (message) => chrome.runtime.sendMessage(message).catch(() => ({ ok: false, code: 'NOT_CONNECTED' }));
    const ICONS = {
        save: 'M12 3v11m0 0 4.5-4.5M12 14 7.5 9.5M5 19h14',
        saving: 'M12 4a8 8 0 1 0 8 8',
        have: 'M5 12.5 10 17.5 19.5 7',
        failed: 'M12 6v8m0 3.5v.1',
    };
    const KNOWN_MS = 20000;
    const host = document.createElement('tgdl-button');
    host.style.cssText = 'all:initial;position:fixed;z-index:2147483647;top:0;left:0;width:0;height:0';
    const root = host.attachShadow({ mode: 'closed' });
    root.innerHTML = `<style>
        button{position:fixed;display:grid;place-items:center;width:36px;height:36px;padding:0;border:0;border-radius:50%;background:#2aabee;color:#fff;cursor:pointer;box-shadow:0 2px 10px rgb(0 0 0/.35);transition:background .15s,opacity .15s}
        button:hover{background:#229ed9} button:focus-visible{outline:3px solid #fff}
        button[hidden]{display:none} button[data-state=have]{background:#4fae4e} button[data-state=failed]{background:#e53935}
        svg{width:20px;height:20px;fill:none;stroke:currentColor;stroke-width:2.2;stroke-linecap:round;stroke-linejoin:round}
        button[data-state=saving] svg{animation:turn .8s linear infinite}
        output{position:fixed;max-width:240px;padding:7px 11px;border-radius:9px;background:#17212b;color:#f5f5f5;font:13px/1.45 system-ui,sans-serif;box-shadow:0 2px 12px rgb(0 0 0/.4)}
        output:empty{display:none}
        @keyframes turn{to{transform:rotate(1turn)}} @media (prefers-reduced-motion:reduce){button[data-state=saving] svg{animation-duration:3s}}
    </style><button type="button" hidden><svg viewBox="0 0 24 24" aria-hidden="true"><path/></svg></button><output role="status"></output>`;
    const button = root.querySelector('button');
    const note = root.querySelector('output');

    let post = null; // under the mouse
    let noteTimer = 0;
    const states = new Map(); // "chat/message" → {state, code, at}
    const asked = new Map(); // chat → time
    const key = (p) => `${p.chat}/${p.message}`;

    function draw() {
        if (!post) return;
        const { state = 'save', text } = states.get(key(post)) || {};
        button.dataset.state = state;
        button.querySelector('path').setAttribute('d', ICONS[state]);
        const label = text || tgdlText(state);
        button.title = label;
        button.setAttribute('aria-label', label);
    }

    /** In the corner of the picture, or of the whole post when it has none. */
    function place() {
        if (!post) return;
        if (!post.element.isConnected) return hide();
        let box = post.element.getBoundingClientRect();
        for (const media of post.element.querySelectorAll('img, video, canvas')) {
            const b = media.getBoundingClientRect();
            if (b.width >= 120 && b.height >= 80) {
                box = b;
                break;
            }
        }
        const top = Math.max(box.top, 0) + 8;
        if (box.bottom < 44 || top > innerHeight - 44) return void (button.hidden = true);
        button.hidden = false;
        button.style.top = `${top}px`;
        button.style.left = `${Math.min(box.right, innerWidth) - 44}px`;
        note.style.top = `${top + 42}px`;
        note.style.right = `${Math.max(innerWidth - Math.min(box.right, innerWidth) + 8, 8)}px`;
    }

    function hide() {
        post = null;
        button.hidden = true;
        note.textContent = '';
    }

    function say(text) {
        clearTimeout(noteTimer);
        note.textContent = text;
        noteTimer = setTimeout(() => (note.textContent = ''), 5000);
    }

    /** Marks what is on the server already, for everything on the screen. */
    async function look(chat) {
        if (Date.now() - (asked.get(chat) || 0) < KNOWN_MS) return;
        asked.set(chat, Date.now());
        const ids = tgdlPosts.visible(chat);
        if (!ids.length) return;
        const known = await send({ type: 'have', post: { chat, messageIds: ids } });
        if (!known?.ok) return;
        for (const id of known.here) states.set(`${chat}/${id}`, { state: 'have' });
        for (const id of known.waiting) states.set(`${chat}/${id}`, { state: 'have', text: tgdlText('waiting') });
        draw();
    }

    async function save() {
        const wanted = post;
        if (!wanted || ['saving', 'have'].includes(states.get(key(wanted))?.state)) return;
        states.set(key(wanted), { state: 'saving' });
        draw();
        const result = (await send({ type: 'save', post: { chat: wanted.chat, messageIds: [wanted.message] } })) || { code: 'FAILED' };
        if (result.ok) {
            // The rest of the album came along.
            for (const id of [wanted.message, ...result.queued, ...result.present]) states.set(`${wanted.chat}/${id}`, { state: 'have', text: tgdlText(result.queued.includes(id) ? 'waiting' : 'have') });
            say(tgdlText(result.queued.length ? 'queued' : 'have'));
        } else {
            states.set(key(wanted), { state: 'failed', text: tgdlText(result.code) });
            say(tgdlText(result.code));
            setTimeout(() => {
                if (states.get(key(wanted))?.state === 'failed') states.delete(key(wanted));
                draw();
            }, 5000);
        }
        draw();
    }

    // Capture phase and no preventDefault: the page never notices.
    document.addEventListener(
        'pointerover',
        (e) => {
            if (e.target === host) return;
            const found = tgdlPosts.of(e.target);
            if (!found) return;
            if (!post || key(post) !== key(found)) {
                note.textContent = '';
                look(found.chat);
            }
            post = found;
            draw();
            place();
        },
        { capture: true, passive: true },
    );
    document.addEventListener('scroll', place, { capture: true, passive: true });
    addEventListener('resize', place, { passive: true });
    document.documentElement.addEventListener('pointerleave', hide);
    addEventListener('hashchange', hide);
    for (const type of ['pointerdown', 'mousedown', 'mouseup', 'click']) button.addEventListener(type, (e) => e.stopPropagation());
    button.addEventListener('click', save);
    document.documentElement.append(host);
})();
