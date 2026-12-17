import { api, h, ask, toast, fmtBytes, fmtDate, state } from './util.js';
import { handleError } from './app.js';

const sepOf = (p) => (p.includes('\\') ? '\\' : '/');
const join = (dir, name) => (dir.endsWith('/') || dir.endsWith('\\') ? dir + name : dir + sepOf(dir) + name);

export function filesView(main) {
  let cur = '';
  const crumbs = h('div', { class: 'crumbs' });
  const tbody = h('tbody');
  const progress = h('span', { class: 'progress' });
  const fileInput = h('input', { type: 'file', multiple: true, class: 'hidden', onchange: () => upload([...fileInput.files]) });
  const uploadBtn = h('button', { onclick: () => fileInput.click() }, 'Hochladen');
  const mkdirBtn = h('button', { onclick: mkdir }, 'Neuer Ordner');
  const table = h('table', {},
    h('thead', {}, h('tr', {}, h('th', {}, 'Name'), h('th', { class: 'num' }, 'Größe'), h('th', {}, 'Geändert'), h('th'))),
    tbody);
  const page = h('div', { class: 'page' },
    h('h1', {}, 'Dateien'),
    h('div', { class: 'bar' }, crumbs, h('span', { class: 'grow' }), progress, uploadBtn, mkdirBtn, h('button', { onclick: () => load(cur) }, 'Aktualisieren'), fileInput),
    table);
  main.append(page);

  // Ziehen & Ablegen zum Hochladen
  page.addEventListener('dragover', (e) => { if (cur) { e.preventDefault(); page.classList.add('drop'); } });
  page.addEventListener('dragleave', () => page.classList.remove('drop'));
  page.addEventListener('drop', (e) => { e.preventDefault(); page.classList.remove('drop'); if (cur) upload([...e.dataTransfer.files]); });

  async function load(path) {
    const d = await api('/api/files/list?path=' + encodeURIComponent(path));
    cur = d.path;
    uploadBtn.disabled = mkdirBtn.disabled = !cur;
    renderCrumbs(d.path);
    const rows = [];
    if (d.path) rows.push(h('tr', {}, h('td', { class: 'name' }, h('span', { class: 'dirlink', onclick: () => load(d.parent).catch(handleError) }, '⬑ ..')), h('td'), h('td'), h('td')));
    for (const e of d.entries) {
      const name = e.dir
        ? h('span', { class: 'dirlink', onclick: () => load(e.path).catch(handleError) }, '📁 ' + e.name)
        : h('span', {}, '📄 ' + e.name);
      const acts = h('div', { class: 'acts' });
      if (!e.dir) acts.append(h('a', { class: 'button', href: '/api/files/download?path=' + encodeURIComponent(e.path), download: '' }, 'Laden'));
      if (d.path) {
        acts.append(h('button', { onclick: () => rename(e) }, 'Umbenennen'));
        acts.append(h('button', { class: 'danger', onclick: () => remove(e) }, 'Löschen'));
      }
      rows.push(h('tr', {}, h('td', { class: 'name' }, name), h('td', { class: 'num' }, e.dir ? '' : fmtBytes(e.size)),
        h('td', {}, fmtDate(e.mtime)), h('td', {}, acts)));
    }
    if (!d.entries.length) rows.push(h('tr', {}, h('td', { class: 'muted', colspan: '4' }, 'Leerer Ordner')));
    tbody.replaceChildren(...rows);
  }

  function renderCrumbs(path) {
    const parts = [h('button', { onclick: () => load('').catch(handleError) }, 'Laufwerke')];
    if (path) {
      const sep = sepOf(path);
      const segs = path.split(sep).filter(Boolean);
      let acc = sep === '/' ? '/' : '';
      segs.forEach((s, i) => {
        acc = sep === '/' ? (acc === '/' ? '/' + s : acc + '/' + s) : (i === 0 ? s + '\\' : join(acc, s));
        const target = acc;
        parts.push(h('span', { class: 'muted' }, '›'), h('button', { onclick: () => load(target).catch(handleError) }, s));
      });
    }
    crumbs.replaceChildren(...parts);
  }

  async function mkdir() {
    const name = await ask('Neuer Ordner', { input: 'Neuer Ordner', ok: 'Anlegen' });
    if (!name) return;
    try { await api('/api/files/mkdir', { method: 'POST', json: { path: join(cur, name) } }); await load(cur); }
    catch (e) { handleError(e); }
  }

  async function rename(e) {
    const name = await ask('Umbenennen', { input: e.name, ok: 'Umbenennen' });
    if (!name || name === e.name) return;
    try { await api('/api/files/rename', { method: 'POST', json: { from: e.path, to: join(cur, name) } }); await load(cur); }
    catch (err) { handleError(err); }
  }

  async function remove(e) {
    const r = await ask(e.name + ' löschen?', {
      text: e.dir ? 'Der Ordner wird mit allem Inhalt endgültig gelöscht (kein Papierkorb).' : 'Die Datei wird endgültig gelöscht (kein Papierkorb).',
      ok: 'Löschen', danger: true,
    });
    if (!r) return;
    try { await api('/api/files/delete', { method: 'POST', json: { path: e.path, recursive: e.dir } }); await load(cur); toast('Gelöscht: ' + e.name); }
    catch (err) { handleError(err); }
  }

  // Hochladen mit XHR wegen Fortschrittsanzeige
  function uploadOne(file, overwrite) {
    return new Promise((resolve, reject) => {
      const x = new XMLHttpRequest();
      x.open('POST', '/api/files/upload?dir=' + encodeURIComponent(cur) + '&name=' + encodeURIComponent(file.name) + (overwrite ? '&overwrite=1' : ''));
      x.setRequestHeader('X-Oxygen-CSRF', state.me.csrf);
      x.upload.onprogress = (e) => { if (e.lengthComputable) progress.textContent = file.name + ': ' + Math.round(e.loaded / e.total * 100) + ' %'; };
      x.onload = () => (x.status === 200 ? resolve() : reject(Object.assign(new Error(x.responseText.trim() || 'Fehler ' + x.status), { status: x.status })));
      x.onerror = () => reject(new Error('Verbindung unterbrochen'));
      x.send(file);
    });
  }

  async function upload(list) {
    fileInput.value = '';
    for (const f of list) {
      try {
        await uploadOne(f, false);
      } catch (e) {
        if (e.status === 409 && await ask(f.name + ' existiert bereits', { text: 'Überschreiben?', ok: 'Überschreiben', danger: true })) {
          try { await uploadOne(f, true); } catch (e2) { handleError(e2); }
        } else if (e.status !== 409) {
          handleError(e);
        }
      }
    }
    progress.textContent = '';
    await load(cur).catch(handleError);
  }

  load('').catch(handleError);
}
