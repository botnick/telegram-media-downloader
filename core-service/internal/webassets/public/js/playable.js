// Copies of videos this browser cannot show. The server makes them (H.264 in
// an MP4 file) when asked and keeps them; see GET /api/playable/<id>.

import { api } from './api.js';
import { isPeerRow } from './media-url.js';

const EVERY_MS = 1500;
const known = new Map(); // id → address of the copy, for this page

export const canHaveCopy = (file) => !!file && !isPeerRow(file) && Number(file.id) > 0;
export const knownCopy = (file) => (canHaveCopy(file) ? known.get(Number(file.id)) : '') || '';

/**
 * Ask until there is a copy: { url }, or { reason } when there will be none.
 * `onWork({ percent, ahead })` hears how far it is; null once `stale()`.
 */
export async function getCopy(file, { onWork, stale }) {
    let failures = 0;
    for (;;) {
        let r = null;
        try {
            r = await api.get(`/api/playable/${Number(file.id)}`);
            failures = 0;
        } catch (e) {
            if (e?.status === 404 || ++failures > 5) return stale() ? null : { reason: 'failed' };
        }
        if (stale()) return null;
        if (r?.state === 'ready') {
            known.set(Number(file.id), r.url);
            return { url: r.url };
        }
        if (r?.state === 'no') return { reason: r.reason };
        if (r) onWork(r);
        await new Promise((done) => setTimeout(done, EVERY_MS));
        if (stale()) return null;
    }
}

export function forgetCopy(file) {
    known.delete(Number(file?.id));
}
