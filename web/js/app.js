import { api, h, state, toast, AuthError, card, pageHead, meter, fmtBytes, fmtMB, fmtNum, fmtPct, fmtKbit, fmtSince, fmtDate } from './util.js';
import { icon } from './icons.js';
import { sparkline, areaChart, newSvg } from './charts.js';
import { remoteView } from './remote.js';
import { filesView } from './files.js';
import { termView } from './term.js';
import { procsView } from './procs.js';
import { manageViews } from './views/manage.js';
import { settingsViews, applyTheme } from './views/settings.js';
import { serverViews } from './views/server.js';
import { perfViews } from './views/perf.js';
import { securityViews } from './views/security.js';
import { stateTag } from './ui.js';
import { startChat, stopChat } from './chat.js';
import * as credential from './credential.js';

if (!window.fetch || !window.WebSocket || !window.Promise || !window.AbortController ||
    !window.TextDecoder || !Element.prototype.replaceChildren) {
  document.getElementById('browser-check')?.classList.add('show');
  throw new Error('Nicht unterstützter Browser');
}
document.getElementById('browser-check')?.remove();
applyTheme();

const $ = (id) => document.getElementById(id);
let cleanup = null; // Aufräumfunktion der aktuellen Ansicht (WebSockets, Timer)

// ------------------------------------------------------------------ Menü (Aufbau wie RemotelyAnywhere)

// Aufbau und Reihenfolge wie RemotelyAnywhere 12 (Menü „ADMIN“). need: admin | remote | shells | windows
const NAV = [
  { id: 'dashboard', label: 'Dashboard', icon: 'dashboard' },
  { id: 'remote', label: 'Fernsteuerung', icon: 'remote', need: 'remote' },
  { id: 'files', label: 'Dateitransfer', icon: 'files', need: 'admin' },
  { id: 'share', label: 'Desktopfreigabe', icon: 'share', need: 'admin' },
  { id: 'dialog', label: 'Dialog', icon: 'chat', need: 'admin' },
  { label: 'Computerverwaltung', icon: 'manage', children: [
    { id: 'users', label: 'Benutzerverwaltung', need: 'admin' },
    { id: 'events', label: 'Ereignisanzeige', need: 'admin' },
    { id: 'services', label: 'Dienste', need: 'admin' },
    { id: 'procs', label: 'Prozesse', need: 'admin' },
    { id: 'drivers', label: 'Treiber', need: 'admin' },
    { id: 'registry', label: 'Registrierungseditor', need: 'admin' },
    { id: 'term', label: 'Eingabeaufforderung', need: 'shells' },
    { id: 'power', label: 'Neustartoptionen', need: 'admin' },
    { id: 'monitor', label: 'Host-Bildschirmüberwachung', need: 'remote' },
  ] },
  { label: 'Computereinstellungen', icon: 'settings', children: [
    { id: 'env', label: 'Umgebungsvariablen', need: 'admin' },
    { id: 'vmem', label: 'Virtueller Speicher', need: 'admin' },
    { id: 'time', label: 'Zeit', need: 'admin' },
    { id: 'shares', label: 'Freigegebene Ordner', need: 'admin' },
    { id: 'autoprio', label: 'Automatische Prioritäten', need: 'admin' },
  ] },
  { label: 'Serverfunktionen', icon: 'server', children: [
    { id: 'portfwd', label: 'Portweiterleitung', need: 'admin' },
    { id: 'portfwdstatus', label: 'Portweiterleitung – Status', need: 'admin' },
    { id: 'domain', label: 'Active Directory', need: 'admin' },
  ] },
  { label: 'Geplante Tasks & Meldungen', icon: 'tasks', children: [
    { id: 'alerts', label: 'Meldungen per E-Mail', need: 'admin' },
    { id: 'tasks', label: 'Geplante Tasks', need: 'admin' },
  ] },
  { label: 'Leistungsinformationen', icon: 'perf', children: [
    { id: 'perf', label: 'Leistungsübersicht' },
    { id: 'capacity', label: 'Laufwerkskapazität' },
    { id: 'partitions', label: 'Laufwerke & Partitionen' },
    { id: 'ports', label: 'Geöffnete TCP/IP-Ports', need: 'admin' },
    { id: 'openfiles', label: 'Geöffnete Dateien', need: 'admin' },
    { id: 'dlls', label: 'Geladene DLLs', need: 'admin' },
    { id: 'apps', label: 'Installierte Anwendungen', need: 'admin' },
    { id: 'hardware', label: 'Motherboardstatus', need: 'admin' },
    { id: 'devdrivers', label: 'Geladene Gerätetreiber', need: 'admin' },
  ] },
  { label: 'Sicherheit', icon: 'security', children: [
    { id: 'access', label: 'Zugriffssteuerung', need: 'admin' },
    { id: 'adlogin', label: 'AD-Anmeldung', need: 'admin' },
    { id: 'lockout', label: 'IP-Adressen sperren', need: 'admin' },
    { id: 'ipfilter', label: 'IP-Filterung', need: 'admin' },
    { id: 'journal', label: 'remotelyOxygen-Protokoll', need: 'admin' },
    { id: 'tls', label: 'Zertifikat', need: 'admin' },
    { id: 'password', label: 'Windows-Kennwort', need: 'windows' },
    { id: 'sessions', label: 'Aktive Sitzungen', need: 'admin' },
  ] },
  { label: 'Einstellungen', icon: 'prefs', children: [
    { id: 'appearance', label: 'Erscheinungsbild' },
    { id: 'network', label: 'Netzwerk', need: 'admin' },
    { id: 'logging', label: 'Protokollierung', need: 'admin' },
    { id: 'remotecfg', label: 'Fernsteuerung', need: 'admin' },
    { id: 'advanced', label: 'Erweiterte Optionen', need: 'admin' },
    { id: 'updates', label: 'Updates', need: 'admin' },
  ] },
  { id: 'about', label: 'Über remotelyOxygen', icon: 'info' },
  { id: 'logout', label: 'Abmelden', icon: 'logout' },
];

