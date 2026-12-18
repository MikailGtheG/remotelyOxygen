// Computereinstellungen (Umgebungsvariablen, virtueller Speicher, Zeit, Freigaben, automatische Prioritäten)
// und Einstellungen von remotelyOxygen (Erscheinungsbild, Netzwerk, Protokollierung, Fernsteuerung, Erweitert, Updates).
import { h, api, toast, fmtDate, fmtNum, fmtBytes } from '../util.js';
import { icon } from '../icons.js';
import { handleError } from '../app.js';
import { page, table, fill, tool, kv, confirm, dialogForm, post, input, select, check, form, note, stateTag } from '../ui.js';

// ------------------------------------------------------------------ Umgebungsvariablen

function envView(main) {
  const p = page(main, 'Umgebungsvariablen', { sub: 'Variablen des Systems und des angemeldeten Benutzers' });
  const SC = { system: 'System', user: 'Benutzer', process: 'remotelyOxygen-Prozess' };
  const t = table({
    columns: [
      { key: 'name', label: 'Name', width: 'l', render: (v) => h('b', {}, v.name) },
      { key: 'scope', label: 'Bereich', width: 'm', render: (v) => SC[v.scope] || v.scope },
      { key: 'value', label: 'Wert', cls: 'clip mono' },
    ],
    select: true, initialSort: ['name', 1],
    toolbar: [tool('plus', 'Neu …', () => edit(null)), tool('edit', 'Bearbeiten …', () => t.selected() && edit(t.selected())), tool('delete', 'Löschen', del, { danger: true })],
    onOpen: (v) => edit(v),
  });
  p.append(t.el, note('Änderungen gelten für neu gestartete Programme. Laufende Programme behalten ihre bisherigen Werte.'));
  const load = () => fill(t, '/api/admin/env');
  async function edit(v) {
    if (v && v.scope === 'process') return toast('Prozessvariablen lassen sich nicht ändern', true);
    const name = input(v ? v.name : ''), value = h('textarea', { rows: '3', spellcheck: 'false' }), scope = select([['system', 'System'], ['user', 'Benutzer']], v ? v.scope : 'system');
    value.value = v ? v.value : '';
    if (v) { name.disabled = true; scope.disabled = true; }
    if (!(await dialogForm(v ? 'Variable bearbeiten' : 'Neue Variable', [['Name', name], ['Bereich', scope], ['Wert', value, 'Path-Einträge durch Semikolon trennen']], 'Speichern', { wide: true }))) return;
    if (await post('/api/admin/env', { scope: scope.value, name: name.value.trim(), value: value.value, delete: false }, 'Variable gespeichert')) load();
  }
  async function del() {
    const v = t.selected();
    if (!v) return toast('Bitte zuerst eine Variable auswählen', true);
    if (v.scope === 'process') return toast('Prozessvariablen lassen sich nicht löschen', true);
    if (!(await confirm('Variable löschen', ['„' + v.name + '“ (' + SC[v.scope] + ') löschen?'], 'Löschen', { danger: true }))) return;
    if (await post('/api/admin/env', { scope: v.scope, name: v.name, value: '', delete: true }, 'Variable gelöscht')) load();
  }
  load();
}

// ------------------------------------------------------------------ Info-Seiten (virtueller Speicher, Zeit, Active Directory)

export function infoView(main, title, sub, url, refreshMs = 0) {
  const p = page(main, title, { sub });
  const box = h('section', { class: 'panel' }, h('p', { class: 'muted' }, 'Wird geladen …'));
  p.append(box);
  const load = () => api(url).then((d) => {
    // Rohwerte wie „3095356 kB“ (Linux /proc) lesbar machen
    const val = (v) => { const m = /^(\d+) kB$/.exec(String(v)); return m ? fmtBytes(Number(m[1]) * 1024) : v; };
    const parts = [d.info.length ? kv(d.info.map((x) => [x.k, val(x.v)])) : h('p', { class: 'muted' }, 'Keine Angaben verfügbar')];
    if (d.head && d.table && d.table.length) {
      parts.push(h('table', { class: 'grid' }, h('thead', {}, h('tr', {}, ...d.head.map((x) => h('th', {}, x)))),
        h('tbody', {}, ...d.table.map((r) => h('tr', {}, ...r.map((c) => h('td', {}, c)))))));
    }
    box.replaceChildren(...parts);
  }).catch((e) => box.replaceChildren(h('p', { class: 'err' }, e.message)));
  load();
  if (refreshMs) { const t = setInterval(load, refreshMs); return () => clearInterval(t); }
  return null;
}

