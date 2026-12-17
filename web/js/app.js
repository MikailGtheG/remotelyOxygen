import { api, h, state, toast, AuthError, fmtBytes, fmtDuration } from './util.js';
import { remoteView } from './remote.js';
import { filesView } from './files.js';
import { termView } from './term.js';
import { procsView } from './procs.js';

const $ = (id) => document.getElementById(id);
let cleanup = null; // Aufräumfunktion der aktuellen Ansicht (WebSockets, Timer)

const views = {
  overview: overviewView,
  remote: remoteView,
  files: filesView,
  term: termView,
  procs: procsView,
};

// ------------------------------------------------------------------ Anmeldung

async function showLogin(message) {
  $('app').classList.add('hidden');
  $('login').classList.remove('hidden');
  $('login-host').textContent = location.host;
  const err = $('login-error');
  const q = new URLSearchParams(location.search).get('fehler');
  const msg = message || (q === 'sso' ? 'Anmeldung über SSO fehlgeschlagen.' : q === 'rolle' ? 'Dein Konto hat keinen Zugang zu diesem Rechner.' : '');
  err.textContent = msg;
  err.classList.toggle('hidden', !msg);
  let m = {};
  try { m = await api('/auth/methods'); } catch (_) { /* Agent nicht erreichbar */ }
  $('login-password').classList.toggle('hidden', !m.password);
  $('login-oidc').classList.toggle('hidden', !m.oidc);
  $('login-sep').classList.toggle('hidden', !(m.password && m.oidc));
  if (m.oidc) $('login-oidc').textContent = 'Anmelden mit ' + m.oidc.name;
  if (m.password) $('login-user').focus();
}

$('login-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const btn = e.submitter;
  btn.disabled = true;
  try {
    const r = await fetch('/auth/login', {
      method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ user: $('login-user').value, password: $('login-pass').value }),
    });
    $('login-pass').value = '';
    if (!r.ok) {
      const err = $('login-error');
      err.textContent = r.status === 429 ? 'Zu viele Fehlversuche. Bitte später erneut versuchen.' : 'Anmeldung fehlgeschlagen.';
      err.classList.remove('hidden');
      return;
    }
    history.replaceState(null, '', '/' + location.hash);
    await start();
  } finally {
    btn.disabled = false;
  }
});

$('logout').addEventListener('click', async () => {
  try { await api('/auth/logout', { method: 'POST' }); } catch (_) { /* egal */ }
  state.me = null;
  if (cleanup) { cleanup(); cleanup = null; }
  showLogin('Abgemeldet.');
});

// ------------------------------------------------------------------ Navigation

function route() {
  const name = (location.hash.replace(/^#\/?/, '') || 'overview').split('?')[0];
  const view = views[name] ? name : 'overview';
  for (const a of document.querySelectorAll('.side a[data-view]')) a.classList.toggle('active', a.dataset.view === view);
  if (cleanup) { cleanup(); cleanup = null; }
  const main = $('main');
  main.replaceChildren();
  try {
    cleanup = views[view](main, state.me) || null;
  } catch (e) {
    handleError(e);
  }
}

export function handleError(e) {
  if (e instanceof AuthError) { showLogin('Sitzung abgelaufen – bitte neu anmelden.'); return; }
  toast(e.message || String(e), true);
}
window.addEventListener('unhandledrejection', (e) => { handleError(e.reason); e.preventDefault(); });

async function start() {
  try {
    state.me = await api('/api/me');
  } catch (e) {
    if (e instanceof AuthError) { showLogin(); return; }
    throw e;
  }
  const me = state.me;
  $('login').classList.add('hidden');
  $('app').classList.remove('hidden');
  $('me-name').textContent = me.name;
  $('me-role').textContent = me.role === 'admin' ? 'Admin' : 'Nur ansehen';
  for (const a of document.querySelectorAll('.side a[data-feature]')) {
    const f = me.features[a.dataset.feature];
    a.classList.toggle('hidden', !f || (Array.isArray(f) && !f.length));
  }
  route();
}

window.addEventListener('hashchange', () => { if (state.me) route(); });
start();

// ------------------------------------------------------------------ Übersicht

function overviewView(main, me) {
  const grid = h('div', { class: 'grid' });
  const page = h('div', { class: 'page' }, h('h1', {}, 'Übersicht'), grid);
  main.append(page);
  const tile = (k, v, extra) => h('div', { class: 'tile' }, h('div', { class: 'k' }, k), h('div', { class: 'v' }, v), extra || null);
  let timer = 0;
  async function load() {
    const i = await api('/api/sys/info');
    const used = i.mem_total ? (i.mem_total - i.mem_free) / i.mem_total : 0;
    const meter = h('div', { class: 'meter' }, h('div'));
    meter.firstChild.style.width = Math.round(used * 100) + '%';
    grid.replaceChildren(
      tile('Rechner', i.hostname),
      tile('Betriebssystem', i.os + ' · ' + i.arch),
      tile('Laufzeit', fmtDuration(i.uptime_ns / 1e9)),
      tile('Prozessoren', String(i.cpus)),
      tile('Arbeitsspeicher', fmtBytes(i.mem_total - i.mem_free) + ' von ' + fmtBytes(i.mem_total), meter),
      tile('Angemeldet als', me.name + ' (' + (me.source === 'oidc' ? 'SSO' : 'Windows') + ')'),
      tile('remotelyOxygen', i.version),
    );
  }
  load().catch(handleError);
  timer = setInterval(() => load().catch(handleError), 10000);
  return () => clearInterval(timer);
}
