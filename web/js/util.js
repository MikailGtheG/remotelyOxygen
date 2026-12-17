// Hilfsfunktionen. Regel: Daten kommen nur über textContent ins DOM, nie als HTML.

import { icon } from './icons.js';

export const state = { me: null, info: null };

export class AuthError extends Error {}

// h('button', {class: 'x', onclick: fn}, 'Text', kindElement …)
export function h(tag, attrs = {}, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k.startsWith('on') && typeof v === 'function') el.addEventListener(k.slice(2), v);
    else if (k === 'class') el.className = v;
    else if (k === 'dataset') Object.assign(el.dataset, v);
    else el.setAttribute(k, v === true ? '' : String(v));
  }
  for (const c of children.flat()) {
    if (c === null || c === undefined || c === false) continue;
    el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return el;
}

export async function api(path, { method = 'GET', json, body, headers = {} } = {}) {
  const opts = { method, credentials: 'same-origin', headers: { ...headers } };
  if (method !== 'GET') opts.headers['X-Oxygen-CSRF'] = state.me ? state.me.csrf : '';
  if (json !== undefined) {
    opts.headers['Content-Type'] = 'application/json';
    opts.body = JSON.stringify(json);
  } else if (body !== undefined) {
    opts.body = body;
  }
  const r = await fetch(path, opts);
  if (r.status === 401) throw new AuthError('nicht angemeldet');
  if (!r.ok) throw new Error((await r.text()).trim() || 'Fehler ' + r.status);
  const ct = r.headers.get('content-type') || '';
  return ct.includes('application/json') ? r.json() : r.text();
}

let toastTimer = 0;
export function toast(msg, isError = false) {
  const t = document.getElementById('toast');
  t.textContent = msg;
  t.classList.toggle('err', isError);
  t.classList.remove('hidden');
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => t.classList.add('hidden'), isError ? 6000 : 3000);
}

// Dialog statt window.confirm/prompt (blockiert nicht, passt zum Design)
export function ask(title, { text = '', input = null, ok = 'OK', danger = false, checkbox = null } = {}) {
  return new Promise((resolve) => {
    const inp = input !== null ? h('input', { value: input }) : null;
    const cb = checkbox ? h('input', { type: 'checkbox' }) : null;
    const d = h('dialog', {},
      h('h3', {}, title),
      text ? h('p', { class: 'muted' }, text) : null,
      inp,
      cb ? h('label', {}, cb, ' ', checkbox) : null,
      h('div', { class: 'bar' },
        h('button', { onclick: () => close(null) }, 'Abbrechen'),
        h('button', { class: danger ? 'danger' : 'primary', onclick: () => close(inp ? inp.value : (cb ? { checked: cb.checked } : true)) }, ok)));
    function close(v) { d.close(); d.remove(); resolve(v); }
    d.addEventListener('cancel', () => close(null));
    if (inp) inp.addEventListener('keydown', (e) => { if (e.key === 'Enter') close(inp.value); });
    document.body.append(d);
    d.showModal();
    if (inp) { inp.focus(); inp.select(); }
  });
}

const nf = (d) => new Intl.NumberFormat('de-DE', { minimumFractionDigits: d, maximumFractionDigits: d });

export function fmtBytes(n) {
  if (!n) return '0 B';
  const u = ['B', 'KB', 'MB', 'GB', 'TB'];
  const i = Math.min(u.length - 1, Math.floor(Math.log(n) / Math.log(1024)));
  return nf(i ? 1 : 0).format(n / 1024 ** i) + ' ' + u[i];
}

export const fmtMB = (n) => nf(2).format(n / 1048576) + ' MB';
export const fmtNum = (n, d = 0) => nf(d).format(n);
export const fmtPct = (v) => nf(0).format(v) + ' %';
export const fmtKbit = (bytesPerSec) => nf(0).format(bytesPerSec * 8 / 1000);

