// Serverfunktionen (Portweiterleitung, Active Directory) und Geplante Tasks & Meldungen.
import { h, api, toast, fmtDate, fmtBytes, fmtNum } from '../util.js';
import { handleError } from '../app.js';
import { page, table, fill, tool, stateTag, confirm, dialogForm, post, input, select, check, form, note } from '../ui.js';
import { infoView } from './settings.js';

// ------------------------------------------------------------------ Portweiterleitung

function portfwdView(main, statusOnly) {
  const p = page(main, statusOnly ? 'Portweiterleitung – Status' : 'Portweiterleitung',
    { sub: statusOnly ? 'Aktive Weiterleitungen und Verbindungen' : 'Verbindungen auf einem Port dieses Rechners an ein anderes Ziel weiterreichen' });
  let rules = [];
  const st = {};
  const t = table({
    columns: [
      { key: 'name', label: 'Name', width: 'l', render: (r) => h('b', {}, r.name) },
      { key: 'listen', label: 'Lauscht auf', width: 'l', cls: 'mono' },
      { key: 'target', label: 'Ziel', width: 'l', cls: 'mono' },
      { key: 'allow', label: 'Erlaubte Absender', value: (r) => (r.allow || []).join(', '), cls: 'clip mono' },
      { key: 'state', label: 'Status', width: 'm', value: (r) => (st[r.name] || {}).running, render: (r) => {
        const s = st[r.name] || {};
        if (!r.enabled) return stateTag('disabled');
        if (s.error) return h('span', { class: 'st err', title: s.error }, h('i'), 'Fehler');
        return stateTag(s.running ? 'running' : 'stopped');
      } },
      { key: 'active', label: 'Verbindungen', num: true, width: 'm', value: (r) => (st[r.name] || {}).active || 0, render: (r) => { const s = st[r.name] || {}; return fmtNum(s.active || 0) + ' aktiv · ' + fmtNum(s.total || 0); } },
      { key: 'bytes', label: 'Daten', num: true, width: 'm', value: (r) => ((st[r.name] || {}).bytes_in || 0) + ((st[r.name] || {}).bytes_out || 0), render: (r) => { const s = st[r.name] || {}; return fmtBytes((s.bytes_in || 0) + (s.bytes_out || 0)); } },
    ],
    select: true, filter: false, empty: 'Keine Weiterleitungen eingerichtet',
    toolbar: statusOnly ? [] : [tool('plus', 'Neu …', () => edit(null)), tool('edit', 'Bearbeiten …', () => t.selected() && edit(t.selected())), tool('delete', 'Entfernen', remove, { danger: true })],
    onOpen: statusOnly ? null : (r) => edit(r),
  });
  p.append(t.el, note('Nur Absender aus „Erlaubte Absender“ werden weitergeleitet. Die Firewall des Rechners muss den Port zusätzlich freigeben.', 'warn'));
  const load = () => api('/api/portfwd').then((d) => { rules = d.rules; for (const s of d.status) st[s.name] = s; t.set(rules); }).catch(handleError);
  const save = async (r, msg) => { if (await post('/api/portfwd', { rules: r }, msg)) load(); };
  async function edit(r) {
    const name = input(r ? r.name : ''), listen = input(r ? r.listen : '0.0.0.0:', { spellcheck: 'false' }), target = input(r ? r.target : '', { spellcheck: 'false', placeholder: '10.0.0.5:3389' });
    const allow = input(r ? (r.allow || []).join(', ') : '', { spellcheck: 'false', placeholder: '192.168.1.0/24, 10.0.0.12' });
    const en = check(r ? r.enabled : true, 'Aktiv');
    if (!(await dialogForm(r ? 'Weiterleitung bearbeiten' : 'Neue Weiterleitung', [['Name', name], ['Lauscht auf', listen, 'Adresse:Port auf diesem Rechner'], ['Ziel', target, 'Rechner:Port, an den weitergereicht wird'],
      ['Erlaubte Absender', allow, 'Pflicht: Adressen oder Netze, durch Komma getrennt'], ['', en.box]], 'Speichern', { wide: true }))) return;
    const nr = { name: name.value.trim(), listen: listen.value.trim(), target: target.value.trim(), allow: allow.value.split(',').map((x) => x.trim()).filter(Boolean), enabled: en.box.checked };
    save(r ? rules.map((x) => (x === r ? nr : x)) : [...rules, nr], 'Weiterleitung gespeichert');
  }
  async function remove() {
    const r = t.selected();
    if (r && await confirm('Weiterleitung entfernen', ['„' + r.name + '“ entfernen? Bestehende Verbindungen werden getrennt.'], 'Entfernen', { danger: true })) save(rules.filter((x) => x !== r), 'Weiterleitung entfernt');
  }
  load();
  const timer = setInterval(load, 5000);
  return () => clearInterval(timer);
}