const views = { dashboard: dashboardView, remote: remoteView, monitor: (m, me) => remoteView(m, me, { monitor: true }), files: filesView, term: termView, procs: procsView,
  perf: perfView, journal: journalView, about: aboutView,
  ...manageViews, ...settingsViews, ...serverViews, ...perfViews, ...securityViews };

// Legacy-Agent (Windows XP): Fernsteuerung, Dateitransfer und Info
const LEGACY = new Set(['remote', 'files', 'about', 'logout']);
// Windows-Anmeldebildschirm: nur Fernsteuerung, bis sich jemand am Rechner anmeldet
const SIGNIN = new Set(['remote', 'about', 'logout']);

function allowed(item) {
  const me = state.me;
  if (me.features.guest) return item.id === 'remote' || item.id === 'logout';
  if (me.features.signin && !SIGNIN.has(item.id) && !item.children) return false;
  if (me.features.legacy && !LEGACY.has(item.id) && !item.children) return false;
  if (!item.need) return true;
  if (item.need === 'admin') return me.role === 'admin';
  if (item.need === 'windows') return me.source === 'windows';
  const f = me.features[item.need];
  return !!f && (!Array.isArray(f) || f.length > 0);
}

function navButton(item, sub) {
  if (item.id === 'logout') {
    return h('button', { class: 'nav-item', onclick: logout }, icon(item.icon), h('span', { class: 'lbl' }, item.label));
  }
  return h('a', { class: 'nav-item', href: '#/' + item.id, title: item.label, dataset: { view: item.id } }, sub ? null : icon(item.icon), h('span', { class: 'lbl' }, item.label));
}

function buildNav() {
  const nav = $('nav');
  nav.replaceChildren();
  for (const item of NAV) {
    if (item.children) {
      const kids = item.children.filter((c) => allowed(c));
      if (!kids.length) continue;
      const head = h('button', { class: 'nav-item', 'aria-expanded': 'false', title: item.label },
        icon(item.icon), h('span', { class: 'lbl' }, item.label), icon('chevron', 'chev'));
      const group = h('div', { class: 'nav-group' }, head, h('div', { class: 'nav-sub' }, ...kids.map((c) => navButton(c, true))));
      head.addEventListener('click', () => {
        const open = !group.classList.contains('open');
        for (const g of nav.querySelectorAll('.nav-group.open')) { g.classList.remove('open'); g.firstChild.setAttribute('aria-expanded', 'false'); }
        group.classList.toggle('open', open);
        head.setAttribute('aria-expanded', String(open));
      });
      nav.append(group);
    } else if (allowed(item)) {
      nav.append(navButton(item));
    }
  }
}

// ------------------------------------------------------------------ Anmeldung

async function showLogin(message) {
  state.me = null;
  credential.drop();
  stopChat();
  lastActivity = -Infinity;
  if (cleanup) { try { cleanup(); } catch (_) { /* Ansicht ist schon weg */ } cleanup = null; }
  stopMini();
  $('app').classList.add('hidden');
  $('login').classList.remove('hidden');
  $('li-host').textContent = location.host;
  $('login-foot').textContent = 'Verbindung zu ' + location.hostname + ' · verschlüsselt (HTTPS)';
  const err = $('login-error');
  const q = new URLSearchParams(location.search).get('fehler');
  const msg = message || (q === 'sso' ? 'Die Anmeldung über Single Sign-On ist fehlgeschlagen.' : q === 'rolle' ? 'Ihr Konto hat keinen Zugang zu diesem Computer.' : '');
  err.textContent = msg;
  err.classList.toggle('hidden', !msg);
  let m = {};
  try { m = await api('/auth/methods'); } catch (_) { /* Agent nicht erreichbar */ }
  $('login-password').classList.toggle('hidden', !m.password);
  $('login-sso').classList.toggle('hidden', !m.oidc);
  $('login-target-row').classList.toggle('hidden', !(m.ad && m.ad.local));
  $('login-password-text').textContent = m.ad ? 'Bitte geben Sie Benutzernamen und Kennwort ein.' : 'Bitte geben Sie den Benutzernamen und das Kennwort für diesen Computer ein.';
  const target = $('login-target');
  target.options[1].textContent = m.ad ? 'Domäne ' + m.ad.domain : 'Active Directory';
  let last = '';
  try { last = localStorage.getItem('oxy.login.target') || ''; } catch (_) { /* Speicher gesperrt */ }
  target.value = m.ad && (last === 'ad' || !m.ad.local) ? 'ad' : 'local';
  if (m.oidc) {
    $('login-sso-legend').textContent = 'Single Sign-On · ' + m.oidc.name;
    $('login-sso-text').textContent = 'Mit Ihrem Konto bei ' + m.oidc.name + ' anmelden. Der Anmeldedienst bestätigt Ihre Identität gegenüber diesem Computer.';
  }
  if (m.password) $('login-user').focus();
}

