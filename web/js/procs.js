import { api, h, ask, toast, fmtBytes } from './util.js';
import { handleError } from './app.js';

export function procsView(main) {
  const filter = h('input', { placeholder: 'Filtern…', oninput: () => render() });
  const tbody = h('tbody');
  const info = h('span', { class: 'muted' });
  main.append(h('div', { class: 'page' },
    h('h1', {}, 'Prozesse'),
    h('div', { class: 'bar' }, filter, info, h('span', { class: 'grow' }), h('button', { onclick: () => load().catch(handleError) }, 'Aktualisieren')),
    h('table', {}, h('thead', {}, h('tr', {}, h('th', {}, 'Name'), h('th', { class: 'num' }, 'PID'), h('th', {}, 'Benutzer'),
      h('th', { class: 'num' }, 'Speicher'), h('th', { class: 'num' }, 'CPU-Zeit'), h('th'))), tbody)));

  let procs = [];
  function render() {
    const f = filter.value.trim().toLowerCase();
    const list = procs.filter((p) => !f || p.name.toLowerCase().includes(f) || String(p.pid) === f);
    info.textContent = list.length + ' von ' + procs.length;
    tbody.replaceChildren(...list.slice(0, 500).map((p) => h('tr', {},
      h('td', { class: 'name' }, p.name), h('td', { class: 'num' }, p.pid), h('td', {}, p.user || ''),
      h('td', { class: 'num' }, fmtBytes(p.mem)), h('td', { class: 'num' }, p.cpu_time.toFixed(1).replace('.', ',') + ' s'),
      h('td', {}, h('div', { class: 'acts' }, h('button', { class: 'danger', onclick: () => kill(p) }, 'Beenden'))))));
  }
  async function load() { procs = await api('/api/sys/procs'); render(); }
  async function kill(p) {
    const r = await ask(p.name + ' (PID ' + p.pid + ') beenden?', { text: 'Nicht gespeicherte Daten des Programms gehen verloren.',
      ok: 'Beenden', danger: true, checkbox: 'Sofort erzwingen (Linux: SIGKILL)' });
    if (!r) return;
    try { await api('/api/sys/kill', { method: 'POST', json: { pid: p.pid, force: !!r.checked } }); toast(p.name + ' beendet'); await load(); }
    catch (e) { handleError(e); }
  }
  load().catch(handleError);
  const t = setInterval(() => { if (!document.hidden) load().catch(() => {}); }, 5000);
  return () => clearInterval(t);
}