// ------------------------------------------------------------------ Geplante Tasks

function tasksView(main) {
  const p = page(main, 'Geplante Tasks', { sub: 'Aufgabenplanung dieses Rechners' });
  const all = check(false, 'Auch Aufgaben des Systems anzeigen');
  const t = table({
    columns: [
      { key: 'name', label: 'Name', render: (x) => h('span', { class: 'two' }, h('b', {}, x.name), x.path && x.path !== '\\' ? h('span', { class: 'muted' }, x.path) : null) },
      { key: 'state', label: 'Status', width: 'm', render: (x) => stateTag(x.state) },
      { key: 'last_run', label: 'Letzte Ausführung', width: 'l', render: (x) => fmtDate(x.last_run) || x.last_run || '–' },
      { key: 'last_result', label: 'Ergebnis', width: 'm' },
      { key: 'next_run', label: 'Nächste Ausführung', width: 'l', render: (x) => fmtDate(x.next_run) || x.next_run || '–' },
      { key: 'action', label: 'Aktion', cls: 'clip mono muted' },
    ],
    select: true, initialSort: ['name', 1],
    toolbar: [tool('play', 'Ausführen', () => act('run')), tool('stop', 'Beenden', () => act('end')), tool('check', 'Aktivieren', () => act('enable')), tool('lock', 'Deaktivieren', () => act('disable')), all.el],
  });
  p.append(t.el);
  const load = () => fill(t, '/api/admin/tasks' + (all.box.checked ? '?all=1' : ''));
  all.box.addEventListener('change', load);
  p.querySelector('.ph').append(h('div', { class: 'ph-a' }, tool('refresh', 'Aktualisieren', load)));
  async function act(action) {
    const x = t.selected();
    if (!x) return toast('Bitte zuerst eine Aufgabe auswählen', true);
    if (await post('/api/admin/tasks', { path: x.path || '', name: x.name, action }, '„' + x.name + '“: erledigt')) load();
  }
  load();
}

// ------------------------------------------------------------------ Meldungen per E-Mail

const KINDS = [['cpu', 'CPU-Last über … %'], ['mem', 'Speicherlast über … %'], ['disk', 'Freier Platz unter … %'], ['service', 'Dienst läuft nicht'], ['logins', 'Fehlgeschlagene Anmeldungen (15 min) ab …'], ['start', 'Agent gestartet']];
const kindLabel = (k) => (KINDS.find((x) => x[0] === k) || [, k])[1];

