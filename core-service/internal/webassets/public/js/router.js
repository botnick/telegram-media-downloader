// Tiny hash router so the dashboard supports deep-linking + browser back.
//
// Patterns:
//   #/viewer
//   #/viewer/<groupId>            ← open viewer scoped to one group
//   #/viewer/<groupId>/<fileId>   ← open the modal viewer at one file
//   #/groups                      ← Groups page
//   #/groups/<groupId>            ← chat details page (js/chat-details.js)
//   #/engine
//   #/settings                    ← Settings page
//   #/settings/<section>          ← Settings page + scroll to a section
//   #/stories
//   #/account/add                 ← account wizard sheet over Settings → Accounts
//
// Patterns are registered with route(pattern, handler). Path segments
// prefixed with ":" become named params (e.g. "/viewer/:groupId/:fileId").
// The handler receives a single object: { params, hash, query, raw }.

import { whenHistoryIdle } from './overlay-history.js';

const routes = []; // { regex, paramNames, handler }
let beforeNav = null;
let afterNav = null;
let activeRoute = null;
let listening = false;
// location.hash as of the last dispatch. popstate also fires for history
// entries that only differ in state (overlay-history.js pushes one per
// open viewer / sheet / modal, same URL) — those must not re-render the
// page. Chrome also fires popstate + hashchange for one hash change,
// which used to dispatch twice.
let lastDispatchedHash = null;

// Routes that require admin role. Guests browsing one of these get
// re-routed to /viewer instead of running the handler. The guest
// contract is intentionally narrow: browse downloaded media + adjust
// their own appearance/video-player prefs + sign out. Anything that
// surfaces operational state (Groups picker, Backfill jobs, Queue,
// Engine controls) is admin-only on both the front and the back.
const ADMIN_ROUTE_PREFIXES = [
    '/groups',
    '/backfill',
    '/queue',
    '/engine',
    '/stories',
    '/account/add',
    '/maintenance',
    '/messages',
    '/telegram',
    '/search',
    '/import',
    '/telegram-export',
    '/trash',
];
// Settings sub-routes guests CAN reach. Everything else under /settings
// (system, accounts, downloads, network) bounces.
const GUEST_SETTINGS_SECTIONS = new Set(['video-player', 'appearance']);

function isAdminRoute(path) {
    if (ADMIN_ROUTE_PREFIXES.some((p) => path === p || path.startsWith(p + '/'))) return true;
    // Albums hold files of every chat; somebody who sees chosen chats has none.
    if (/^\/albums?(\/|$)/.test(path) && document.body.dataset.person) return true;
    if (path.startsWith('/settings/')) {
        const section = path.slice('/settings/'.length).split('/')[0];
        return !GUEST_SETTINGS_SECTIONS.has(section);
    }
    // /settings root: allowed for guest (the chip-nav itself only shows
    // the sections they can use; the page renders fine without admin cards).
    return false;
}

function getCurrentRole() {
    // Lazy lookup so the router module doesn't need to import store.js
    // (which would create a cycle).
    try {
        return (typeof window !== 'undefined' && window.__tgdlRole) || null;
    } catch {
        return null;
    }
}

function compile(pattern) {
    const paramNames = [];
    const re = pattern
        .replace(/[\\^$.*+?()[\]{}|]/g, (m) => (m === '/' ? m : `\\${m}`))
        .replace(/:([A-Za-z_][A-Za-z0-9_]*)/g, (_, name) => {
            paramNames.push(name);
            return '([^/]+)';
        });
    return { regex: new RegExp(`^${re}$`), paramNames };
}

export function route(pattern, handler) {
    const { regex, paramNames } = compile(pattern);
    routes.push({ pattern, regex, paramNames, handler });
}

export function setBeforeNavigate(fn) {
    beforeNav = fn;
}

// Called after a route handler ran (e.g. to remember the last page).
export function setAfterNavigate(fn) {
    afterNav = fn;
}

function parseHash(raw) {
    let h = raw || window.location.hash || '';
    if (h.startsWith('#')) h = h.slice(1);
    const qIdx = h.indexOf('?');
    const path = qIdx >= 0 ? h.slice(0, qIdx) : h;
    const query = qIdx >= 0 ? Object.fromEntries(new URLSearchParams(h.slice(qIdx + 1))) : {};
    return { path: path || '/viewer', query };
}

function dispatch() {
    lastDispatchedHash = window.location.hash;
    const { path, query } = parseHash();

    // Guest sessions are bounced from admin-only routes to the viewer.
    // Done here (before route lookup) so deep-links pasted into the URL
    // bar also redirect, not just nav clicks.
    if (getCurrentRole() === 'guest' && isAdminRoute(path)) {
        if (path !== '/viewer') return navigate('#/viewer', { replace: true });
    }

    for (const r of routes) {
        const m = r.regex.exec(path);
        if (!m) continue;
        const params = {};
        r.paramNames.forEach((n, i) => {
            params[n] = decodeURIComponent(m[i + 1]);
        });
        const next = { pattern: r.pattern, path, params, query };
        if (beforeNav && beforeNav(activeRoute, next) === false) return;
        activeRoute = next;
        try {
            r.handler(next);
        } catch (e) {
            console.error('router handler', e);
        }
        try {
            afterNav?.(next);
        } catch {}
        return;
    }
    // No match → fall back to /viewer. Surface a console.warn so a
    // future regression that quietly stomps a real route (e.g. someone
    // sets location.hash to a typoed pattern) shows up in devtools
    // instead of a silent flicker.
    if (path !== '/viewer') {
        // eslint-disable-next-line no-console
        console.warn(`[router] no match for "${path}" — falling back to /viewer`);
        navigate('#/viewer', { replace: true });
    }
}

export function navigate(hash, opts = {}) {
    // Closing an overlay steps back over its history entry asynchronously;
    // navigating before that lands would be undone by it.
    whenHistoryIdle(() => navigateNow(hash, opts));
}

function navigateNow(hash, { replace = false } = {}) {
    const target = hash.startsWith('#') ? hash : `#${hash}`;
    if (window.location.hash === target) {
        // Force a re-dispatch even when the hash didn't change (e.g. clicking
        // the current section link) so the handler can re-render.
        dispatch();
        return;
    }
    if (replace) history.replaceState(null, '', target);
    else history.pushState(null, '', target);
    dispatch();
}

export function start() {
    if (listening) return;
    listening = true;
    const onHistory = () => {
        if (window.location.hash === lastDispatchedHash) return;
        dispatch();
    };
    window.addEventListener('hashchange', onHistory);
    window.addEventListener('popstate', onHistory);
    // Kick off the initial render once routes are registered.
    queueMicrotask(dispatch);
}

export function getActiveRoute() {
    return activeRoute;
}
