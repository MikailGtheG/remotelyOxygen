// Computerverwaltung ▸ Prozesse – wie bei RA mit Programmsymbol, Priorität, Modulen und Beenden.
import { api, h, toast, fmtNum, pageHead, meter, ask } from './util.js';
import { handleError } from './app.js';
import { icon } from './icons.js';
import { table, tool, post } from './ui.js';

const noIcon = new Set(); // PIDs ohne Symbol (Linux, Systemprozesse) – nicht erneut anfragen

function procIcon(p) {
  if (noIcon.has(p.pid)) return icon('procs', 'pi');
  const img = h('img', { class: 'pi', src: '/api/sys/procicon?pid=' + p.pid, alt: '', width: '16', height: '16', loading: 'lazy' });
  img.addEventListener('error', () => { noIcon.add(p.pid); img.replaceWith(icon('procs', 'pi')); }, { once: true });
  return img;
}

export function procsView(main) {
  const prio = h('select', { 'aria-label': 'Priorität setzen' }, h('option', { value: '' }, 'Priorität …'),
    ...[['high', 'Hoch'], ['above', 'Höher als normal'], ['normal', 'Normal'], ['below', 'Niedriger als normal'], ['idle', 'Niedrig']].map(([v, l]) => h('option', { value: v }, l)));
  const t = table({
    key: (p) => p.pid,
    limit: 1000,
    columns: [
      { key: 'name', label: 'Name', render: (p) => h('span', { class: 'two-i' }, procIcon(p), h('b', {}, p.name)) },
      { key: 'pid', label: 'PID', num: true, width: 's', render: (p) => String(p.pid) },
      { key: 'user', label: 'Benutzer', width: 'l', cls: 'clip' },
      { key: 'cpu', label: 'CPU %', width: 'l', render: (p) => meter(p.cpu, fmtNum(p.cpu, 1) + ' %') },
      { key: 'mem', label: 'Arbeitsspeicher', num: true, width: 'm', render: (p) => fmtNum(p.mem / 1024, 0) + ' KB' },
      { key: 'cpu_time', label: 'CPU-Zeit', num: true, width: 'm', render: (p) => fmtNum(p.cpu_time, 1) + ' s' },
    ],
    initialSort: ['cpu', -1], select: true,
    toolbar: [prio, tool('list', 'Module …', () => { const p = t.selected(); if (p) location.hash = '#/dlls?pid=' + p.pid; else toast('Bitte zuerst einen Prozess auswählen', true); }),
      tool('close', 'Beenden …', () => { const p = t.selected(); if (p) kill(p); else toast('Bitte zuerst einen Prozess auswählen', true); }, { danger: true })],
  });
  main.append(h('div', { class: 'page' }, pageHead('procs', 'Prozesse'), t.el));
  prio.addEventListener('change', async () => {
    const v = prio.value;
    prio.value = '';
    const p = t.selected();
    if (!v) return;
    if (!p) return toast('Bitte zuerst einen Prozess auswählen', true);
    await post('/api/sys/priority', { pid: p.pid, priority: v }, 'Priorität von „' + p.name + '“ geändert');
  });
  async function load() { t.set(await api('/api/sys/procs?sort=cpu')); }
  async function kill(p) {
    const r = await ask('„' + p.name + '“ (PID ' + p.pid + ') beenden?', { text: 'Nicht gespeicherte Daten des Programms gehen verloren.',
      ok: 'Beenden', danger: true, checkbox: 'Sofort erzwingen (Linux: SIGKILL)' });
    if (!r) return;
    try { await api('/api/sys/kill', { method: 'POST', json: { pid: p.pid, force: !!r.checked } }); toast(p.name + ' wurde beendet'); await load(); }
    catch (e) { handleError(e); }
  }
  t.loading();
  load().catch(handleError);
  const timer = setInterval(() => { if (!document.hidden) load().catch(() => {}); }, 3000);
  return () => clearInterval(timer);
}