$('login-more').addEventListener('click', () => {
  const open = $('login-info').classList.toggle('hidden');
  $('login-more').textContent = open ? 'Erweiterte Optionen anzeigen »' : '« Erweiterte Optionen ausblenden';
});

function login(user, password) {
  return fetch('/auth/login', {
    method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ user, password, ad: $('login-target').value === 'ad' }),
  });
}

// Der Agent hat gewechselt (Windows-Anmeldung oder -Abmeldung): Funktionen und Menü anpassen. Die offene Ansicht
// bleibt stehen, solange der neue Agent sie anbietet.
export async function refreshMe() {
  const was = !!state.me.features.signin;
  const [me, info] = await Promise.all([api('/api/me'), api('/api/sys/info')]);
  Object.assign(state.me, me); // dasselbe Objekt: offene Ansichten halten einen Verweis darauf
  state.info = info;
  if (was === !!me.features.signin) return;
  buildNav();
  if (me.features.signin) stopChat(); else if (!me.features.legacy) startChat();
  const item = NAV.flatMap((i) => i.children || [i]).find((i) => i.id === shown);
  if (!item || !allowed(item)) { route(); return; }
  history.replaceState(null, '', '/#/' + shown); // Neuladen und Menü führen zur gezeigten Ansicht
  markNav(shown);
}

// Normalerweise gibt der Agent am Anmeldebildschirm die Sitzung weiter. Geht sie doch verloren (Neustart, Abmeldung bei
// Windows), meldet sich die Oberfläche mit dem Kennwort im Arbeitsspeicher selbst wieder an.
let resuming = false;
async function resumeAfterSignIn() {
  if (resuming) return;
  const c = credential.current();
  if (!c) {
    showLogin('Die Verbindung wurde durch die Windows-Anmeldung unterbrochen. Bitte melden Sie sich hier erneut an.');
    return;
  }
  resuming = true;
  try {
    for (const end = Date.now() + 180000; Date.now() < end; await new Promise((r) => setTimeout(r, 1000))) {
      let r;
      try { r = await login(c.user, c.password); } catch (_) { continue; } // Agent startet noch
      if (r.status >= 500) continue;
      if (!r.ok) break;
      try { await refreshMe(); } catch (_) { continue; }
      return;
    }
    showLogin('Der Agent des Windows-Kontos ist noch nicht erreichbar. Bitte melden Sie sich hier erneut an.');
  } finally {
    resuming = false;
  }
}

$('login-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const b = e.submitter;
  if (b) b.disabled = true;
  try {
    const user = $('login-user').value, password = $('login-pass').value;
    $('login-pass').value = '';
    const r = await login(user, password);
    if (!r.ok) {
      $('login-error').textContent = r.status === 429 ? 'Zu viele Fehlversuche. Bitte später erneut versuchen.'
        : r.status === 502 ? 'Der Domänencontroller ist nicht erreichbar.' : 'Benutzername oder Kennwort ist falsch.';
      $('login-error').classList.remove('hidden');
      return;
    }
    history.replaceState(null, '', '/#/dashboard');
    try { localStorage.setItem('oxy.login.target', $('login-target').value); } catch (_) { /* Speicher gesperrt */ }
    if ($('login-target').value !== 'ad') credential.keep(user, password); // nur Windows-Konten für den Anmeldebildschirm
    await start();
  } finally {
    if (b) b.disabled = false;
  }
});

async function logout() {
  try { await api('/auth/logout', { method: 'POST' }); } catch (_) { /* egal */ }
  state.me = null;
  credential.drop();
  stopChat();
  if (cleanup) { cleanup(); cleanup = null; }
  history.replaceState(null, '', '/');
  showLogin('Sie wurden abgemeldet.');
}

// ------------------------------------------------------------------ Mini-Graph (wie die Lastanzeige oben links bei RA)

let miniTimer = 0;
function stopMini() { clearInterval(miniTimer); miniTimer = 0; }
async function refreshMini() {
  const d = await api('/api/sys/load');
  const s = d.samples;
  sparkline($('mini-svg'), s);
  const last = s[s.length - 1];
  if (last) { $('mini-cpu').textContent = fmtPct(last.cpu); $('mini-mem').textContent = fmtPct(last.mem); }
  state.load = d;
}

