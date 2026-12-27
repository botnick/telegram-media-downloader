// The rows of a settings card: what it is on the left, its switch, field or
// button on the right. Styles: .st-* in css/main.css.

import { escapeHtml } from './utils.js';

const words = (label, help, id = '') => `<span class="st-text"><span class="st-label">${escapeHtml(label)}</span>${help ? `<span class="st-help" ${id ? `id="${id}"` : ''}>${help}</span>` : ''}</span>`;

const control = (attrs, on, disabled) => `<input type="checkbox" role="switch" class="st-input" ${attrs} ${on ? 'checked' : ''} ${disabled ? 'disabled' : ''}><span class="st-switch" aria-hidden="true"></span>`;

/** The title of a card, with the switch for all of it when `attrs` is given. */
export function cardHead({ icon, title, subtitle, attrs = '', on = false }) {
    const name = `<i class="${icon}" aria-hidden="true"></i><span>${escapeHtml(title)}</span>`;
    return `${
        attrs
            ? `<div class="st-head"><h3>${name}</h3><label class="st-master"><span class="sr-only">${escapeHtml(title)}</span>${control(attrs, on, false)}</label></div>`
            : `<div class="st-head"><h3>${name}</h3></div>`
    }<p class="st-subtitle">${escapeHtml(subtitle)}</p>`;
}

/** `help` is plain text. */
export const switchRow = (attrs, on, label, { help = '', disabled = false } = {}) =>
    `<label class="st-row${disabled ? ' is-off' : ''}">${words(label, escapeHtml(help))}${control(attrs, on, disabled)}</label>`;

/** A row with a field (`html`, whose id is `id`) of its own. */
export const fieldRow = (id, label, html, { help = '' } = {}) =>
    `<div class="st-row st-row--field"><label class="st-text" for="${id}"><span class="st-label">${escapeHtml(label)}</span>${help ? `<span class="st-help" id="${id}-help">${escapeHtml(help)}</span>` : ''}</label>${html}</div>`;

/** A row with buttons; `help` is HTML made by the caller. */
export const actionRow = (label, help, buttons) => `<div class="st-row st-row--action">${words(label, help)}${buttons ? `<div class="st-actions">${buttons}</div>` : ''}</div>`;

export const button = (attrs, label) => `<button type="button" class="tg-btn-secondary st-button" ${attrs}>${escapeHtml(label)}</button>`;
