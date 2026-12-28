// The small pictures above the time bar of a video: how many videos have them,
// making and deleting them, and how they are made. Settings are saved as they
// are changed.

import { api } from './api.js';
import { ws } from './ws.js';
import { t as i18nT, tf as i18nTf } from './i18n.js';
import { confirmSheet } from './sheet.js';
import { escapeHtml, formatBytes, showToast } from './utils.js';
import { cardHead, switchRow, fieldRow, actionRow, button } from './setting-rows.js';

const el = (id) => document.getElementById(id);

let settings = {};
let stats = {};
let progress = null; // of the scan that runs
let wired = false;

const failed = (e) => showToast(e?.data?.error || e?.message || i18nT('common.save_failed', 'Save failed'), 'error');

function showCard() {
    const total = Number(stats.totalVideos) || 0;
    const count = Number(stats.count) || 0;
    const done = progress ? Number(progress.processed) || 0 : 0;
    const of = progress ? Number(progress.total) || 0 : 0;
    const state = !stats.ffmpegAvailable
        ? i18nT('seekbar.no_ffmpeg', 'ffmpeg is not installed on the server, so no previews can be made.')
        : progress
          ? i18nTf('seekbar.running', { done: done.toLocaleString(), total: of.toLocaleString() }, `${done} of ${of} videos looked at`)
          : total
            ? i18nTf('seekbar.have', { n: count.toLocaleString(), total: total.toLocaleString(), size: formatBytes(stats.bytes || 0) }, `${count} of ${total} videos have them, ${formatBytes(stats.bytes || 0)} on the disk`)
            : i18nT('maintenance.seekbar.coverage.none', 'No videos yet');
    el('seekbar-card').innerHTML = `
        ${cardHead({ icon: 'ri-movie-line', title: i18nT('maintenance.seekbar.page_title', 'Seekbar previews'), subtitle: i18nT('maintenance.hub.seekbar.body', 'Small previews when you point at the time bar of a video.') })}
        <div class="st-list">${actionRow(
            state,
            '',
            progress
                ? button('data-sb-stop', i18nT('maintenance.seekbar.cancel', 'Cancel'))
                : `${button(`data-sb-scan ${stats.ffmpegAvailable && total ? '' : 'disabled'}`, i18nT('seekbar.make', 'Make the missing ones'))}${count ? button('data-sb-wipe', i18nT('seekbar.delete', 'Delete all')) : ''}`,
        )}</div>
        ${progress ? `<div class="h-2 bg-tg-bg/60 rounded overflow-hidden mt-2" role="progressbar" aria-valuemin="0" aria-valuemax="${of}" aria-valuenow="${done}"><div class="h-full bg-tg-blue transition-all" style="width:${of ? Math.round((done * 100) / of) : 0}%"></div></div>` : ''}`;
}

const choice = (id, key, options) => {
    const now = String(settings[key] ?? '');
    const known = options.some(([v]) => String(v) === now);
    return `<select id="${id}" data-sb-set="${key}" class="tg-input st-field">${(known ? options : [[now, now], ...options]).map(([v, label]) => `<option value="${escapeHtml(String(v))}" ${String(v) === now ? 'selected' : ''}>${escapeHtml(label)}</option>`).join('')}</select>`;
};
const number = (id, key, min, max) => `<input id="${id}" data-sb-set="${key}" type="number" min="${min}" max="${max}" step="1" class="tg-input st-field st-field--short" value="${Number(settings[key])}">`;

