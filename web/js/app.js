import { api, h, state, toast, AuthError, card, pageHead, placeholder, meter, fmtBytes, fmtMB, fmtNum, fmtPct, fmtKbit, fmtSince, fmtDate } from './util.js';
import { icon } from './icons.js';
import { sparkline, areaChart, newSvg } from './charts.js';
import { remoteView } from './remote.js';
import { filesView } from './files.js';
import { termView } from './term.js';
import { procsView } from './procs.js';

const $ = (id) => document.getElementById(id);
let cleanup = null; // Aufräumfunktion der aktuellen Ansicht (WebSockets, Timer)

// ------------------------------------------------------------------ Menü (Aufbau wie RemotelyAnywhere)

const soon = (...labels) => labels.map((label) => ({ label, soon: true }));
const NAV = [
  { id: 'dashboard', label: 'Dashboard', icon: 'dashboard' },
  { id: 'remote', label: 'Fernsteuerung', icon: 'remote', need: 'remote' },
  { id: 'files', label: 'Dateitransfer', icon: 'files', need: 'admin' },
  { label: 'Desktopfreigabe', icon: 'share', soon: true },
  { label: 'Dialog', icon: 'chat', soon: true },
  { label: 'Computerverwaltung', icon: 'manage', children: [
    ...soon('Benutzerverwaltung', 'Ereignisanzeige', 'Dienste'),
    { id: 'procs', label: 'Prozesse', need: 'admin' },
    ...soon('Treiber', 'Registrierungseditor'),
    { id: 'term', label: 'Eingabeaufforderung', need: 'shells' },
    ...soon('Neustartoptionen'),
    { id: 'monitor', label: 'Host-Bildschirmüberwachung', need: 'remote' },
  ] },
  { label: 'Computereinstellungen', icon: 'settings', children: soon('Umgebungsvariablen', 'Virtueller Speicher', 'Zeit', 'Freigegebene Ordner', 'Automatische Prioritäten') },
  { label: 'Serverfunktionen', icon: 'server', children: soon('Portweiterleitung', 'Portweiterleitung – Status', 'Active Directory') },
  { label: 'Geplante Tasks & Meldungen', icon: 'tasks', children: soon('Meldungen per E-Mail', 'Geplante Tasks') },
  { label: 'Leistungsinformationen', icon: 'perf', children: [
    { id: 'perf', label: 'Leistungsübersicht' },
    ...soon('Laufwerkskapazität', 'Laufwerke & Partitionen', 'Geöffnete TCP/IP-Ports', 'Geöffnete Dateien', 'Geladene DLLs',
      'Installierte Anwendungen', 'Motherboardstatus', 'Geladene Gerätetreiber'),
  ] },
  { label: 'Sicherheit', icon: 'security', children: [
    ...soon('Zugriffssteuerung', 'IP-Adressen sperren', 'IP-Filterung'),
    { id: 'journal', label: 'remotelyOxygen-Protokoll', need: 'admin' },
    ...soon('Zertifikat (TLS)', 'Windows-Kennwort', 'Aktive Sitzungen'),
  ] },
  { label: 'Einstellungen', icon: 'prefs', children: soon('Erscheinungsbild', 'Netzwerk', 'Protokollierung', 'Fernsteuerung', 'Erweiterte Optionen') },
  { id: 'about', label: 'Über remotelyOxygen', icon: 'info' },
  { id: 'logout', label: 'Abmelden', icon: 'logout' },
];

const views = { dashboard: dashboardView, remote: remoteView, monitor: (m, me) => remoteView(m, me, { monitor: true }), files: filesView, term: termView, procs: procsView,
  perf: perfView, journal: journalView, about: aboutView };

function allowed(item) {
  const me = state.me;
  if (!item.need) return true;
  if (item.need === 'admin') return me.role === 'admin';
  const f = me.features[item.need];
  return !!f && (!Array.isArray(f) || f.length > 0);
}

function navButton(item, sub) {
  if (item.soon) {
    return h('span', { class: 'nav-item soon', title: item.label + ' – folgt in einer späteren Version' },
      sub ? null : icon(item.icon), h('span', { class: 'lbl' }, item.label), h('span', { class: 'badge soon' }, 'bald'));
  }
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
      const kids = item.children.filter((c) => c.soon || allowed(c));
      const allSoon = !kids.some((c) => !c.soon);
      const head = h('button', { class: 'nav-item' + (allSoon ? ' soonish' : ''), 'aria-expanded': 'false', title: allSoon ? item.label + ' – folgt in einer späteren Version' : item.label },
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
  if (cleanup) { cleanup(); cleanup = null; }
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

$('login-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const b = e.submitter;
  if (b) b.disabled = true;
  try {
    const r = await fetch('/auth/login', {
      method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ user: $('login-user').value, password: $('login-pass').value }),
    });
    $('login-pass').value = '';
    if (!r.ok) {
      $('login-error').textContent = r.status === 429 ? 'Zu viele Fehlversuche. Bitte später erneut versuchen.' : 'Benutzername oder Kennwort ist falsch.';
      $('login-error').classList.remove('hidden');
      return;
    }
    history.replaceState(null, '', '/#/dashboard');
    await start();
  } finally {
    if (b) b.disabled = false;
  }
});