// ------------------------------------------------------------------ Freigegebene Ordner

function sharesView(main) {
  const p = page(main, 'Freigegebene Ordner', { sub: 'Netzwerkfreigaben dieses Rechners' });
  const t = table({ columns: [
    { key: 'name', label: 'Freigabe', width: 'l', render: (s) => h('span', { class: 'two-i' }, icon('folder', 'ic-folder'), h('b', {}, s.name)) },
    { key: 'path', label: 'Pfad', cls: 'mono clip' }, { key: 'desc', label: 'Beschreibung', cls: 'muted' }], initialSort: ['name', 1], empty: 'Keine Freigaben' });
  p.append(t.el);
  fill(t, '/api/admin/shares');
}

// ------------------------------------------------------------------ Automatische Prioritäten

const PRIO = [['idle', 'Niedrig'], ['below', 'Niedriger als normal'], ['normal', 'Normal'], ['above', 'Höher als normal'], ['high', 'Hoch']];

function autoprioView(main) {
  const p = page(main, 'Automatische Prioritäten', { sub: 'Prozesse mit diesem Namen bekommen automatisch die gewählte Priorität (alle 30 Sekunden geprüft)' });
  let rules = [];
  const t = table({ columns: [
    { key: 'name', label: 'Prozessname', render: (r) => h('b', {}, r.name) },
    { key: 'priority', label: 'Priorität', width: 'l', render: (r) => (PRIO.find((x) => x[0] === r.priority) || [, r.priority])[1] }],
  select: true, empty: 'Keine Regeln', filter: false,
  toolbar: [tool('plus', 'Regel hinzufügen …', add), tool('delete', 'Entfernen', remove, { danger: true })] });
  p.append(t.el);
  const load = () => api('/api/autoprio').then((d) => { rules = d.rules; t.set(rules); }).catch(handleError);
  const save = async (r, msg) => { if (await post('/api/autoprio', { rules: r }, msg)) load(); };
  async function add() {
    const n = input('', { placeholder: 'z. B. backup.exe' }), pr = select(PRIO, 'below');
    if (!(await dialogForm('Regel hinzufügen', [['Prozessname', n, 'Genauer Name, Groß-/Kleinschreibung egal'], ['Priorität', pr]], 'Hinzufügen'))) return;
    save([...rules, { name: n.value.trim(), priority: pr.value }], 'Regel gespeichert');
  }
  function remove() { const r = t.selected(); if (r) save(rules.filter((x) => x !== r), 'Regel entfernt'); }
  load();
}

// ------------------------------------------------------------------ Einstellungen

function themeOf() { try { return localStorage.getItem('oxygen.theme') || 'system'; } catch (_) { return 'system'; } }
export function applyTheme(v = themeOf()) {
  const dark = v === 'dark' || (v === 'system' && matchMedia('(prefers-color-scheme: dark)').matches);
  document.documentElement.dataset.theme = dark ? 'dark' : 'light';
}
matchMedia('(prefers-color-scheme: dark)').addEventListener('change', () => applyTheme());

function appearanceView(main) {
  const p = page(main, 'Erscheinungsbild', { sub: 'Gilt für diesen Browser' });
  const cur = themeOf();
  const opts = [['system', 'Wie das System', 'monitor'], ['light', 'Hell', 'sun'], ['dark', 'Dunkel', 'moon']].map(([v, l, i]) => {
    const r = h('input', { type: 'radio', name: 'theme', value: v });
    r.checked = cur === v;
    r.addEventListener('change', () => { try { localStorage.setItem('oxygen.theme', v); } catch (_) { /* egal */ } applyTheme(v); });
    return h('label', { class: 'opt' }, r, icon(i === 'monitor' ? 'computer' : i), h('span', {}, l));
  });
  p.append(h('section', { class: 'panel' }, h('h2', {}, 'Farbschema'), h('div', { class: 'opts' }, ...opts)));
}

function generalSettings(main, title, sub, fields) {
  const p = page(main, title, { sub });
  const box = h('section', { class: 'panel' }, h('p', { class: 'muted' }, 'Wird geladen …'));
  p.append(box);
  api('/api/settings').then((s) => {
    const ctl = fields(s);
    const saveB = tool('save', 'Speichern', async () => {
      const n = { ...s };
      for (const [k, el, conv] of ctl) n[k] = el.type === 'checkbox' ? el.checked : conv ? conv(el.value) : el.value;
      const r = await post('/api/settings', n, 'Einstellungen gespeichert');
      if (r && r.restart) toast('Gespeichert. Wirksam nach dem nächsten Neustart des Agenten.');
      if (r) s = n;
    }, { primary: true });
    box.replaceChildren(form(ctl.map(([, el, , label, hint]) => [label, el.type === 'checkbox' ? el.parentNode : el, hint])), h('div', { class: 'bar' }, saveB));
  }).catch((e) => box.replaceChildren(h('p', { class: 'err' }, e.message)));
}