// Seit-Angabe wie bei RA: „seit 3 Minuten in Betrieb“
export function fmtSince(sec) {
  const m = Math.floor(sec / 60), hh = Math.floor(m / 60), d = Math.floor(hh / 24);
  if (d >= 1) return 'seit ' + d + (d === 1 ? ' Tag ' : ' Tagen ') + (hh % 24) + ' Std. in Betrieb';
  if (hh >= 1) return 'seit ' + hh + ' Std. ' + (m % 60) + ' Min. in Betrieb';
  return 'seit ' + m + (m === 1 ? ' Minute' : ' Minuten') + ' in Betrieb';
}

// Balken mit Prozentwert (blau, ab 75 % gelb, ab 90 % rot)
export function meter(pct, label) {
  const bar = h('i');
  bar.style.width = Math.max(0, Math.min(100, pct)).toFixed(1) + '%';
  const cls = pct >= 90 ? 'm crit' : pct >= 75 ? 'm warn' : 'm';
  return h('span', { class: 'meter' }, h('span', { class: cls }, bar), h('span', {}, label));
}

// Seitenkopf wie bei RA: Symbol, Titel, „Verbunden mit … / Angemeldet als …“
export function pageHead(iconName, title, ...right) {
  const i = state.info || {};
  const sub = h('div', { class: 'sub' },
    h('span', {}, 'Verbunden mit: ', h('b', {}, i.hostname || location.hostname)),
    h('span', {}, 'Angemeldet als: ', h('b', {}, state.me ? state.me.name : '')),
    i.interactive_user ? h('span', {}, 'Interaktiver Benutzer: ', h('b', {}, i.interactive_user)) : null);
  const head = h('div', { class: 'page-head' }, h('div', { class: 'ico' }, icon(iconName)), h('h1', {}, title), sub);
  if (!right.length) return head;
  return h('div', { class: 'bar' }, head, h('span', { class: 'grow' }), ...right);
}

// Karte mit Kopfzeile und Einklapp-Pfeil (Zustand pro Karte gespeichert)
export function card(id, title, { closed = false, tools = [] } = {}) {
  const key = 'oxygen.card.' + id;
  let isClosed = closed;
  try { const v = localStorage.getItem(key); if (v !== null) isClosed = v === '1'; } catch (_) { /* egal */ }
  const body = h('div', { class: 'card-b' });
  const tog = h('button', { class: 'tog', title: 'Ein-/Ausklappen', 'aria-expanded': String(!isClosed) }, icon('down'));
  const el = h('section', { class: 'card' + (isClosed ? ' closed' : '') },
    h('div', { class: 'card-h' }, h('h2', {}, title), ...tools, tog), body);
  tog.addEventListener('click', () => {
    const c = el.classList.toggle('closed');
    tog.setAttribute('aria-expanded', String(!c));
    try { localStorage.setItem(key, c ? '1' : '0'); } catch (_) { /* egal */ }
    el.dispatchEvent(new CustomEvent('toggle', { detail: !c }));
  });
  return { el, body, isOpen: () => !el.classList.contains('closed') };
}

export function placeholder(text) {
  return h('div', { class: 'placeholder' }, h('span', { class: 'badge soon' }, 'bald'), text);
}

export function fmtDuration(sec) {
  sec = Math.floor(sec);
  const d = Math.floor(sec / 86400), hh = Math.floor(sec % 86400 / 3600), m = Math.floor(sec % 3600 / 60);
  return (d ? d + ' T ' : '') + hh + ' h ' + m + ' min';
}

// Datum einheitlich wie im RA-Dateitransfer: 17.12.2026 14:17 (mit Sekunden: 17.12.2026 14:17:49)
const dtf = new Intl.DateTimeFormat('de-DE', { day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit' });
const dtfs = new Intl.DateTimeFormat('de-DE', { day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' });
export function fmtDate(v, seconds = false) {
  const d = new Date(v);
  return !v || isNaN(d) || d.getFullYear() < 1980 ? '' : (seconds ? dtfs : dtf).format(d).replace(',', '');
}

export function btn(iconName, label, attrs = {}) {
  return h('button', attrs, icon(iconName), label);
}

export function wsUrl(path) {
  return 'wss://' + location.host + path;
}