// ------------------------------------------------------------------ Navigation

let shown = ''; // gezeigte Ansicht, kann von der Adresse abweichen (z. B. am Anmeldebildschirm)
function route() {
  const name = (location.hash.replace(/^#\/?/, '') || 'dashboard').split('?')[0];
  const home = state.me.features.guest || state.me.features.legacy || state.me.features.signin ? 'remote' : 'dashboard';
  let view = views[name] ? name : home;
  const item = NAV.flatMap((i) => (i.children ? i.children : [i])).find((i) => i.id === view);
  if (!item || !allowed(item)) view = item ? home : view;
  if (state.me.features.guest) view = 'remote';
  shown = view;
  markNav(view);
  if (cleanup) { cleanup(); cleanup = null; }
  const main = $('main');
  main.replaceChildren();
  try {
    cleanup = views[view](main, state.me) || null;
  } catch (e) {
    handleError(e);
  }
}

function markNav(view) {
  for (const a of document.querySelectorAll('#nav a[data-view]')) {
    const act = a.dataset.view === view;
    a.classList.toggle('active', act);
    if (act) {
      for (const g of document.querySelectorAll('#nav .nav-group.open')) if (!g.contains(a)) g.classList.remove('open');
      a.closest('.nav-group')?.classList.add('open');
    }
  }
}

export function handleError(e) {
  if (resuming) return; // Unterbrechung während der Übergabe ist normal
  if (e instanceof AuthError) { signedOut(); return; }
  if (state.offline && e instanceof TypeError) return; // die Fernsteuerung zeigt die Unterbrechung bereits
  toast(e.message || String(e), true);
}
// Sitzung weg: abgelaufen, oder der Agent hat gewechselt? Nur im zweiten Fall geht es von selbst weiter.
let checking = false;
async function signedOut() {
  if (checking || !state.me) return;
  checking = true;
  try {
    const was = !!state.me.features.signin;
    const m = await api('/auth/methods').catch(() => null);
    if (!state.me) return;
    if (was || m && m.signin) { resumeAfterSignIn(); return; }
    showLogin('Ihre Sitzung ist abgelaufen. Bitte melden Sie sich erneut an.');
  } finally { checking = false; }
}
// Nur echte Eingaben halten die Sitzung offen (Maus, Tastatur, auch in Fernsteuerung und Terminal).
// Abfragen im Hintergrund zählen bewusst nicht; höchstens eine Meldung alle 60 Sekunden.
let lastActivity = -Infinity;
function reportActivity(e) {
  if (!e.isTrusted || !state.me || document.hidden) return;
  const now = performance.now();
  if (now - lastActivity < 60000) return;
  lastActivity = now;
  api('/api/activity', { method: 'POST' }).catch(handleError);
}
for (const type of ['pointerdown', 'pointermove', 'keydown', 'wheel']) {
  window.addEventListener(type, reportActivity, { passive: true, capture: true });
}

window.addEventListener('unhandledrejection', (e) => { handleError(e.reason); e.preventDefault(); });

// Einladungslink: https://rechner:2000/#/einladung/<id>.<geheimnis> – einlösen, dann zur Fernsteuerung
async function redeemInvite() {
  const m = location.hash.match(/^#\/einladung\/([A-Za-z0-9_-]+\.[A-Za-z0-9_-]+)$/);
  if (!m) return false;
  history.replaceState(null, '', '/#/remote'); // Geheimnis sofort aus Adresse und Verlauf entfernen
  const r = await fetch('/auth/invite', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ token: m[1] }) });
  if (!r.ok) { await showLogin((await r.text()).trim()); return true; }
  return false;
}

async function start() {
  if (await redeemInvite()) return;
  try {
    [state.me, state.info] = await Promise.all([api('/api/me'), api('/api/sys/info')]);
  } catch (e) {
    if (e instanceof AuthError) { showLogin(); return; }
    throw e;
  }
  $('login').classList.add('hidden');
  $('app').classList.remove('hidden');
  buildNav();
  if (!state.me.features.legacy && !state.me.features.signin) startChat();
  stopMini();
  $('app').classList.toggle('guest', !!state.me.features.guest);
  if (!state.me.features.guest) { // Gäste sehen nur die Fernsteuerung
    refreshMini().catch(() => {});
    miniTimer = setInterval(() => refreshMini().catch(handleError), 4000);
  }
  route();
}

window.addEventListener('hashchange', () => { if (state.me) route(); });
start();

// ------------------------------------------------------------------ Dashboard (Kästen wie bei RA, zwei Spalten)

