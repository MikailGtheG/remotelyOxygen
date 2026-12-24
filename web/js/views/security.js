// Sicherheit: Zugriffssteuerung, IP-Adressen sperren, IP-Filterung, Zertifikat, Windows-Kennwort, Aktive Sitzungen.
// Desktopfreigabe (Einladungen) und Dialog (Nachricht an den Benutzer).
import { chatPanel } from '../chat.js';
import { h, api, toast, fmtDate, state } from '../util.js';
import { icon } from '../icons.js';
import { handleError } from '../app.js';
import { page, table, tool, kv, confirm, dialogForm, post, input, select, check, form, note } from '../ui.js';

const ROLE = { admin: 'Vollzugriff', view: 'Nur ansehen' };
const WELL_KNOWN = { 'S-1-5-32-544': 'VORDEFINIERT\\Administratoren', 'S-1-5-32-545': 'VORDEFINIERT\\Benutzer', 'S-1-5-32-555': 'VORDEFINIERT\\Remotedesktopbenutzer', 'S-1-5-32-547': 'VORDEFINIERT\\Hauptbenutzer' };

function accessView(main) {
  const p = page(main, 'Zugriffssteuerung', { sub: 'Wer sich anmelden darf und mit welchen Rechten' });
  let rules = [];
  const t = table({ columns: [
    { key: 'who', label: 'Konto oder Gruppe', value: (r) => r.sid || r.group, render: (r) => h('span', { class: 'two' }, h('b', {}, r.sid ? (WELL_KNOWN[r.sid] || r.sid) : r.group), h('span', { class: 'muted' }, r.sid ? 'Windows · ' + r.sid : 'Single Sign-On-Gruppe')) },
    { key: 'role', label: 'Rechte', width: 'l', render: (r) => h('span', { class: 'st ' + (r.role === 'admin' ? 'ok' : '') }, h('i'), ROLE[r.role] || r.role) }],
  select: true, filter: false, empty: 'Keine Regeln – niemand kann sich anmelden',
  toolbar: [tool('plus', 'Hinzufügen …', add), tool('delete', 'Entfernen', remove, { danger: true })] });
  p.append(t.el, note('Sie können sich nicht selbst aussperren: Regeln, nach denen Ihr eigenes Konto keinen Vollzugriff mehr hätte, werden abgelehnt.'));
  const load = () => api('/api/security/access').then((d) => { rules = d.rules; t.set(rules); }).catch(handleError);
  const save = async (r, m) => { if (await post('/api/security/access', { rules: r }, m)) load(); };
  async function add() {
    const kind = select([['sid', 'Windows-Konto oder -Gruppe (SID)'], ['group', 'Single Sign-On-Gruppe']], 'sid');
    const v = input('', { spellcheck: 'false', placeholder: 'S-1-5-32-544 bzw. Gruppenname' }), role = select([['admin', 'Vollzugriff'], ['view', 'Nur ansehen']], 'view');
    if (!(await dialogForm('Zugriff hinzufügen', [['Art', kind], ['Kennung', v, 'SID findet man mit „whoami /groups“ bzw. „wmic useraccount get name,sid“'], ['Rechte', role]], 'Hinzufügen', { wide: true }))) return;
    save([...rules, kind.value === 'sid' ? { sid: v.value.trim(), role: role.value } : { group: v.value.trim(), role: role.value }], 'Zugriff gespeichert');
  }
  async function remove() {
    const r = t.selected();
    if (r && await confirm('Zugriff entfernen', ['„' + (r.sid ? WELL_KNOWN[r.sid] || r.sid : r.group) + '“ entfernen?'], 'Entfernen', { danger: true })) save(rules.filter((x) => x !== r), 'Zugriff entfernt');
  }
  load();
}