async function logout() {
  try { await api('/auth/logout', { method: 'POST' }); } catch (_) { /* egal */ }
  state.me = null;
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

function route() {
  const name = (location.hash.replace(/^#\/?/, '') || 'dashboard').split('?')[0];
  let view = views[name] ? name : 'dashboard';
  const item = NAV.flatMap((i) => (i.children ? i.children : [i])).find((i) => i.id === view);
  if (item && !allowed(item)) view = 'dashboard';
  for (const a of document.querySelectorAll('#nav a[data-view]')) {
    const act = a.dataset.view === view;
    a.classList.toggle('active', act);
    if (act) {
      for (const g of document.querySelectorAll('#nav .nav-group.open')) if (!g.contains(a)) g.classList.remove('open');
      a.closest('.nav-group')?.classList.add('open');
    }
  }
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
  if (e instanceof AuthError) { showLogin('Ihre Sitzung ist abgelaufen. Bitte melden Sie sich erneut an.'); return; }
  toast(e.message || String(e), true);
}
window.addEventListener('unhandledrejection', (e) => { handleError(e.reason); e.preventDefault(); });

async function start() {
  try {
    [state.me, state.info] = await Promise.all([api('/api/me'), api('/api/sys/info')]);
  } catch (e) {
    if (e instanceof AuthError) { showLogin(); return; }
    throw e;
  }
  $('login').classList.add('hidden');
  $('app').classList.remove('hidden');
  buildNav();
  refreshMini().catch(() => {});
  stopMini();
  miniTimer = setInterval(() => refreshMini().catch(handleError), 4000);
  route();
}

// Nur echte Eingaben verlängern die Sitzung, kein Dashboard-Polling.
let lastActivity = -Infinity;
function reportActivity(event) {
  if (!event.isTrusted || !state.me || document.hidden || performance.now() - lastActivity < 15000) return;
  lastActivity = performance.now();
  api('/api/activity', { method: 'POST' }).catch(handleError);
}
for (const type of ['pointerdown', 'pointermove', 'keydown', 'wheel', 'input']) {
  window.addEventListener(type, reportActivity, { passive: true, capture: true });
}

window.addEventListener('hashchange', () => { if (state.me) route(); });
start();

// ------------------------------------------------------------------ Dashboard (Kästen wie bei RA, zwei Spalten)

const ACTIONS = {
  'login.ok': 'Anmeldung', 'login.fail': 'Anmeldung fehlgeschlagen', 'login.blocked': 'Anmeldung gesperrt', logout: 'Abmeldung',
  'files.upload': 'Datei hochgeladen', 'files.download': 'Datei heruntergeladen', 'files.mkdir': 'Ordner angelegt',
  'files.rename': 'Umbenannt', 'files.delete': 'Gelöscht', 'term.start': 'Eingabeaufforderung geöffnet',
  'term.end': 'Eingabeaufforderung geschlossen', 'remote.start': 'Fernsteuerung gestartet', 'remote.end': 'Fernsteuerung beendet',
  'sys.kill': 'Prozess beendet',
};
const okAction = (a) => !a.startsWith('login.fail') && !a.startsWith('login.blocked');
// Protokoll-Details lesbar auf Deutsch
const DETAIL = {
  seconds: (v) => 'Dauer ' + fmtNum(Number(v)) + ' s',
  shell: (v) => 'Shell ' + v,
  viewOnly: (v) => (v === 'true' ? 'nur ansehen' : 'mit Eingabe'),
  source: (v) => 'über ' + (v === 'windows' ? 'Windows-Konto' : v === 'oidc' ? 'Single Sign-On' : v),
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

  const evC = card('events', 'Ereignisse', { tools: [h('select', { disabled: true }, h('option', {}, 'Erste 5'))] });
  evC.body.append(placeholder('Windows-Ereignisanzeige folgt mit dem Windows-Dienst (Phase 2).'));
  left.append(evC.el);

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
    areaChart(svg, [{ values: ins, cls: 'in' }, { values: outs, cls: 'out' }], { unit: (v) => fmtNum(v, v < 10 ? 1 : 0) });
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

  const taskC = card('tasks', 'Geplante Tasks', { tools: [h('select', { disabled: true }, h('option', {}, 'Letzte 5'))] });
  taskC.body.append(placeholder('Aufgabenplanung folgt mit dem Windows-Dienst (Phase 2).'));
  right.append(taskC.el);

  if (admin) {
    const accC = card('access', 'Zuletzt erfolgte Zugriffe', { closed: true });
    const accB = h('tbody');
    accC.body.append(h('table', {}, h('thead', {}, h('tr', {}, h('th'), h('th', {}, 'Zeitpunkt'), h('th', {}, 'Benutzer'), h('th', {}, 'Adresse'))), accB));
    right.append(accC.el);
    every(15000, () => accC.isOpen() && api('/api/audit/recent?n=10&prefix=login.').then((l) => accB.replaceChildren(...eventRows(l, false))).catch(handleError));
    accC.el.addEventListener('toggle', (e) => e.detail && api('/api/audit/recent?n=10&prefix=login.').then((l) => accB.replaceChildren(...eventRows(l, false))));
  }
  const hfC = card('hotfix', 'Installierte Hotfixes', { closed: true });
  hfC.body.append(placeholder('Liste der Windows-Updates folgt mit dem Windows-Dienst (Phase 2).'));
  right.append(hfC.el);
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
  const filter = h('select', {}, ...[['', 'Alle Ereignisse'], ['login.', 'Anmeldungen'], ['files.', 'Dateien'], ['remote.', 'Fernsteuerung'], ['term.', 'Eingabeaufforderung'], ['sys.', 'Prozesse']]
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