const ACTIONS = {
  'login.ok': 'Anmeldung', 'login.fail': 'Anmeldung fehlgeschlagen', 'login.blocked': 'Anmeldung gesperrt', logout: 'Abmeldung',
  'files.upload': 'Datei hochgeladen', 'files.download': 'Datei heruntergeladen', 'files.mkdir': 'Ordner angelegt',
  'files.rename': 'Umbenannt', 'files.delete': 'Gelöscht', 'term.start': 'Eingabeaufforderung geöffnet',
  'term.end': 'Eingabeaufforderung geschlossen', 'remote.start': 'Fernsteuerung gestartet', 'remote.end': 'Fernsteuerung beendet',
  'remote.signin': 'Am Rechner angemeldet', 'remote.signin.fail': 'Anmeldung am Rechner fehlgeschlagen',
  'sys.kill': 'Prozess beendet', 'files.attr': 'Attribute geändert',
  'admin.service': 'Dienst gesteuert', 'admin.registry.set': 'Registrierungswert gesetzt', 'admin.registry.delete': 'Registrierung gelöscht',
  'admin.registry.create': 'Registrierungsschlüssel erstellt', 'admin.user': 'Benutzerkonto geändert', 'admin.power': 'Neustartoption ausgelöst',
  'admin.env': 'Umgebungsvariable geändert', 'admin.task': 'Geplante Aufgabe gesteuert', 'admin.message': 'Nachricht an Benutzer',
  'admin.priority': 'Priorität geändert', 'remote.clipboard.get': 'Zwischenablage gelesen', 'remote.clipboard.set': 'Zwischenablage gesetzt',
  'security.session.kill': 'Sitzung beendet', 'security.lockout': 'Sperrregeln geändert', 'security.unblock': 'Sperre aufgehoben',
  'security.ipfilter': 'IP-Filter geändert', 'security.access': 'Zugriffssteuerung geändert', 'security.ad': 'AD-Anmeldung geändert', 'security.ad.test': 'AD-Anmeldung geprüft', 'security.tls.upload': 'Zertifikat ersetzt',
  'security.tls.regenerate': 'Zertifikat neu erzeugt', 'account.password': 'Kennwort geändert', 'account.password.fail': 'Kennwortänderung fehlgeschlagen',
  'settings.general': 'Einstellungen geändert', 'settings.update': 'Update-Einstellungen geändert', 'settings.portfwd': 'Portweiterleitung geändert',
  'settings.autoprio': 'Automatische Prioritäten geändert', 'settings.alerts': 'Meldungen geändert', 'settings.alerts.test': 'Testmeldung gesendet',
  'invite.create': 'Einladung erstellt', 'invite.revoke': 'Einladung widerrufen', 'invite.fail': 'Einladung abgelehnt',
  'update.download': 'Update heruntergeladen', 'update.install': 'Update installiert', 'update.committed': 'Update bestätigt', 'update.manual': 'Update gestartet',
  'portfwd.connect': 'Portweiterleitung benutzt',
};
const okAction = (a) => !/\.fail$|^login\.blocked$/.test(a);
// Protokoll-Details lesbar auf Deutsch
const DETAIL = {
  seconds: (v) => 'Dauer ' + fmtNum(Number(v)) + ' s',
  shell: (v) => 'Shell ' + v,
  viewOnly: (v) => (v === 'true' ? 'nur ansehen' : 'mit Eingabe'),
  source: (v) => 'über ' + (v === 'windows' ? 'Windows-Konto' : v === 'oidc' ? 'Single Sign-On' : v === 'ad' ? 'Active Directory' : v),
  path: (v) => v, from: (v) => 'von ' + v, to: (v) => 'nach ' + v,
  bytes: (v) => fmtBytes(Number(v)), resumed_at: (v) => 'fortgesetzt ab ' + fmtBytes(Number(v)),
  recursive: (v) => (v === 'true' ? 'mit Inhalt' : ''), trash: (v) => (v === 'true' ? 'in den Papierkorb' : ''),
  zip: () => 'als ZIP', pid: (v) => 'PID ' + v, name: (v) => v, force: (v) => (v === 'true' ? 'erzwungen' : ''),
  reason: (v) => v, user: (v) => 'Benutzer ' + v,
};
const detailText = (e) => Object.entries(e.detail || {}).filter(([k]) => k !== 'role')
  .map(([k, v]) => (DETAIL[k] ? DETAIL[k](String(v)) : k + ': ' + v)).filter(Boolean).join(' · ');

function sysInfoTable(i) {
  const memPct = i.mem_total ? (i.mem_total - i.mem_free) / i.mem_total * 100 : 0;
  const comPct = i.commit_total ? (i.commit_total - i.commit_free) / i.commit_total * 100 : 0;
  const row = (k, v) => h('tr', {}, h('td', {}, k), h('td', {}, v));
  return h('table', { class: 'kv' }, h('tbody', {},
    h('tr', { class: 'head' }, h('td', { colspan: '2' }, i.os + ' · ' + i.arch)),
    row('Computername', i.hostname),
    row('CPU', (i.cpu_model || 'unbekannt') + ' (' + i.cpus + ' Kerne)'),
    row('Physischer Speicher', meter(memPct, fmtPct(memPct) + ' (Gesamt: ' + fmtMB(i.mem_total) + ')')),
    row('Zugesicherter Speicher', meter(comPct, fmtPct(comPct) + ' (Gesamt: ' + fmtMB(i.commit_total) + ')')),
    row('Zuletzt gestartet', fmtSince(i.uptime_ns / 1e9)),
    row('Interaktiver Benutzer', i.interactive_user || '–'),
    row('remotelyOxygen', i.version)));
}