function adView(main) {
  const p = page(main, 'AD-Anmeldung', { sub: 'Konten eines Active Directory für remotelyOxygen zulassen – auch wenn der Rechner nicht in der Domäne ist' });
  const box = h('section', { class: 'panel' });
  p.append(box, note('Die Verbindung ist immer verschlüsselt und das Zertifikat wird geprüft. Konten dieses Computers funktionieren daneben weiter. Die primäre Gruppe (meist „Domänen-Benutzer“) zählt nicht als Mitgliedschaft.'));
  api('/api/security/ad').then((d) => {
    const on = check(!!d.enabled, 'Anmeldung am Active Directory zulassen');
    const server = input(d.server || '', { spellcheck: 'false', placeholder: 'dc01.firma.local' });
    const domain = input(d.domain || '', { spellcheck: 'false', placeholder: 'firma.local' });
    const mode = select([['ldaps', 'LDAPS (Port 636)'], ['starttls', 'StartTLS (Port 389)']], d.starttls ? 'starttls' : 'ldaps');
    const base = input(d.base_dn || '', { spellcheck: 'false', placeholder: 'DC=firma,DC=local' });
    const admins = input(d.admin_group || '', { spellcheck: 'false', placeholder: 'Oxygen-Admins' });
    const viewers = input(d.view_group || '', { spellcheck: 'false', placeholder: 'Oxygen-Ansicht' });
    const ca = h('textarea', { rows: '5', spellcheck: 'false', placeholder: '-----BEGIN CERTIFICATE-----' });
    ca.value = d.ca_cert || '';
    const settings = () => ({ enabled: on.box.checked, server: server.value, domain: domain.value, starttls: mode.value === 'starttls', base_dn: base.value,
      admin_group: admins.value, view_group: viewers.value, ca_cert: ca.value });
    async function test() {
      const u = input('', { spellcheck: 'false', autocomplete: 'off' }), pw = input('', { type: 'password', autocomplete: 'off' });
      if (!(await dialogForm('Anmeldung prüfen', [['Benutzername', u], ['Kennwort', pw, 'Wird nur für diese Prüfung verwendet und nicht gespeichert']], 'Prüfen'))) return;
      const r = await post('/api/security/ad/test', { settings: settings(), user: u.value, password: pw.value });
      if (r) toast(r.role ? r.name + ': ' + ROLE[r.role] : r.name + ': angemeldet, aber in keiner der beiden Gruppen', !r.role);
    }
    box.replaceChildren(form([['', on.el], ['Domänencontroller', server, 'Name wie im Zertifikat, optional mit Port'], ['Domäne', domain], ['Verschlüsselung', mode],
      ['Suchbereich (Base-DN)', base, 'Leer = gesamte Domäne'], ['Gruppe mit Vollzugriff', admins, 'Gruppenname oder DN; Untergruppen zählen mit'], ['Gruppe nur ansehen', viewers],
      ['CA-Zertifikat (PEM)', ca, 'Nur bei eigener Zertifizierungsstelle, die dieser Rechner nicht kennt']]),
    h('div', { class: 'bar' }, tool('check', 'Anmeldung prüfen …', test), h('span', { class: 'grow' }),
      tool('save', 'Speichern', () => post('/api/security/ad', settings(), 'AD-Anmeldung gespeichert'), { primary: true })));
  }).catch(handleError);
}

