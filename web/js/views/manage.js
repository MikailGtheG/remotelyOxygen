// Computerverwaltung: Benutzerverwaltung, Ereignisanzeige, Dienste, Treiber, Registrierungseditor, Neustartoptionen.
import { h, api, toast, fmtDate, fmtNum } from '../util.js';
import { icon } from '../icons.js';
import { handleError } from '../app.js';
import { page, table, fill, tool, stateTag, kv, tabs, confirm, dialogForm, post, input, select, check, form, note } from '../ui.js';

// ------------------------------------------------------------------ Dienste / Treiber

function servicesView(main, drivers) {
  const p = page(main, drivers ? 'Treiber' : 'Dienste', { sub: drivers ? 'Kerneltreiber und Dateisystemtreiber dieses Rechners' : 'Hintergrunddienste dieses Rechners starten, beenden und konfigurieren' });
  const acts = drivers ? [] : [
    tool('play', 'Starten', () => act('start')), tool('stop', 'Beenden', () => act('stop')), tool('restart', 'Neu starten', () => act('restart')),
  ];
  const startSel = drivers ? null : select([['', 'Starttyp …'], ['auto', 'Automatisch'], ['manual', 'Manuell'], ['disabled', 'Deaktiviert']], '');
  const t = table({
    columns: [
      { key: 'display', label: 'Name', value: (s) => s.display || s.name, render: (s) => h('span', { class: 'two' }, h('b', {}, s.display || s.name), s.display && s.display !== s.name ? h('span', { class: 'muted' }, s.name) : null) },
      { key: 'state', label: 'Status', width: 'm', render: (s) => stateTag(s.state) },
      { key: 'start', label: 'Starttyp', width: 'm', render: (s) => stateTag(s.start) },
      { key: 'pid', label: 'PID', num: true, width: 's', render: (s) => (s.pid ? String(s.pid) : '') },
      { key: 'desc', label: 'Beschreibung', cls: 'clip muted' },
    ],
    initialSort: ['display', 1], select: true, toolbar: drivers ? [] : [...acts, startSel],
    onOpen: (s) => details(s),
  });
  p.append(t.el);
  const load = () => fill(t, '/api/admin/services' + (drivers ? '?drivers=1' : ''));
  p.querySelector('.ph').append(h('div', { class: 'ph-a' }, tool('refresh', 'Aktualisieren', load)));
  if (startSel) startSel.addEventListener('change', async () => { const v = startSel.value; startSel.value = ''; if (v) await act(v); });
  async function act(action) {
    const s = t.selected();
    if (!s) return toast('Bitte zuerst einen Dienst auswählen', true);
    const labels = { start: 'starten', stop: 'beenden', restart: 'neu starten', auto: 'auf „Automatisch“ stellen', manual: 'auf „Manuell“ stellen', disabled: 'deaktivieren' };
    if ((action === 'stop' || action === 'disabled') && !(await confirm('Dienst ' + labels[action], ['„' + (s.display || s.name) + '“ ' + labels[action] + '?', 'Abhängige Programme können dadurch ausfallen.'], labels[action][0].toUpperCase() + labels[action].slice(1), { danger: true }))) return;
    if (await post('/api/admin/services', { name: s.name, action }, '„' + (s.display || s.name) + '“: ' + labels[action] + ' – erledigt')) load();
  }
  function details(s) {
    const d = h('dialog', { class: 'wide' }, h('h3', {}, s.display || s.name),
      kv([['Dienstname', s.name], ['Status', stateTag(s.state)], ['Starttyp', stateTag(s.start)], ['PID', s.pid || '–'], ['Konto', s.account], ['Programm', s.path], ['Beschreibung', s.desc]]),
      h('div', { class: 'bar' }, h('button', { class: 'primary', onclick: () => { d.close(); d.remove(); } }, 'Schließen')));
    document.body.append(d);
    d.showModal();
  }
  load();
}

// ------------------------------------------------------------------ Ereignisanzeige