function eventRows(list, withDetail) {
  if (!list.length) return [h('tr', {}, h('td', { colspan: withDetail ? '4' : '4', class: 'muted' }, 'Keine Einträge'))];
  return list.map((e) => h('tr', {},
    h('td', {}, h('span', { class: 'ev ' + (okAction(e.action) ? (e.action.startsWith('login') ? 'ok' : 'info') : 'fail') }, okAction(e.action) ? '✓' : '!')),
    h('td', {}, fmtDate(e.time, withDetail)),
    h('td', withDetail ? {} : { class: 'name' }, withDetail ? (ACTIONS[e.action] || e.action) : (e.user || '–')),
    h('td', withDetail ? { title: (e.user || '') + ' ' + detailText(e) } : { class: 'name' },
      withDetail ? [h('b', { class: 'usr' }, e.user || '–'), detailText(e) ? h('span', { class: 'muted' }, ' · ' + detailText(e)) : null] : (e.ip || ''))));
}

function dashboardView(main, me) {
  const admin = me.role === 'admin';
  const page = h('div', { class: 'page' }, pageHead('dashboard', 'Dashboard'));
  const left = h('div', { class: 'col' }), right = h('div', { class: 'col' });
  page.append(h('div', { class: 'cols' }, left, right));
  main.append(page);
  const timers = [];
  const every = (ms, fn) => { fn(); timers.push(setInterval(() => { if (!document.hidden) fn(); }, ms)); };

  // --- links: Systeminformationen, Ereignisse, Prozesse
  const sysC = card('sys', 'Systeminformationen');
  left.append(sysC.el);
  every(10000, () => api('/api/sys/info').then((i) => { state.info = i; sysC.body.replaceChildren(sysInfoTable(i)); }).catch(handleError));

  if (admin) {
    const evN = h('select', { title: 'Anzahl' }, ...[5, 10, 20].map((n) => h('option', { value: n }, 'Erste ' + n)));
    const evC = card('events', 'Ereignisse', { tools: [evN] });
    const evB = h('tbody');
    evC.body.append(h('table', { class: 'fixed' }, h('colgroup', {}, h('col', { class: 'w-m' }), h('col', { class: 'w-l' }), h('col')),
      h('thead', {}, h('tr', {}, h('th', {}, 'Ebene'), h('th', {}, 'Zeitpunkt'), h('th', {}, 'Quelle / Meldung'))), evB));
    left.append(evC.el);
    const loadEv = () => api('/api/admin/eventlogs').then((logs) => logs.length ? api('/api/admin/events?log=' + encodeURIComponent(logs[0].k) + '&level=warning&n=' + evN.value) : [])
      .then((ev) => evB.replaceChildren(...(ev.length ? ev.map((e) => h('tr', {}, h('td', {}, stateTag(e.level)), h('td', {}, fmtDate(e.time)),
        h('td', { class: 'clip', title: e.message }, h('b', {}, e.source), ' · ', (e.message || '').split('\n')[0]))) : [h('tr', {}, h('td', { colspan: '3', class: 'muted' }, 'Keine Warnungen oder Fehler'))])))
      .catch((e) => evB.replaceChildren(h('tr', {}, h('td', { colspan: '3', class: 'muted' }, e.message))));
    evN.addEventListener('change', loadEv);
    every(60000, loadEv);
  }

  if (admin) {
    const nSel = h('select', { title: 'Anzahl' }, ...[5, 10, 20].map((n) => h('option', { value: n }, 'Erste ' + n)));
    const tb = h('tbody');
    const prC = card('procs', 'Prozesse', { tools: [nSel] });
    prC.body.append(h('table', {}, h('thead', {}, h('tr', {}, h('th', {}, 'Name'), h('th', {}, 'CPU %'), h('th', { class: 'num' }, 'RAM-Nutzung'))), tb));
    left.append(prC.el);
    const load = () => api('/api/sys/procs?sort=cpu&limit=' + nSel.value).then((ps) => tb.replaceChildren(...ps.map((p) =>
      h('tr', {}, h('td', { class: 'name' }, p.name), h('td', {}, meter(p.cpu, fmtNum(p.cpu, 0) + ' %')), h('td', { class: 'num' }, fmtNum(p.mem / 1024, 0) + ' KB'))))).catch(handleError);
    nSel.addEventListener('change', load);
    every(5000, load);
  }

  // --- rechts: Netzwerkdatenverkehr, Laufwerke, Geplante Tasks, (eingeklappt) Zugriffe, Hotfixes, Journal
  const netC = card('net', 'Netzwerkdatenverkehr');
  const svg = newSvg('chart');
  const maxIn = h('span', { class: 'v' }, '–'), maxOut = h('span', { class: 'v' }, '–');
  netC.body.classList.add('pad');
  netC.body.append(
    h('div', { class: 'legend' }, h('span', {}, h('i', { class: 'k cpu' }), 'Eingehend'), h('span', {}, h('i', { class: 'k mem' }), 'Ausgehend')),
    svg,
    h('div', { class: 'chart-form' },
      h('span', { class: 'muted' }, 'Quelle'), h('select', { disabled: true }, h('option', {}, 'Σ Gesamt')),
      h('span', { class: 'muted' }, 'Detailstufe'), h('select', { disabled: true }, h('option', {}, '2 Sekunden')),
      h('span', { class: 'muted' }, 'Max. eingehend'), h('span', {}, maxIn, ' kbit/s'),
      h('span', { class: 'muted' }, 'Max. ausgehend'), h('span', {}, maxOut, ' kbit/s')));
  right.append(netC.el);
  every(4000, () => api('/api/sys/load').then((d) => {
    const ins = d.samples.map((x) => x.in * 8 / 1000), outs = d.samples.map((x) => x.out * 8 / 1000);
    areaChart(svg, [{ values: ins, cls: 'in' }, { values: outs, cls: 'out' }], { unit: (v) => fmtNum(v, v > 0 && v < 10 ? 1 : 0) });
    maxIn.textContent = fmtKbit(Math.max(0, ...d.samples.map((x) => x.in)));
    maxOut.textContent = fmtKbit(Math.max(0, ...d.samples.map((x) => x.out)));
  }).catch(handleError));

  const drC = card('drives', 'Laufwerke');
  const drB = h('tbody');
  drC.body.append(h('table', {}, h('thead', {}, h('tr', {}, h('th', {}, 'Laufwerk'), h('th', { class: 'num' }, 'Größe'), h('th', { class: 'num' }, 'Frei'), h('th', {}, 'Nutzung in %'))), drB));
  right.append(drC.el);
  every(30000, () => api('/api/sys/drives').then((ds) => drB.replaceChildren(...ds.map((d) => {
    const used = d.total ? (d.total - d.free) / d.total * 100 : 0;
    return h('tr', {}, h('td', {}, h('span', { class: 'dirlink' }, icon('drive'), d.name, d.fs ? h('span', { class: 'muted' }, d.fs) : null)),
      h('td', { class: 'num' }, fmtBytes(d.total)), h('td', { class: 'num' }, fmtBytes(d.free)), h('td', {}, meter(used, fmtPct(used))));
  }))).catch(handleError));

  if (admin) {
    const taskC = card('tasks', 'Geplante Tasks', { tools: [h('a', { class: 'more', href: '#/tasks' }, 'Alle anzeigen')] });
    const tB = h('tbody');
    taskC.body.append(h('table', { class: 'fixed' }, h('colgroup', {}, h('col'), h('col', { class: 'w-m' }), h('col', { class: 'w-l' })),
      h('thead', {}, h('tr', {}, h('th', {}, 'Aufgabe'), h('th', {}, 'Status'), h('th', {}, 'Nächste Ausführung'))), tB));
    right.append(taskC.el);
    every(120000, () => api('/api/admin/tasks').then((ts) => tB.replaceChildren(...(ts.length ? ts.slice(0, 5).map((x) => h('tr', {}, h('td', { class: 'clip' }, h('b', {}, x.name)),
      h('td', {}, stateTag(x.state)), h('td', {}, fmtDate(x.next_run) || x.next_run || '–'))) : [h('tr', {}, h('td', { colspan: '3', class: 'muted' }, 'Keine Aufgaben'))])))
      .catch((e) => tB.replaceChildren(h('tr', {}, h('td', { colspan: '3', class: 'muted' }, e.message)))));
  }

  if (admin) {
    const accC = card('access', 'Zuletzt erfolgte Zugriffe', { closed: true });
    const accB = h('tbody');
    accC.body.append(h('table', {}, h('thead', {}, h('tr', {}, h('th'), h('th', {}, 'Zeitpunkt'), h('th', {}, 'Benutzer'), h('th', {}, 'Adresse'))), accB));
    right.append(accC.el);
    every(15000, () => accC.isOpen() && api('/api/audit/recent?n=10&prefix=login.').then((l) => accB.replaceChildren(...eventRows(l, false))).catch(handleError));
    accC.el.addEventListener('toggle', (e) => e.detail && api('/api/audit/recent?n=10&prefix=login.').then((l) => accB.replaceChildren(...eventRows(l, false))));
  }
  if (admin) {
    const hfC = card('hotfix', 'Installierte Hotfixes', { closed: true });
    const hfB = h('tbody');
    hfC.body.append(h('table', {}, h('thead', {}, h('tr', {}, h('th', {}, 'Update'), h('th', {}, 'Art'), h('th', {}, 'Installiert am'))), hfB));
    right.append(hfC.el);
    const loadHf = () => api('/api/admin/hotfixes').then((l) => hfB.replaceChildren(...(l.length ? l.slice(0, 10).map((x) => h('tr', {}, h('td', {}, h('b', {}, x.name)), h('td', {}, x.version), h('td', {}, x.installed))) : [h('tr', {}, h('td', { colspan: '3', class: 'muted' }, 'Keine Einträge'))])))
      .catch((e) => hfB.replaceChildren(h('tr', {}, h('td', { colspan: '3', class: 'muted' }, e.message))));
    if (hfC.isOpen()) loadHf();
    hfC.el.addEventListener('toggle', (e) => e.detail && loadHf());
  }
  if (admin) {
    const joC = card('journal', 'Journal', { closed: true });
    const joB = h('tbody');
    joC.body.append(h('table', {}, h('thead', {}, h('tr', {}, h('th'), h('th', {}, 'Zeitpunkt'), h('th', {}, 'Aktion'), h('th', {}, 'Benutzer / Details'))), joB));
    right.append(joC.el);
    const loadJ = () => api('/api/audit/recent?n=15').then((l) => joB.replaceChildren(...eventRows(l, true))).catch(handleError);
    every(15000, () => joC.isOpen() && loadJ());
    joC.el.addEventListener('toggle', (e) => e.detail && loadJ());
  }
  return () => timers.forEach(clearInterval);
}