function lockoutView(main) {
  const p = page(main, 'IP-Adressen sperren', { sub: 'Sperre nach wiederholt fehlgeschlagenen Anmeldungen' });
  const box = h('section', { class: 'panel' });
  const t = table({ columns: [
    { key: 'key', label: 'Gesperrt', render: (b) => (b.key.startsWith('ip:') ? 'Adresse ' + b.key.slice(3) : 'Benutzer ' + b.key.slice(5)) },
    { key: 'fails', label: 'Fehlversuche', num: true, width: 'm', render: (b) => String(b.fails) },
    { key: 'until', label: 'Zählt bis', width: 'l', render: (b) => fmtDate(b.until, true) }],
  select: true, filter: false, empty: 'Derzeit sind keine Adressen oder Benutzer erfasst',
  toolbar: [tool('check', 'Sperre aufheben', async () => { const b = t.selected(); if (b && await post('/api/security/unblock', { key: b.key }, 'Sperre aufgehoben')) load(); })] });
  p.append(box, h('h2', { class: 'sh' }, 'Erfasste Fehlversuche'), t.el);
  const load = () => api('/api/security/lockout').then((d) => {
    const max = input(String(d.max_failures), { type: 'number', min: '1', max: '100' }), win = input(String(d.window_minutes), { type: 'number', min: '1', max: '1440' });
    box.replaceChildren(form([['Sperren nach', max, 'Fehlversuchen je Adresse und je Benutzername'], ['Zeitfenster (Minuten)', win, 'Die Sperre endet, wenn der älteste Fehlversuch aus dem Fenster fällt']]),
      h('div', { class: 'bar' }, tool('save', 'Speichern', () => post('/api/security/lockout', { max_failures: Number(max.value), window_minutes: Number(win.value) }, 'Gespeichert'), { primary: true })));
    t.set(d.blocks);
  }).catch(handleError);
  load();
}

function ipfilterView(main) {
  const p = page(main, 'IP-Filterung', { sub: 'Nur diese Adressen dürfen remotelyOxygen überhaupt erreichen' });
  const box = h('section', { class: 'panel' });
  p.append(box);
  api('/api/security/ipfilter').then((d) => {
    const ta = h('textarea', { rows: '6', spellcheck: 'false', placeholder: '192.168.1.0/24\n10.0.0.12' });
    ta.value = d.allow.join('\n');
    box.replaceChildren(form([['Erlaubte Adressen', ta, 'Eine Adresse oder ein Netz je Zeile. Leer = alle Adressen erlaubt. Ihre Adresse: ' + d.you]]),
      h('div', { class: 'bar' }, tool('plus', 'Eigene Adresse einfügen', () => { ta.value = (ta.value.trim() + '\n' + d.you).trim(); }), h('span', { class: 'grow' }),
        tool('save', 'Speichern', () => post('/api/security/ipfilter', { allow: ta.value.split('\n').map((x) => x.trim()).filter(Boolean) }, 'IP-Filter gespeichert'), { primary: true })));
  }).catch(handleError);
}

function tlsView(main) {
  const p = page(main, 'Zertifikat', { sub: 'TLS-Zertifikat, mit dem sich dieser Rechner ausweist' });
  const box = h('section', { class: 'panel' });
  p.append(box);
  const show = (c) => {
    const days = Math.round((new Date(c.not_after) - Date.now()) / 864e5);
    box.replaceChildren(kv([['Ausgestellt für', c.subject], ['Aussteller', c.self_signed ? 'selbstsigniert' : c.issuer], ['Gültig bis', fmtDate(c.not_after) + ' (' + days + ' Tage)'],
      ['Namen', (c.dns || []).join(', ') || '–'], ['Adressen', (c.ips || []).join(', ') || '–'], ['Fingerabdruck (SHA-256)', h('code', { class: 'fp' }, c.fingerprint)]]),
    ...(c.self_signed ? [note('Browser warnen bei selbstsignierten Zertifikaten. Vergleichen Sie beim ersten Besuch den Fingerabdruck – oder laden Sie ein Zertifikat Ihrer eigenen Zertifizierungsstelle hoch.', 'warn')] : []),
    h('div', { class: 'bar' }, tool('restart', 'Neu erzeugen (selbstsigniert)', regen), h('span', { class: 'grow' }), tool('upload', 'Eigenes Zertifikat hochladen …', upload, { primary: true })));
  };
  const load = () => api('/api/security/tls').then(show).catch(handleError);
  async function regen() {
    if (!(await confirm('Zertifikat neu erzeugen', ['Es wird ein neues selbstsigniertes Zertifikat erzeugt und sofort verwendet.', 'Browser und Update-Spiegel, die den alten Fingerabdruck kennen, müssen ihn neu bestätigen.'], 'Neu erzeugen', { danger: true }))) return;
    const c = await post('/api/security/tls/regenerate', {}, 'Neues Zertifikat aktiv');
    if (c) show(c);
  }
  async function upload() {
    const cert = h('textarea', { rows: '6', spellcheck: 'false', placeholder: '-----BEGIN CERTIFICATE-----' }), key = h('textarea', { rows: '6', spellcheck: 'false', placeholder: '-----BEGIN PRIVATE KEY-----' });
    if (!(await dialogForm('Eigenes Zertifikat', [['Zertifikat (PEM, mit Kette)', cert], ['Privater Schlüssel (PEM)', key, 'Wird nur auf diesem Rechner gespeichert (Datenordner, nur für Administratoren lesbar)']], 'Übernehmen', { wide: true }))) return;
    const c = await post('/api/security/tls', { cert: cert.value, key: key.value }, 'Zertifikat übernommen');
    if (c) show(c);
  }
  load();
}

