// Leistungsinformationen: Laufwerkskapazität, Laufwerke & Partitionen, Ports, geöffnete Dateien, DLLs,
// installierte Anwendungen, Motherboardstatus, geladene Gerätetreiber.
import { h, api, toast, fmtBytes, fmtNum, fmtPct, meter } from '../util.js';
import { icon } from '../icons.js';
import { handleError } from '../app.js';
import { page, table, fill, tool, kv } from '../ui.js';

function capacityView(main) {
  const p = page(main, 'Laufwerkskapazität', { sub: 'Belegung aller Laufwerke' });
  const list = h('div', { class: 'cap' });
  p.append(list);
  const load = () => api('/api/sys/drives').then((ds) => list.replaceChildren(...ds.map((d) => {
    const used = d.total ? (d.total - d.free) / d.total * 100 : 0;
    return h('section', { class: 'cap-i' }, h('div', { class: 'cap-h' }, icon('drive', 'ic-drive'), h('b', {}, d.name), d.fs ? h('span', { class: 'muted' }, d.fs) : null,
      h('span', { class: 'grow' }), h('span', { class: 'muted' }, fmtBytes(d.free) + ' frei von ' + fmtBytes(d.total))), meter(used, fmtPct(used) + ' belegt'));
  }))).catch(handleError);
  load();
  const t = setInterval(load, 30000);
  return () => clearInterval(t);
}

function partitionsView(main) {
  const p = page(main, 'Laufwerke & Partitionen', { sub: 'Eingehängte Datenträger mit Dateisystem und Größe' });
  const t = table({ columns: [
    { key: 'name', label: 'Laufwerk', render: (d) => h('span', { class: 'two-i' }, icon('drive', 'ic-drive'), h('b', {}, d.name)) },
    { key: 'fs', label: 'Dateisystem / Art', width: 'l' },
    { key: 'total', label: 'Größe', num: true, width: 'm', render: (d) => fmtBytes(d.total) },
    { key: 'used', label: 'Belegt', num: true, width: 'm', value: (d) => d.total - d.free, render: (d) => fmtBytes(d.total - d.free) },
    { key: 'free', label: 'Frei', num: true, width: 'm', render: (d) => fmtBytes(d.free) },
    { key: 'pct', label: 'Belegung', width: 'l', value: (d) => (d.total ? (d.total - d.free) / d.total : 0), render: (d) => { const u = d.total ? (d.total - d.free) / d.total * 100 : 0; return meter(u, fmtPct(u)); } }],
  initialSort: ['name', 1], filter: false });
  p.append(t.el);
  fill(t, '/api/sys/drives');
}

function portsView(main) {
  const p = page(main, 'Geöffnete TCP/IP-Ports', { sub: 'Lauschende Ports und bestehende Verbindungen mit zugehörigem Prozess' });
  const listen = h('input', { type: 'checkbox' });
  listen.checked = true;
  let all = [];
  const t = table({ columns: [
    { key: 'proto', label: 'Protokoll', width: 's' },
    { key: 'local', label: 'Lokale Adresse', cls: 'mono', value: (x) => x.local },
    { key: 'remote', label: 'Gegenstelle', cls: 'mono' },
    { key: 'state', label: 'Zustand', width: 'l' },
    { key: 'pid', label: 'PID', num: true, width: 's', render: (x) => (x.pid ? String(x.pid) : '') },
    { key: 'process', label: 'Prozess', width: 'l' }],
  initialSort: ['local', 1], toolbar: [h('label', { class: 'chk' }, listen, 'Nur lauschende Ports')] });
  p.append(t.el);
  const show = () => t.set(listen.checked ? all.filter((x) => x.state === 'LISTEN' || x.proto.startsWith('udp')) : all);
  listen.addEventListener('change', show);
  const load = () => { t.loading(); api('/api/admin/ports').then((d) => { all = d; show(); }).catch((e) => t.error(e.message)); };
  p.querySelector('.ph').append(h('div', { class: 'ph-a' }, tool('refresh', 'Aktualisieren', load)));
  load();
}

function openFilesView(main) {
  const p = page(main, 'Geöffnete Dateien', { sub: 'Dateien, die gerade geöffnet sind (Windows: über das Netzwerk, Linux: von Prozessen)' });
  const t = table({ columns: [{ key: 'path', label: 'Datei', cls: 'mono clip' }, { key: 'process', label: 'Prozess', width: 'l', render: (x) => x.process ? x.process + (x.pid ? ' (' + x.pid + ')' : '') : '' },
    { key: 'user', label: 'Benutzer', width: 'l' }], initialSort: ['path', 1], empty: 'Keine geöffneten Dateien' });
  p.append(t.el);
  const load = () => fill(t, '/api/admin/openfiles');
  p.querySelector('.ph').append(h('div', { class: 'ph-a' }, tool('refresh', 'Aktualisieren', load)));
  load();
}