function eventsView(main) {
  const p = page(main, 'Ereignisanzeige', { sub: 'Systemprotokolle dieses Rechners' });
  const logSel = h('select', { 'aria-label': 'Protokoll' });
  const lvlSel = select([['', 'Alle Ebenen'], ['warning', 'Warnungen und Fehler'], ['error', 'Nur Fehler']], '');
  const nSel = select([['100', '100 Einträge'], ['250', '250 Einträge'], ['1000', '1000 Einträge']], '100');
  const detail = h('div', { class: 'ev-detail muted' }, 'Eintrag auswählen, um die vollständige Meldung zu sehen.');
  const t = table({
    columns: [
      { key: 'level', label: 'Ebene', width: 'm', render: (e) => stateTag(e.level) },
      { key: 'time', label: 'Datum und Uhrzeit', width: 'l', render: (e) => fmtDate(e.time, true), value: (e) => e.time },
      { key: 'source', label: 'Quelle', width: 'l' },
      { key: 'id', label: 'Ereignis-ID', num: true, width: 's', render: (e) => (e.id ? String(e.id) : '') },
      { key: 'message', label: 'Meldung', cls: 'clip', render: (e) => (e.message || '').split('\n')[0] },
    ],
    select: true, toolbar: [logSel, lvlSel, nSel],
  });
  t.el.addEventListener('select', (e) => {
    const ev = e.detail;
    detail.classList.remove('muted');
    detail.replaceChildren(h('div', { class: 'ev-h' }, stateTag(ev.level), h('b', {}, ev.source), h('span', { class: 'muted' }, 'Ereignis ' + ev.id + ' · ' + fmtDate(ev.time, true))), h('pre', {}, ev.message || '(keine Meldung)'));
  });
  p.append(t.el, detail);
  const load = () => fill(t, '/api/admin/events?log=' + encodeURIComponent(logSel.value) + '&level=' + lvlSel.value + '&n=' + nSel.value);
  for (const s of [logSel, lvlSel, nSel]) s.addEventListener('change', load);
  p.querySelector('.ph').append(h('div', { class: 'ph-a' }, tool('refresh', 'Aktualisieren', load)));
  api('/api/admin/eventlogs').then((logs) => {
    if (!logs.length) { t.error('Ereignisprotokolle sind auf diesem System nicht verfügbar.'); return; }
    logSel.replaceChildren(...logs.map((l) => h('option', { value: l.k }, l.v)));
    load();
  }).catch(handleError);
}

// ------------------------------------------------------------------ Registrierungseditor