function passwordView(main) {
  const p = page(main, 'Windows-Kennwort', { sub: 'Kennwort Ihres eigenen Windows-Kontos ändern' });
  if (!state.me || state.me.source !== 'windows') {
    p.append(note(state.me && state.me.source === 'ad' ? 'Sie sind über das Active Directory angemeldet. Ihr Kennwort ändern Sie dort.' : 'Sie sind über Single Sign-On angemeldet. Ihr Kennwort ändern Sie beim Anmeldedienst.'));
    return;
  }
  const o = input('', { type: 'password', autocomplete: 'current-password' }), a = input('', { type: 'password', autocomplete: 'new-password' }), b = input('', { type: 'password', autocomplete: 'new-password' });
  p.append(h('section', { class: 'panel' }, form([['Konto', h('b', {}, state.me.name)], ['Altes Kennwort', o], ['Neues Kennwort', a, 'Mindestens 8 Zeichen; es gilt die Kennwortrichtlinie von Windows'], ['Wiederholen', b]]),
    h('div', { class: 'bar' }, tool('key', 'Kennwort ändern', async () => {
      if (a.value !== b.value) return toast('Die neuen Kennwörter stimmen nicht überein', true);
      if (await post('/api/account/password', { old: o.value, new: a.value }, 'Kennwort geändert')) { o.value = a.value = b.value = ''; }
    }, { primary: true }))));
}

function sessionsView(main) {
  const p = page(main, 'Aktive Sitzungen', { sub: 'Wer gerade bei remotelyOxygen angemeldet ist' });
  let self = '';
  const SRC = { windows: 'Windows-Konto', oidc: 'Single Sign-On', ad: 'Active Directory', invite: 'Einladung' };
  const t = table({ columns: [
    { key: 'name', label: 'Benutzer', render: (s) => h('span', { class: 'two' }, h('b', {}, s.name + (s.key === self ? ' (Sie)' : '')), h('span', { class: 'muted' }, (SRC[s.source] || s.source) + ' · ' + (ROLE[s.role] || s.role))) },
    { key: 'ip', label: 'Adresse', width: 'l', cls: 'mono' }, { key: 'agent', label: 'Browser', width: 'l' },
    { key: 'created', label: 'Angemeldet', width: 'l', render: (s) => fmtDate(s.created) }, { key: 'last_seen', label: 'Zuletzt aktiv', width: 'l', render: (s) => fmtDate(s.last_seen, true) }],
  select: true, filter: false, initialSort: ['created', 1],
  toolbar: [tool('logout', 'Sitzung beenden', async () => {
    const s = t.selected();
    if (!s) return toast('Bitte zuerst eine Sitzung auswählen', true);
    if (await confirm('Sitzung beenden', ['„' + s.name + '“ (' + s.ip + ') wird sofort abgemeldet.'], 'Beenden', { danger: true }) && await post('/api/security/sessions/kill', { key: s.key }, 'Sitzung beendet')) load();
  }, { danger: true })] });
  p.append(t.el);
  const load = () => api('/api/security/sessions').then((d) => { self = d.self; t.set(d.sessions); }).catch(handleError);
  load();
  const timer = setInterval(load, 10000);
  return () => clearInterval(timer);
}