const field = (k, el, conv, label, hint) => [k, el, conv, label, hint];

function networkView(main) {
  generalSettings(main, 'Netzwerk', 'Adresse, Port und Anmeldeverfahren', (s) => {
    const wa = check(s.windows_auth, 'Anmeldung mit Windows-Konto erlauben');
    return [field('listen', input(s.listen), null, 'Adresse und Port', 'Format :2000 (alle Adressen) oder 192.168.1.10:2000 · Änderung nach Neustart wirksam'),
      field('windows_auth', wa.box, null, 'Windows-Konten', 'Ohne Windows-Konten ist nur Single Sign-On möglich')];
  });
}
function loggingView(main) {
  generalSettings(main, 'Protokollierung', 'Aufbewahrung des remotelyOxygen-Protokolls', (s) => [
    field('audit_keep_days', select([['0', 'Unbegrenzt'], ['30', '30 Tage'], ['90', '90 Tage'], ['180', '180 Tage'], ['365', '1 Jahr'], ['730', '2 Jahre']], String(s.audit_keep_days || 0)), Number, 'Einträge aufbewahren', 'Ältere Einträge werden täglich entfernt')]);
}
function remoteSettingsView(main) {
  generalSettings(main, 'Fernsteuerung', 'Verhalten bei Verbindungen', (s) => {
    const n = check(s.notify_user, 'Benutzer am Rechner benachrichtigen, wenn eine Fernsteuerung beginnt');
    return [field('notify_user', n.box, null, 'Hinweis', 'Ein Fenster nennt den verbundenen Administrator')];
  });
}
function advancedView(main) {
  generalSettings(main, 'Erweiterte Optionen', 'Grenzen und Sonderfunktionen', (s) => [
    field('upload_max_mb', input(s.upload_max_mb ? String(s.upload_max_mb) : '', { type: 'number', min: '0', max: '1048576', placeholder: 'unbegrenzt' }),
      (v) => Math.max(0, Math.trunc(Number(v) || 0)), 'Größte Datei beim Hochladen (MB)', 'Leer oder 0 = unbegrenzt (Standard)')]);
}

// ------------------------------------------------------------------ Updates

