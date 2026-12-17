// Hilfsfunktionen. Regel: Daten kommen nur über textContent ins DOM, nie als HTML.

export const state = { me: null };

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

export function fmtBytes(n) {
  if (!n) return '0 B';
  const u = ['B', 'KB', 'MB', 'GB', 'TB'];
  const i = Math.min(u.length - 1, Math.floor(Math.log(n) / Math.log(1024)));
  return (n / 1024 ** i).toFixed(i ? 1 : 0).replace('.', ',') + ' ' + u[i];
}

export function fmtDuration(sec) {
  sec = Math.floor(sec);
  const d = Math.floor(sec / 86400), hh = Math.floor(sec % 86400 / 3600), m = Math.floor(sec % 3600 / 60);
  return (d ? d + ' T ' : '') + hh + ' h ' + m + ' min';
}

export function fmtDate(iso) {
  const d = new Date(iso);
  return isNaN(d) || d.getFullYear() < 1980 ? '' : d.toLocaleString('de-DE', { dateStyle: 'short', timeStyle: 'short' });
}

export function wsUrl(path) {
  return 'wss://' + location.host + path;
}