function registryView(main) {
  const p = page(main, 'Registrierungseditor', { sub: 'Schlüssel und Werte der Windows-Registrierung' });
  let path = '';
  try { path = sessionStorage.getItem('oxygen.reg') || ''; } catch (_) { /* egal */ }
  const crumbs = h('nav', { class: 'crumbs', 'aria-label': 'Pfad' });
  const pathIn = h('input', { class: 'reg-path', spellcheck: 'false', 'aria-label': 'Pfad' });
  const keys = h('ul', { class: 'reg-keys', role: 'listbox', 'aria-label': 'Unterschlüssel' });
  const vals = table({
    columns: [
      { key: 'name', label: 'Name', render: (v) => h('span', { class: 'two-i' }, icon(v.type.includes('SZ') ? 'text' : 'reg'), v.name || '(Standard)') },
      { key: 'type', label: 'Typ', width: 'l' },
      { key: 'data', label: 'Daten', cls: 'clip mono' },
    ],
    select: true, initialSort: ['name', 1], empty: 'Keine Werte in diesem Schlüssel',
    toolbar: [tool('plus', 'Neuer Wert', () => editValue(null)), tool('edit', 'Ändern', () => vals.selected() && editValue(vals.selected())),
      tool('delete', 'Wert löschen', () => delValue(), { danger: true })],
    onOpen: (v) => editValue(v),
  });
  const left = h('section', { class: 'reg-l' }, h('div', { class: 'reg-lh' }, h('b', {}, 'Schlüssel'), h('span', { class: 'grow' }),
    h('button', { class: 'ib', title: 'Neuer Schlüssel', 'aria-label': 'Neuer Schlüssel', onclick: newKey }, icon('folderPlus')),
    h('button', { class: 'ib', title: 'Schlüssel löschen', 'aria-label': 'Schlüssel löschen', onclick: delKey }, icon('delete'))), keys);
  p.append(h('div', { class: 'reg-bar' }, h('button', { class: 'ib', title: 'Hoch', 'aria-label': 'Hoch', onclick: () => go(path.split('\\').slice(0, -1).join('\\')) }, icon('up')), pathIn, crumbs),
    h('div', { class: 'reg' }, left, h('section', { class: 'reg-r' }, vals.el)));
  pathIn.addEventListener('keydown', (e) => { if (e.key === 'Enter') go(pathIn.value.trim()); });
  async function go(np) {
    try {
      const k = await api('/api/admin/registry?path=' + encodeURIComponent(np));
      path = k.path;
      try { sessionStorage.setItem('oxygen.reg', path); } catch (_) { /* egal */ }
      pathIn.value = path || 'Computer';
      keys.replaceChildren(...k.keys.map((n) => {
        const li = h('li', { tabindex: '0', role: 'option' }, icon('folder', 'ic-folder'), h('span', {}, n));
        const open = () => go(path ? path + '\\' + n : n);
        li.addEventListener('dblclick', open);
        li.addEventListener('keydown', (e) => { if (e.key === 'Enter') open(); });
        li.addEventListener('click', () => { for (const x of keys.children) x.classList.remove('sel'); li.classList.add('sel'); });
        return li;
      }));
      if (!k.keys.length) keys.append(h('li', { class: 'muted empty' }, 'Keine Unterschlüssel'));
      vals.set(k.values);
      crumbs.replaceChildren(...(path ? path.split('\\') : []).map((part, i, all) =>
        h('button', { class: 'crumb', onclick: () => go(all.slice(0, i + 1).join('\\')) }, part)));
    } catch (e) {
      if (np !== '') { handleError(e); if (!path) go(''); } else vals.error(e.message);
    }
  }
  async function editValue(v) {
    if (!path || !path.includes('\\') && !v) { toast('Bitte zuerst einen Schlüssel öffnen', true); return; }
    const name = input(v ? v.name : ''), typ = select(['REG_SZ', 'REG_EXPAND_SZ', 'REG_MULTI_SZ', 'REG_DWORD', 'REG_QWORD'].map((x) => [x, x]), v ? v.type : 'REG_SZ');
    const data = h('textarea', { rows: '4', spellcheck: 'false' });
    data.value = v ? (v.type === 'REG_DWORD' || v.type === 'REG_QWORD' ? v.data.split(' ')[0] : v.data) : '';
    if (v) name.disabled = true;
    const r = await dialogForm(v ? 'Wert bearbeiten' : 'Neuer Wert', [['Name', name], ['Typ', typ], ['Daten', data, 'DWORD/QWORD dezimal oder als 0x…; Mehrfachzeichenfolge: eine Zeile je Eintrag']], 'Speichern', { wide: true });
    if (!r) return;
    if (await post('/api/admin/registry/set', { path, name: name.value, type: typ.value, data: data.value }, 'Wert gespeichert')) go(path);
  }
  async function delValue() {
    const v = vals.selected();
    if (!v) return toast('Bitte zuerst einen Wert auswählen', true);
    if (!(await confirm('Wert löschen', ['„' + (v.name || '(Standard)') + '“ in ' + path + ' endgültig löschen?'], 'Löschen', { danger: true }))) return;
    if (await post('/api/admin/registry/delete', { path, name: v.name, key: false }, 'Wert gelöscht')) go(path);
  }
  async function newKey() {
    if (!path) return toast('Bitte zuerst einen Stammschlüssel öffnen', true);
    const n = input('Neuer Schlüssel');
    const r = await dialogForm('Neuer Schlüssel', [['Name', n]], 'Erstellen', { text: 'Unter ' + path });
    if (r && n.value.trim() && await post('/api/admin/registry/create', { path: path + '\\' + n.value.trim() }, 'Schlüssel erstellt')) go(path);
  }
  async function delKey() {
    const li = keys.querySelector('li.sel');
    if (!li) return toast('Bitte zuerst einen Schlüssel auswählen', true);
    const target = path + '\\' + li.textContent;
    if (!(await confirm('Schlüssel löschen', [target, 'Der Schlüssel wird mit allen Unterschlüsseln und Werten endgültig gelöscht.'], 'Endgültig löschen', { danger: true }))) return;
    if (await post('/api/admin/registry/delete', { path: target, name: '', key: true }, 'Schlüssel gelöscht')) go(path);
  }
  go(path);
}

// ------------------------------------------------------------------ Benutzerverwaltung