// ------------------------------------------------------------------ Desktopfreigabe

function shareView(main) {
  const p = page(main, 'Desktopfreigabe', { sub: 'Einen Gast per Link auf diesen Bildschirm einladen – ohne eigenes Konto' });
  const t = table({ columns: [
    { key: 'note', label: 'Hinweis', render: (i) => h('b', {}, i.note || '–') },
    { key: 'control', label: 'Rechte', width: 'l', render: (i) => (i.control ? 'Ansehen und bedienen' : 'Nur ansehen') },
    { key: 'expires', label: 'Gültig bis', width: 'l', render: (i) => fmtDate(i.expires) },
    { key: 'used', label: 'Status', width: 'm', render: (i) => (new Date(i.expires) < new Date() ? h('span', { class: 'st off' }, h('i'), 'Abgelaufen') : i.used ? h('span', { class: 'st ok' }, h('i'), 'Eingelöst') : h('span', { class: 'st warn' }, h('i'), 'Offen')) },
    { key: 'by', label: 'Erstellt von', width: 'l' }],
  select: true, filter: false, empty: 'Keine Einladungen', initialSort: ['expires', -1],
  toolbar: [tool('link', 'Einladung erstellen …', create), tool('close', 'Widerrufen', revoke, { danger: true })] });
  p.append(t.el, note('Ein Link gilt genau einmal und nur bis zum Ablauf. Der Gast sieht ausschließlich den Bildschirm – keine Dateien, kein Terminal, keine Einstellungen. Widerrufen trennt ihn sofort.'));
  const load = () => api('/api/invites').then((l) => t.set(l)).catch(handleError);
  async function create() {
    const note2 = input('', { maxlength: '200', placeholder: 'z. B. Support Herr Meier' }), dur = select([['15', '15 Minuten'], ['60', '1 Stunde'], ['240', '4 Stunden'], ['1440', '24 Stunden']], '60');
    const ctl = check(false, 'Gast darf Maus und Tastatur benutzen');
    if (!(await dialogForm('Einladung erstellen', [['Hinweis', note2], ['Gültigkeit', dur], ['', ctl.el]], 'Erstellen'))) return;
    const r = await post('/api/invites', { minutes: Number(dur.value), control: ctl.box.checked, note: note2.value });
    if (!r) return;
    load();
    const link = h('input', { readonly: true, class: 'mono' });
    link.value = r.link;
    const copy = tool('copy', 'Kopieren', async () => { try { await navigator.clipboard.writeText(r.link); toast('Link kopiert'); } catch (_) { link.select(); toast('Bitte mit Strg+C kopieren', true); } }, { primary: true });
    const d = h('dialog', { class: 'wide' }, h('h3', {}, 'Einladungslink'), h('p', { class: 'muted' }, 'Geben Sie den Link nur an die eingeladene Person weiter. Er wird nicht noch einmal angezeigt.'), link,
      h('div', { class: 'bar' }, h('button', { onclick: () => { d.close(); d.remove(); } }, 'Schließen'), copy));
    document.body.append(d);
    d.showModal();
    link.select();
  }
  async function revoke() {
    const i = t.selected();
    if (i && await confirm('Einladung widerrufen', ['Der Link wird ungültig; ein verbundener Gast wird sofort getrennt.'], 'Widerrufen', { danger: true }) && await post('/api/invites/revoke', { id: i.id }, 'Einladung widerrufen')) load();
  }
  load();
}

// ------------------------------------------------------------------ Dialog

function dialogView(main) {
  const p = page(main, 'Dialog', { sub: 'Chat mit dem Benutzer am Rechner' });
  p.classList.add('page-fill');
  return chatPanel(p);
}

export const securityViews = {
  access: accessView, adlogin: adView, lockout: lockoutView, ipfilter: ipfilterView, tls: tlsView, password: passwordView, sessions: sessionsView,
  share: shareView, dialog: dialogView,
};
export { icon };