// ------------------------------------------------------------------ Leistungsinformationen

function perfView(main) {
  const page = h('div', { class: 'page' }, pageHead('perf', 'Leistungsübersicht'));
  const mk = (id, title) => { const c = card(id, title); const svg = newSvg('chart'); c.body.classList.add('pad'); c.body.append(svg); return [c, svg]; };
  const [cpuC, cpuS] = mk('perf-cpu', 'CPU-Last');
  const [memC, memS] = mk('perf-mem', 'Hauptspeicherlast');
  const [netC, netS] = mk('perf-net', 'Netzwerk (kbit/s)');
  netC.el.classList.add('span2');
  page.append(h('div', { class: 'cols' }, cpuC.el, memC.el, netC.el));
  main.append(page);
  const draw = () => api('/api/sys/load').then((d) => {
    const pct = (v) => fmtNum(v, 0) + ' %';
    areaChart(cpuS, [{ values: d.samples.map((x) => x.cpu), cls: 'in' }], { fixedMax: 100, unit: pct });
    areaChart(memS, [{ values: d.samples.map((x) => x.mem), cls: 'out' }], { fixedMax: 100, unit: pct });
    areaChart(netS, [{ values: d.samples.map((x) => x.in * 8 / 1000), cls: 'in' }, { values: d.samples.map((x) => x.out * 8 / 1000), cls: 'out' }], { unit: (v) => fmtNum(v, 0) });
  }).catch(handleError);
  draw();
  const t = setInterval(draw, 2000);
  return () => clearInterval(t);
}