function dllsView(main) {
  const p = page(main, 'Geladene DLLs', { sub: 'Module und Bibliotheken eines Prozesses' });
  const pick = h('select', { 'aria-label': 'Prozess' });
  const t = table({ columns: [{ key: 'name', label: 'Modul', width: 'l', render: (m) => h('b', {}, m.name) }, { key: 'path', label: 'Pfad', cls: 'mono clip' },
    { key: 'size', label: 'Größe', num: true, width: 'm', render: (m) => (m.size ? fmtBytes(m.size) : '') }], initialSort: ['name', 1], toolbar: [pick], empty: 'Prozess auswählen' });
  p.append(t.el);
  const want = new URLSearchParams(location.hash.split('?')[1] || '').get('pid');
  api('/api/sys/procs').then((ps) => {
    ps.sort((a, b) => a.name.localeCompare(b.name, 'de'));
    pick.replaceChildren(h('option', { value: '' }, 'Prozess auswählen …'), ...ps.map((x) => h('option', { value: x.pid }, x.name + ' (' + x.pid + ')')));
    if (want) { pick.value = want; load(); }
  }).catch(handleError);
  const load = () => (pick.value ? fill(t, '/api/admin/modules?pid=' + pick.value) : t.set([]));
  pick.addEventListener('change', load);
}

function appsView(main) {
  const p = page(main, 'Installierte Anwendungen', { sub: 'Programme und Pakete dieses Rechners' });
  const t = table({ columns: [
    { key: 'name', label: 'Name', render: (a) => h('b', {}, a.name) }, { key: 'version', label: 'Version', width: 'l', cls: 'mono' },
    { key: 'publisher', label: 'Herausgeber', width: 'xl', cls: 'clip' }, { key: 'installed', label: 'Installiert am', width: 'm' },
    { key: 'size_kb', label: 'Größe', num: true, width: 'm', render: (a) => (a.size_kb ? fmtBytes(a.size_kb * 1024) : '') }],
  initialSort: ['name', 1] });
  p.append(t.el);
  fill(t, '/api/admin/apps');
}

function hardwareView(main) {
  const p = page(main, 'Motherboardstatus', { sub: 'Hardware, BIOS und Sensoren' });
  const box = h('section', { class: 'panel' }, h('p', { class: 'muted' }, 'Wird geladen …'));
  const sens = table({ columns: [{ key: 'name', label: 'Sensor' }, { key: 'value', label: 'Wert', num: true, width: 'l', render: (s) => fmtNum(s.value, s.unit === '°C' ? 1 : 0) + ' ' + s.unit }],
    filter: false, empty: 'Keine Sensoren verfügbar (Windows liefert Temperaturen nur auf manchen Mainboards)', initialSort: ['name', 1] });
  p.append(box, h('h2', { class: 'sh' }, 'Sensoren'), sens.el);
  api('/api/admin/hardware').then((hw) => { box.replaceChildren(hw.info && hw.info.length ? kv(hw.info.map((x) => [x.k, x.v])) : h('p', { class: 'muted' }, 'Dieses System liefert keine Angaben zu Mainboard und BIOS.')); sens.set(hw.sensors); })
    .catch((e) => { box.replaceChildren(h('p', { class: 'err' }, e.message)); sens.error(''); });
}

function devDriversView(main) {
  const p = page(main, 'Geladene Gerätetreiber', { sub: 'Im Kernel geladene Treiber bzw. Module' });
  const t = table({ columns: [{ key: 'name', label: 'Treiber', width: 'xl', render: (m) => h('b', {}, m.name) }, { key: 'path', label: 'Pfad', cls: 'mono clip' },
    { key: 'size', label: 'Größe', num: true, width: 'm', render: (m) => (m.size ? fmtBytes(m.size) : '') }], initialSort: ['name', 1] });
  p.append(t.el);
  fill(t, '/api/admin/devdrivers');
}

export const perfViews = {
  capacity: capacityView, partitions: partitionsView, ports: portsView, openfiles: openFilesView, dlls: dllsView,
  apps: appsView, hardware: hardwareView, devdrivers: devDriversView,
};
export { toast };