function showSettings() {
    const on = settings.enabled !== false;
    el('seekbar-settings').innerHTML = `
        ${cardHead({ icon: 'ri-settings-3-line', title: i18nT('seekbar.settings', 'How they are made'), subtitle: '' })}
        <div class="st-list">
            ${switchRow('data-sb-on="enabled"', on, i18nT('seekbar.show', 'Show them in the player'))}
            ${switchRow('data-sb-on="autoOnDownload"', settings.autoOnDownload !== false, i18nT('seekbar.auto', 'Make them for new videos'), { disabled: !on })}
            ${fieldRow('sb-size', i18nT('seekbar.size', 'Size'), choice('sb-size', 'tileWidth', [[120, i18nT('seekbar.small', 'Small')], [160, i18nT('seekbar.normal', 'Normal')], [240, i18nT('seekbar.large', 'Large')]]))}
            ${fieldRow('sb-every', i18nT('seekbar.every', 'A picture every … seconds'), number('sb-every', 'intervalSec', 1, 60), { help: i18nTf('seekbar.every_help', { n: Number(settings.maxTiles) }, `At most ${Number(settings.maxTiles)} for one video: longer ones get them further apart.`) })}
            ${fieldRow('sb-most', i18nT('seekbar.most', 'Pictures of one video at most'), number('sb-most', 'maxTiles', 12, 1000))}
            ${fieldRow('sb-once', i18nT('seekbar.at_once', 'Videos at a time'), number('sb-once', 'concurrency', 1, 16))}
            ${fieldRow(
                'sb-card',
                i18nT('seekbar.card', 'Decode videos with'),
                choice('sb-card', 'hwaccel', [
                    ['', i18nT('seekbar.card_same', 'The same as thumbnails')],
                    ['none', i18nT('seekbar.card_none', 'The processor')],
                    ['cuda', 'NVIDIA (cuda)'],
                    ['vaapi', 'Intel, AMD on Linux (vaapi)'],
                    ['qsv', 'Intel (qsv)'],
                    ['d3d11va', 'Windows (d3d11va)'],
                    ['videotoolbox', 'macOS (videotoolbox)'],
                    ['v4l2m2m', 'Raspberry Pi (v4l2m2m)'],
                ]),
                { help: i18nT('seekbar.card_help', 'When the graphics card does not work, the processor does it.') },
            )}
        </div>
        <p id="sb-probe" class="st-help" aria-live="polite"></p>
        ${button('data-sb-probe', i18nT('seekbar.probe', 'See which graphics cards work'))}`;
}

async function save(patch) {
    Object.assign(settings, patch);
    try {
        await api.post('/api/config', { advanced: { seekbar: patch } });
        showToast(i18nT('common.saved', 'Saved'), 'success');
    } catch (e) {
        failed(e);
        await load();
    }
    showSettings();
}

async function load() {
    const [config, now, job] = await Promise.all([api.get('/api/config'), api.get('/api/maintenance/seekbar/stats'), api.get('/api/maintenance/seekbar/build/status')]);
    settings = { tileWidth: 160, intervalSec: 4, maxTiles: 240, concurrency: 4, ...config?.advanced?.seekbar };
    settings.hwaccel ||= '';
    stats = now;
    progress = job?.running ? job.progress || {} : null;
}

async function onClick(ev) {
    const { target } = ev;
    try {
        if (target.closest('[data-sb-scan]')) {
            progress = {};
            showCard();
            await api.post('/api/maintenance/seekbar/build-all', {});
        } else if (target.closest('[data-sb-stop]')) {
            await api.post('/api/maintenance/seekbar/build/cancel', {});
        } else if (target.closest('[data-sb-wipe]')) {
            if (
                await confirmSheet({
                    title: i18nT('seekbar.delete_title', 'Delete all previews?'),
                    message: i18nT('seekbar.delete_body', 'The videos stay. The previews can be made again.'),
                    confirmLabel: i18nT('seekbar.delete', 'Delete all'),
                    danger: true,
                })
            )
                await api.post('/api/maintenance/seekbar/rebuild', { wipeOnly: true });
        } else if (target.closest('[data-sb-probe]')) {
            el('sb-probe').textContent = '…';
            const r = await api.get('/api/maintenance/seekbar/hwaccel-probe');
            el('sb-probe').textContent = r.available?.length ? i18nTf('seekbar.probe_some', { list: r.available.join(', ') }, `These work here: ${r.available.join(', ')}`) : i18nT('seekbar.probe_none', 'None works here. The processor makes the previews.');
        }
    } catch (e) {
        failed(e);
        await load().catch(() => {});
        showCard();
    }
}

function onChange(ev) {
    const { target } = ev;
    const { sbOn, sbSet } = target.dataset;
    if (sbOn) save({ [sbOn]: target.checked });
    else if (sbSet === 'hwaccel') save({ hwaccel: target.value });
    else if (sbSet) {
        const value = Math.round(Number(target.value));
        if (!Number.isFinite(value) || value < Number(target.min || 1) || value > Number(target.max || 1000)) showSettings();
        else save({ [sbSet]: value });
    }
}

async function again() {
    await load().catch(() => {});
    if (el('seekbar-card')) showCard();
}

export async function init() {
    if (!wired) {
        wired = true;
        for (const id of ['seekbar-card', 'seekbar-settings']) {
            el(id).addEventListener('click', onClick);
            el(id).addEventListener('change', onChange);
        }
        ws.on('seekbar_progress', (m) => {
            if (m?.total == null && m?.progress?.total == null) return;
            progress = m.progress?.total == null ? m : m.progress;
            showCard();
        });
        for (const kind of ['seekbar_done', 'seekbar_rebuild_done']) ws.on(kind, again);
    }
    try {
        await load();
    } catch (e) {
        failed(e);
        return;
    }
    showCard();
    showSettings();
}