// ------------------------------------------------------------------ Sicherheit ▸ Zugriffsprotokoll

function journalView(main) {
  const filter = h('select', {}, ...[['', 'Alle Ereignisse'], ['login.', 'Anmeldungen'], ['files.', 'Dateien'], ['remote.', 'Fernsteuerung'], ['term.', 'Eingabeaufforderung'], ['sys.', 'Prozesse'], ['admin.', 'Computerverwaltung'], ['security.', 'Sicherheit'], ['settings.', 'Einstellungen'], ['invite.', 'Desktopfreigabe'], ['update.', 'Updates']]
    .map(([v, l]) => h('option', { value: v }, l)));
  const tb = h('tbody');
  const c = card('journal-page', 'Protokoll', { tools: [filter] });
  c.body.append(h('div', { class: 'scroll' }, h('table', { class: 'fixed' },
    h('colgroup', {}, h('col', { class: 'j-ic' }), h('col', { class: 'j-dt' }), h('col'), h('col', { class: 'j-us' })),
    h('thead', {}, h('tr', {}, h('th'), h('th', {}, 'Zeitpunkt'), h('th', {}, 'Aktion'), h('th', {}, 'Benutzer / Details'))), tb)));
  main.append(h('div', { class: 'page' }, pageHead('security', 'remotelyOxygen-Protokoll'), c.el));
  const load = () => api('/api/audit/recent?n=200&prefix=' + encodeURIComponent(filter.value)).then((l) => tb.replaceChildren(...eventRows(l, true))).catch(handleError);
  filter.addEventListener('change', load);
  load();
}

// ------------------------------------------------------------------ Über

function aboutView(main) {
  const i = state.info || {};
  const c = card('about', 'Über remotelyOxygen');
  c.body.append(h('div', { class: 'about' }, h('img', { src: '/img/logo-256.png', alt: '' }), h('div', {},
    h('h2', { class: 'wordmark' }, 'remotely', h('b', {}, 'Oxygen')),
    h('p', {}, 'Version ', h('b', {}, i.version || ''), ' · quelloffen unter der GNU Affero General Public License v3.0'),
    h('p', { class: 'muted' }, 'Moderne Fernwartung im Browser – ohne Plugins, mit Windows-Konto oder Single Sign-On.'),
    h('p', { class: 'muted' }, 'Enthält xterm.js (MIT-Lizenz).'))));
  main.append(h('div', { class: 'page' }, pageHead('info', 'Über remotelyOxygen'), c.el));
}