function usersView(main) {
  const p = page(main, 'Benutzerverwaltung', { sub: 'Lokale Benutzerkonten und Gruppen' });
  const users = table({
    columns: [
      { key: 'name', label: 'Name', render: (u) => h('span', { class: 'two-i' }, icon('user'), h('span', { class: 'two' }, h('b', {}, u.name), u.full ? h('span', { class: 'muted' }, u.full) : null)) },
      { key: 'enabled', label: 'Status', width: 'm', value: (u) => (u.enabled ? 1 : 0), render: (u) => h('span', { class: 'st ' + (u.enabled ? 'ok' : 'off') }, h('i'), u.enabled ? 'Aktiv' : 'Deaktiviert') },
      { key: 'last_logon', label: 'Letzte Anmeldung', width: 'l', render: (u) => fmtDate(u.last_logon) || '–' },
      { key: 'desc', label: 'Beschreibung', cls: 'clip muted', value: (u) => u.desc || (u.shell ? u.home + ' · ' + u.shell : '') },
    ],
    select: true, initialSort: ['name', 1],
    toolbar: [tool('check', 'Aktivieren', () => act('enable')), tool('lock', 'Deaktivieren', () => act('disable')), tool('key', 'Kennwort festlegen …', setPw)],
  });
  const groups = table({
    columns: [
      { key: 'name', label: 'Gruppe', width: 'l', render: (g) => h('span', { class: 'two-i' }, icon('group'), h('b', {}, g.name)) },
      { key: 'members', label: 'Mitglieder', value: (g) => g.members.join(', '), cls: 'clip' },
      { key: 'desc', label: 'Beschreibung', cls: 'clip muted' },
    ],
    initialSort: ['name', 1],
  });
  const holder = h('div');
  const tb = tabs([['users', 'Benutzer'], ['groups', 'Gruppen']], (id) => holder.replaceChildren(id === 'users' ? users.el : groups.el));
  p.append(tb.el, holder);
  tb.set('users');
  async function load() {
    users.loading(); groups.loading();
    try { const a = await api('/api/admin/accounts'); users.set(a.users); groups.set(a.groups); } catch (e) { users.error(e.message); groups.error(e.message); }
  }
  async function act(action) {
    const u = users.selected();
    if (!u) return toast('Bitte zuerst ein Konto auswählen', true);
    if (action === 'disable' && !(await confirm('Konto deaktivieren', ['„' + u.name + '“ kann sich danach nicht mehr anmelden.'], 'Deaktivieren', { danger: true }))) return;
    if (await post('/api/admin/accounts', { name: u.name, action, password: '' }, '„' + u.name + '“ ' + (action === 'enable' ? 'aktiviert' : 'deaktiviert'))) load();
  }
  async function setPw() {
    const u = users.selected();
    if (!u) return toast('Bitte zuerst ein Konto auswählen', true);
    const a = input('', { type: 'password', autocomplete: 'new-password' }), b = input('', { type: 'password', autocomplete: 'new-password' });
    const r = await dialogForm('Kennwort für „' + u.name + '“ festlegen', [['Neues Kennwort', a], ['Wiederholen', b]], 'Festlegen',
      { text: 'Achtung: Verschlüsselte Dateien und gespeicherte Anmeldedaten dieses Kontos können dadurch unbrauchbar werden.' });
    if (!r) return;
    if (a.value !== b.value) return toast('Die Kennwörter stimmen nicht überein', true);
    await post('/api/admin/accounts', { name: u.name, action: 'password', password: a.value }, 'Kennwort festgelegt');
  }
  load();
}

// ------------------------------------------------------------------ Neustartoptionen

function powerView(main) {
  const p = page(main, 'Neustartoptionen', { sub: 'Rechner neu starten, herunterfahren, abmelden oder sperren' });
  const action = select([['restart', 'Neu starten'], ['shutdown', 'Herunterfahren'], ['logoff', 'Benutzer abmelden'], ['lock', 'Arbeitsstation sperren']], 'restart');
  const delay = select([['0', 'Sofort'], ['60', 'In 1 Minute'], ['300', 'In 5 Minuten'], ['900', 'In 15 Minuten'], ['3600', 'In 1 Stunde']], '60');
  const msg = h('textarea', { rows: '3', maxlength: '500', placeholder: 'Wird dem angemeldeten Benutzer angezeigt (optional)' });
  const force = check(false, 'Programme zwingend beenden (ungespeicherte Daten gehen verloren)');
  const go = tool('power', 'Ausführen', run, { primary: true });
  const abort = tool('close', 'Geplanten Neustart abbrechen', async () => { await post('/api/admin/power', { action: 'abort', delay: 0, message: '', force: false }, 'Geplanter Vorgang abgebrochen'); });
  const sync = () => { const timed = action.value === 'restart' || action.value === 'shutdown'; delay.disabled = !timed; msg.disabled = !timed; };
  action.addEventListener('change', sync);
  sync();
  p.append(h('section', { class: 'panel' }, form([['Aktion', action], ['Zeitpunkt', delay], ['Nachricht', msg], ['', force.el]]),
    h('div', { class: 'bar' }, abort, h('span', { class: 'grow' }), go)),
  note('Nach einem Neustart ist remotelyOxygen erst wieder erreichbar, wenn sich ein Benutzer angemeldet hat (bis der Windows-Dienst aus Phase 2 verfügbar ist).', 'warn'));
  async function run() {
    const label = action.options[action.selectedIndex].text;
    const when = delay.disabled ? '' : ' (' + delay.options[delay.selectedIndex].text.toLowerCase() + ')';
    if (!(await confirm(label, [label + when + ' – wirklich ausführen?', 'Ihre Verbindung zu diesem Rechner wird dabei getrennt.'], label, { danger: true }))) return;
    await post('/api/admin/power', { action: action.value, delay: Number(delay.disabled ? 0 : delay.value), message: msg.value, force: force.box.checked }, label + ' wurde ausgelöst');
  }
}

export const manageViews = {
  services: (m) => servicesView(m, false), drivers: (m) => servicesView(m, true), events: eventsView, registry: registryView,
  users: usersView, power: powerView,
};
export { fmtNum };