function alertsView(main) {
  const p = page(main, 'Meldungen per E-Mail', { sub: 'Benachrichtigung bei Last, Platzmangel, ausgefallenen Diensten und Anmeldeversuchen' });
  const box = h('section', { class: 'panel' }, h('p', { class: 'muted' }, 'Wird geladen …'));
  let cfg = null, hasPw = false;
  const rulesT = table({ columns: [
    { key: 'kind', label: 'Bedingung', render: (r) => kindLabel(r.kind) },
    { key: 'threshold', label: 'Grenze', num: true, width: 's', render: (r) => (r.kind === 'service' || r.kind === 'start' ? '' : fmtNum(r.threshold)) },
    { key: 'minutes', label: 'Dauer (min)', num: true, width: 'm', render: (r) => (r.kind === 'cpu' || r.kind === 'mem' ? fmtNum(r.minutes) : '') },
    { key: 'target', label: 'Ziel', cls: 'mono', render: (r) => r.target || (r.kind === 'disk' ? 'alle Laufwerke' : '') }],
  select: true, filter: false, empty: 'Keine Regeln',
  toolbar: [tool('plus', 'Regel hinzufügen …', addRule), tool('delete', 'Entfernen', () => { const r = rulesT.selected(); if (r) { cfg.rules = cfg.rules.filter((x) => x !== r); rulesT.set(cfg.rules); } }, { danger: true })] });
  const histT = table({ columns: [{ key: 'time', label: 'Zeitpunkt', width: 'l', render: (x) => fmtDate(x.time, true) }, { key: 'subject', label: 'Betreff' },
    { key: 'error', label: 'Versand', width: 'l', render: (x) => (x.error ? h('span', { class: 'st err', title: x.error }, h('i'), 'Fehler') : h('span', { class: 'st ok' }, h('i'), 'Gesendet')) }], filter: false, empty: 'Noch keine Meldungen versendet' });
  p.append(box, h('h2', { class: 'sh' }, 'Regeln'), rulesT.el, h('h2', { class: 'sh' }, 'Zuletzt versendet'), histT.el);
  async function addRule() {
    const k = select(KINDS, 'cpu'), th = input('90', { type: 'number' }), mi = input('5', { type: 'number', min: '0' }), tg = input('', { placeholder: 'Dienstname bzw. Laufwerk (optional)' });
    if (!(await dialogForm('Regel hinzufügen', [['Bedingung', k], ['Grenze', th, 'Prozent bzw. Anzahl'], ['Dauer (Minuten)', mi, 'Nur bei CPU- und Speicherlast'], ['Ziel', tg]], 'Hinzufügen'))) return;
    cfg.rules.push({ kind: k.value, threshold: Number(th.value) || 0, minutes: Number(mi.value) || 0, target: tg.value.trim() });
    rulesT.set(cfg.rules);
    toast('Regel hinzugefügt – zum Übernehmen „Speichern“ wählen');
  }
  api('/api/alerts').then((d) => {
    cfg = d.config; hasPw = d.has_password;
    cfg.rules = cfg.rules || [];
    rulesT.set(cfg.rules);
    histT.set([...d.history].reverse());
    const en = check(cfg.enabled, 'Meldungen versenden');
    const host = input(cfg.smtp_host, { placeholder: 'smtp.example.de' }), port = select([['587', '587 (STARTTLS)'], ['465', '465 (TLS)'], ['25', '25 (STARTTLS)']], String(cfg.smtp_port || 587));
    const user = input(cfg.username || '', { autocomplete: 'off' }), pw = input('', { type: 'password', autocomplete: 'new-password', placeholder: hasPw ? 'gespeichert – leer lassen, um es zu behalten' : '' });
    const from = input(cfg.from, { placeholder: 'remotelyoxygen@example.de' }), to = input((cfg.to || []).join(', '), { placeholder: 'admin@example.de, it@example.de' });
    const saveB = tool('save', 'Speichern', async () => {
      const c = { enabled: en.box.checked, smtp_host: host.value.trim(), smtp_port: Number(port.value), username: user.value.trim(), password: pw.value,
        from: from.value.trim(), to: to.value.split(',').map((x) => x.trim()).filter(Boolean), rules: cfg.rules };
      if (await post('/api/alerts', { config: c, keepPassword: !pw.value && hasPw }, 'Meldungen gespeichert')) { hasPw = hasPw || !!pw.value; pw.value = ''; }
    }, { primary: true });
    const testB = tool('send', 'Testmeldung senden', async () => { testB.disabled = true; await post('/api/alerts/test', {}, 'Testmeldung versendet'); testB.disabled = false; });
    box.replaceChildren(form([['', en.el], ['Mailserver', host], ['Port', port, 'Es wird immer verschlüsselt gesendet'], ['Benutzer', user], ['Kennwort', pw],
      ['Absender', from], ['Empfänger', to, 'Mehrere durch Komma trennen']]), h('div', { class: 'bar' }, testB, h('span', { class: 'grow' }), saveB));
  }).catch((e) => box.replaceChildren(h('p', { class: 'err' }, e.message)));
}

export const serverViews = {
  portfwd: (m) => portfwdView(m, false), portfwdstatus: (m) => portfwdView(m, true),
  domain: (m) => infoView(m, 'Active Directory', 'Domänenmitgliedschaft dieses Rechners', '/api/admin/domain'),
  tasks: tasksView, alerts: alertsView,
};
