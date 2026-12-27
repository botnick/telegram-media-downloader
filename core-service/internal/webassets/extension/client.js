// Talks to the user's own server. `request` differs between the extension
// (fetch) and the userscript (GM_xmlhttpRequest); it gives {status, data}.
var tgdlClient = (() => {
    // "https://nas.example:3000#tgdl_…", as the dashboard shows it.
    function parse(text) {
        try {
            const u = new URL(text.trim());
            const token = u.hash.slice(1);
            if (!/^https?:$/.test(u.protocol) || !/^tgdl_[\w-]{20,}$/.test(token)) return null;
            return { server: u.origin + u.pathname.replace(/\/+$/, ''), token };
        } catch {
            return null;
        }
    }

    /** Gives {ok, code, …the answer}; never throws. */
    async function call(request, connection, path, body) {
        if (!connection) return { ok: false, code: 'NOT_CONNECTED' };
        try {
            const { status, data } = await request(connection.server + path, {
                method: body ? 'POST' : 'GET',
                headers: { Authorization: `Bearer ${connection.token}`, ...(body && { 'Content-Type': 'application/json' }) },
                body: body && JSON.stringify(body),
            });
            // A login page of a proxy answers 200 too, but not with JSON.
            if (status >= 200 && status < 300 && data) return { ok: true, ...data };
            return { ok: false, code: data?.code || (data ? 'FAILED' : 'OFFLINE') };
        } catch {
            return { ok: false, code: 'OFFLINE' };
        }
    }

    const ask = (request, connection, message) => {
        if (message.type === 'save') return call(request, connection, '/api/save', message.post);
        if (message.type === 'have') return call(request, connection, '/api/save/have', message.post);
        return call(request, connection, '/api/save');
    };
    return { parse, ask };
})();