function updatesView(main) {
  const p = page(main, 'Updates', { sub: 'Signierte Aktualisierungen – zentral verteilt, gestaffelt und mit automatischem Rückfall' });
  const statusBox = h('section', { class: 'panel' }, h('p', { class: 'muted' }, 'Wird geladen …'));
  const setBox = h('section', { class: 'panel' });
  const histT = table({ columns: [
    { key: 'time', label: 'Zeitpunkt', width: 'l', render: (x) => fmtDate(x.time, true) }, { key: 'from', label: 'Von', width: 's' }, { key: 'to', label: 'Nach', width: 's' },
    { key: 'result', label: 'Ergebnis', width: 'm' }, { key: 'detail', label: 'Hinweis', cls: 'muted' }], filter: false, empty: 'Noch keine Updates installiert' });
  p.append(statusBox, setBox, h('h2', { class: 'sh' }, 'Verlauf'), histT.el);
  let st = null;
  const MODES = [['auto', 'Automatisch im Wartungsfenster'], ['download', 'Nur herunterladen, Installation manuell'], ['off', 'Aus']];
  function render(s) {
    st = s;
    const a = s.available;
    const newer = a && s.newer;
    const state = !a ? (s.last_error ? h('span', { class: 'st err' }, h('i'), 'Prüfung fehlgeschlagen') : h('span', { class: 'st off' }, h('i'), 'Noch nicht geprüft'))
      : newer ? h('span', { class: 'st warn' }, h('i'), 'Version ' + a.version + ' verfügbar') : h('span', { class: 'st ok' }, h('i'), 'Aktuell');
    const checkB = tool('refresh', 'Jetzt prüfen', async () => {
      checkB.disabled = true;
      try { render(await api('/api/update/check', { method: 'POST' })); toast('Prüfung abgeschlossen'); } catch (e) { handleError(e); load(); } finally { checkB.disabled = false; }
    });
    const instB = tool('update', 'Jetzt installieren', async () => {
      if (!(await confirm('Update installieren', ['remotelyOxygen ' + s.version + ' → ' + a.version, 'Der Agent startet dabei neu; die Verbindung ist für einige Sekunden unterbrochen. Startet die neue Version nicht stabil, kehrt der Agent automatisch zur alten zurück.'], 'Installieren'))) return;
      if (await post('/api/update/install', {}, 'Update wird installiert – die Seite lädt gleich neu')) setTimeout(() => location.reload(), 12000);
    }, { primary: true });
    instB.disabled = !newer;
    statusBox.replaceChildren(h('div', { class: 'upd-h' }, h('div', {}, h('h2', {}, 'remotelyOxygen ' + s.version), state), h('div', { class: 'bar' }, checkB, instB)),
      kv([['Plattform', s.platform], ['Zuletzt geprüft', fmtDate(s.last_check, true) || 'nie'], ['Letzter Fehler', s.last_error || '–'],
        ['Verfügbar', a ? a.version + ' (' + (a.channel === 'beta' ? 'Beta' : 'Stabil') + ', veröffentlicht ' + fmtDate(a.published) + ')' : '–'],
        ['Verteilung', a ? (a.rollout < 100 ? a.rollout + ' % der Rechner – dieser Rechner ist ' + (s.eligible ? 'dabei' : 'noch nicht dabei') : 'alle Rechner') : '–'],
        ['Heruntergeladen', s.ready ? 'ja, geprüft' : 'nein'], ['Agent-Kennung', h('code', {}, s.agent_id)]]),
      ...(a && a.notes ? [h('details', { class: 'notes' }, h('summary', {}, 'Versionshinweise'), h('pre', {}, a.notes))] : []));
    const se = s.settings;
    const mode = select(MODES, se.mode), channel = select([['stable', 'Stabil'], ['beta', 'Beta (Vorabversionen)']], se.channel);
    const win = input(se.window, { placeholder: '03:00-05:00' }), url = input(se.manifest_url, { spellcheck: 'false' });
    const pin = input(se.tls_fingerprint || '', { spellcheck: 'false', placeholder: 'nur für eigenen Spiegel mit eigenem Zertifikat' });
    const mirror = check(se.mirror, 'Diesen Rechner als Update-Spiegel für andere Agenten anbieten');
    setBox.replaceChildren(h('h2', {}, 'Verteilung'), form([
      ['Modus', mode], ['Kanal', channel], ['Wartungsfenster', win, 'Automatische Installation nur in diesem Zeitraum (Ortszeit), z. B. 03:00-05:00'],
      ['Quelle (Manifest)', url, 'Standard: GitHub-Release des Projekts. Eigener Server oder ein anderer Agent: https://<rechner>:2000/updates/manifest.json'],
      ['Zertifikat der Quelle (SHA-256)', pin, 'Nur bei selbstsigniertem Spiegel – den Fingerabdruck finden Sie dort unter Sicherheit › Zertifikat'],
      ['Spiegel', mirror.el, 'Andere Agenten im Netz laden dann von hier statt aus dem Internet. Die Signatur prüft jeder Agent selbst.'],
    ]), h('div', { class: 'bar' }, tool('save', 'Speichern', async () => {
      const r = await post('/api/update/settings', { mode: mode.value, channel: channel.value, window: win.value.trim(), manifest_url: url.value.trim(),
        tls_fingerprint: pin.value.trim(), mirror: mirror.box.checked, interval_hours: se.interval_hours }, 'Update-Einstellungen gespeichert');
      if (r) render(r);
    }, { primary: true })));
    histT.set([...(s.history || [])].reverse());
  }
  const load = () => api('/api/update/status').then(render).catch((e) => statusBox.replaceChildren(h('p', { class: 'err' }, e.message)));
  load();
  void st;
}

export const settingsViews = {
  env: envView,
  vmem: (m) => infoView(m, 'Virtueller Speicher', 'Auslagerungsdateien und zugesicherter Speicher', '/api/admin/vmem', 10000),
  time: (m) => infoView(m, 'Zeit', 'Uhrzeit, Zeitzone und Zeitsynchronisation', '/api/admin/time', 5000),
  shares: sharesView, autoprio: autoprioView,
  appearance: appearanceView, network: networkView, logging: loggingView, remotecfg: remoteSettingsView, advanced: advancedView, updates: updatesView,
};
export { fmtNum, stateTag };
