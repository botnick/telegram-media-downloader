// Which post is this element part of? Reads only the numbers Telegram's own
// pages need to work (message and chat), never class names: those change
// every few weeks and are what breaks other download buttons.
var tgdlPosts = (() => {
    const LARGEST = 2 ** 31;
    const channel = (id) => (/^\d{1,13}$/.test(id) ? `-100${id}` : null);
    const clean = (id) => {
        const n = Number(id);
        // Web K adds a multiple of 2^32 to the numbers of channel posts.
        const real = Number.isInteger(n) && n > 0 ? n % 2 ** 32 : 0;
        return real > 0 && real < LARGEST ? real : 0;
    };
    const make = (element, chat, message) => (chat && clean(message) ? { element, chat, message: clean(message) } : null);

    function of(node) {
        const element = node?.closest?.('[data-post], [data-message-id], [data-mid]');
        if (!element) return null;
        if (element.dataset.post) {
            // t.me: "name/123", or "c/1234567890/123"
            const m = element.dataset.post.match(/^(?:c\/(\d+)|([A-Za-z]\w{3,31}))\/(\d+)$/);
            return m ? make(element, m[1] ? channel(m[1]) : `@${m[2]}`, m[3]) : null;
        }
        if (location.hostname !== 'web.telegram.org') return null;
        if (element.dataset.messageId) {
            // Web A: the chat is in the address, "#-1001234567890_12"
            const chat = location.hash.match(/^#(-100\d{5,})/)?.[1];
            return make(element, chat, element.dataset.messageId);
        }
        // Web K: channels and groups are negative, without the 100 in front.
        // A chat with a person has no number the server would know.
        const peer = element.closest('[data-peer-id]')?.dataset.peerId;
        const whole = element.closest('[data-peer-id][data-mid]') || element;
        return peer?.startsWith('-') ? make(whole, channel(peer.slice(1).replace(/^100(?=\d{10}$)/, '')), element.dataset.mid) : null;
    }

    /** The posts of one chat that are on the screen. */
    function visible(chat) {
        const found = new Set();
        for (const element of document.querySelectorAll('[data-post], [data-message-id], [data-mid]')) {
            const box = element.getBoundingClientRect();
            if (box.bottom < 0 || box.top > innerHeight || !box.width) continue;
            const post = of(element);
            if (post?.chat === chat) found.add(post.message);
            if (found.size >= 100) break;
        }
        return [...found];
    }
    return { of, visible };
})();
