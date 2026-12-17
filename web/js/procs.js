import { api, h, ask, toast, fmtNum, card, pageHead, meter } from './util.js';
import { handleError } from './app.js';
import { icon } from './icons.js';

export function procsView(main) {
  const filter = h('input', { placeholder: 'Name oder PID filtern…', oninput: () => render() });
  const info = h('span', { class: 'muted' });
  const sortSel = h('select', { title: 'Sortierung', onchange: () => load().catch(handleError) },
    h('option', { value: 'cpu' }, 'Nach CPU'), h('option', { value: 'mem' }, 'Nach Arbeitsspeicher'));
  const tbody = h('tbody');
  const refresh = h('button', { class: 'ib', title: 'Aktualisieren', 'aria-label': 'Aktualisieren', onclick: () => load().catch(handleError) }, icon('refresh'));
  const c = card('procs-page', 'Prozesse', { tools: [filter, info, sortSel, refresh] });
  c.body.append(h('div', { class: 'scroll' }, h('table', {}, h('thead', {}, h('tr', {}, h('th', {}, 'Name'), h('th', { class: 'num' }, 'PID'),
    h('th', {}, 'Benutzer'), h('th', {}, 'CPU %'), h('th', { class: 'num' }, 'RAM-Nutzung'), h('th', { class: 'num' }, 'CPU-Zeit'), h('th'))), tbody)));
  main.append(h('div', { class: 'page' }, pageHead('procs', 'Prozesse'), c.el));

  let procs = [];
  function render() {
    const f = filter.value.trim().toLowerCase();
    const list = procs.filter((p) => !f || p.name.toLowerCase().includes(f) || String(p.pid) === f);
    info.textContent = list.length + ' von ' + procs.length;
    tbody.replaceChildren(...list.slice(0, 500).map((p) => h('tr', {},
      h('td', { class: 'name' }, p.name), h('td', { class: 'num' }, p.pid), h('td', {}, p.user || ''),
      h('td', {}, meter(p.cpu, fmtNum(p.cpu, 1) + ' %')),
      h('td', { class: 'num' }, fmtNum(p.mem / 1024, 0) + ' KB'), h('td', { class: 'num' }, fmtNum(p.cpu_time, 1) + ' s'),
      h('td', {}, h('div', { class: 'acts' }, h('button', { class: 'x', title: 'Prozess beenden', 'aria-label': p.name + ' beenden', onclick: () => kill(p) }, icon('close')))))));
  }
  async function load() { procs = await api('/api/sys/procs?sort=' + sortSel.value); render(); }
  async function kill(p) {
    const r = await ask('„' + p.name + '“ (PID ' + p.pid + ') beenden?', { text: 'Nicht gespeicherte Daten des Programms gehen verloren.',
      ok: 'Beenden', danger: true, checkbox: 'Sofort erzwingen (Linux: SIGKILL)' });
    if (!r) return;
    try { await api('/api/sys/kill', { method: 'POST', json: { pid: p.pid, force: !!r.checked } }); toast(p.name + ' wurde beendet'); await load(); }
    catch (e) { handleError(e); }
  }
  load().catch(handleError);
  const t = setInterval(() => { if (!document.hidden) load().catch(() => {}); }, 3000);
  return () => clearInterval(t);
}
