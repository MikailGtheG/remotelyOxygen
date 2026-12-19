// Lokale Seite. Mit File System Access (Chromium-Browser) echte Ordner dieses Computers,
// die der Benutzer einmal freigibt. Sonst eine Ablage: Dateien/Ordner auswählen oder hineinziehen,
// Downloads landen im Download-Ordner des Browsers.
import { kvGet, kvSet } from './store.js';

export const hasFSA = typeof window.showDirectoryPicker === 'function';

const seg = (p) => p.split('/').filter(Boolean);
const extOf = (n) => { const i = n.lastIndexOf('.'); return i > 0 ? n.slice(i + 1).toLowerCase() : ''; };

function match(name, q) {
  const pat = q.includes('*') || q.includes('?') ? q : '*' + q + '*';
  const re = new RegExp('^' + pat.toLowerCase().replace(/[.+^${}()|[\]\\]/g, '\\$&').replace(/\*/g, '.*').replace(/\?/g, '.') + '$');
  return re.test(name.toLowerCase());
}

async function mapLimit(items, n, fn) {
  const out = new Array(items.length);
  let i = 0;
  await Promise.all(Array.from({ length: Math.min(n, items.length) }, async () => {
    while (i < items.length) { const k = i++; out[k] = await fn(items[k]); }
  }));
  return out;
}

// ------------------------------------------------------------------ echte lokale Ordner
export class LocalFS {
  constructor() {
    this.kind = 'local';
    this.fsa = true; // vom Browser freigegebene Ordner (File System Access)
    this.roots = null; // [{id, name, handle}]
  }
  title() { return 'Lokal – Dieser Computer'; }
  join(dir, name) { return dir + '/' + name; }
  parentOf(p) { const s = seg(p); return s.length <= 1 ? '' : s.slice(0, -1).join('/'); }
  display(p) {
    if (!p) return 'Freigegebene Ordner';
    const s = seg(p);
    const r = this.roots && this.roots.find((x) => x.id === s[0]);
    return [(r ? r.name : s[0]), ...s.slice(1)].join('\\');
  }

  async loadRoots() {
    if (!this.roots) this.roots = (await kvGet('localRoots')) || [];
    return this.roots;
  }
  // start: desktop, documents, downloads, pictures, music, videos – der Auswahldialog öffnet dort
  async addRoot(start) {
    const opts = { id: 'oxygen-' + (start || 'ordner'), mode: 'readwrite' };
    if (start) opts.startIn = start;
    const handle = await window.showDirectoryPicker(opts);
    await this.loadRoots();
    for (const r of this.roots) if (await r.handle.isSameEntry(handle)) return r.id;
    const r = { id: 'r' + Date.now().toString(36), name: handle.name, handle, start: start || '' };
    this.roots.push(r);
    await kvSet('localRoots', this.roots);
    return r.id;
  }
  async forgetRoot(id) {
    await this.loadRoots();
    this.roots = this.roots.filter((r) => r.id !== id);
    await kvSet('localRoots', this.roots);
  }

  async dirHandle(path, create = false) {
    await this.loadRoots();
    const s = seg(path);
    const r = this.roots.find((x) => x.id === s[0]);
    if (!r) throw new Error('Lokaler Ordner ist nicht mehr freigegeben');
    let perm = await r.handle.queryPermission({ mode: 'readwrite' });
    if (perm !== 'granted') perm = await r.handle.requestPermission({ mode: 'readwrite' });
    if (perm !== 'granted') throw new Error('Zugriff auf „' + r.name + '“ wurde nicht erlaubt');
    let h = r.handle;
    for (const part of s.slice(1)) h = await h.getDirectoryHandle(part, { create });
    return h;
  }
  async fileHandle(path) {
    const s = seg(path);
    const dh = await this.dirHandle(s.slice(0, -1).join('/'));
    return dh.getFileHandle(s[s.length - 1]);
  }

  async list(path) {
    if (!path) {
      await this.loadRoots();
      const entries = this.roots.map((r) => ({ name: r.name, path: r.id, dir: true, kind: 'localroot', size: 0, mtime: 0 }));
      // Schnellzugriff wie die Laufwerksliste in RA: übliche Orte mit einem Klick freigeben
      for (const [start, name] of [['desktop', 'Desktop'], ['documents', 'Dokumente'], ['downloads', 'Downloads'], ['pictures', 'Bilder'], ['videos', 'Videos'], ['music', 'Musik']]) {
        if (!this.roots.some((r) => r.start === start)) entries.push({ name: name + ' …', path: '', dir: false, kind: 'add', start, size: 0, mtime: 0 });
      }
      entries.push({ name: 'Anderen Ordner oder Laufwerk …', path: '', dir: false, kind: 'add', size: 0, mtime: 0 });
      return { path: '', parent: '', entries, total: 0, free: 0 };
    }
    const dh = await this.dirHandle(path);
    const handles = [];
    for await (const h of dh.values()) handles.push(h);
    const entries = await mapLimit(handles, 32, async (h) => {
      const e = { name: h.name, path: path + '/' + h.name, dir: h.kind === 'directory', size: 0, mtime: 0, hidden: h.name.startsWith('.') };
      if (!e.dir) {
        try { const f = await h.getFile(); e.size = f.size; e.mtime = f.lastModified; } catch (_) { /* gesperrt */ }
      }
      return e;
    });
    return { path, parent: this.parentOf(path), entries, total: 0, free: 0 };
  }

  async mkdir(dir, name) {
    const dh = await this.dirHandle(dir);
    try { await dh.getDirectoryHandle(name); return false; } catch (_) { /* gibt es noch nicht */ }
    await dh.getDirectoryHandle(name, { create: true });
    return true;
  }
  async rename(entry, name) {
    const h = entry.dir ? await this.dirHandle(entry.path) : await this.fileHandle(entry.path);
    if (typeof h.move !== 'function') throw new Error('Umbenennen lokaler Einträge unterstützt dieser Browser nicht');
    await h.move(name);
  }
  async remove(entry) {
    if (entry.kind === 'localroot') return this.forgetRoot(entry.path);
    const s = seg(entry.path);
    const dh = await this.dirHandle(s.slice(0, -1).join('/'));
    await dh.removeEntry(s[s.length - 1], { recursive: true });
  }
  async stat(path) {
    try {
      const h = await this.fileHandle(path);
      const f = await h.getFile();
      return { entry: { name: h.name, path, dir: false, size: f.size, mtime: f.lastModified } };
    } catch (_) {
      try { await this.dirHandle(path); return { entry: { name: seg(path).pop(), path, dir: true, size: 0, mtime: 0 } }; } catch (_) { return null; }
    }
  }
  async walk(path, fn, prefix = '') {
    const dh = await this.dirHandle(path);
    for await (const h of dh.values()) {
      const rel = prefix ? prefix + '/' + h.name : h.name;
      if (h.kind === 'directory') {
        if ((await fn({ rel, dir: true, size: 0, mtime: 0, name: h.name })) === false) return false;
        if ((await this.walk(path + '/' + h.name, fn, rel)) === false) return false;
      } else {
        let size = 0, mtime = 0;
        try { const f = await h.getFile(); size = f.size; mtime = f.lastModified; } catch (_) { /* gesperrt */ }
        if ((await fn({ rel, dir: false, size, mtime, name: h.name })) === false) return false;
      }
    }
    return true;
  }
  async tree(entry) {
    const out = [];
    await this.walk(entry.path, (e) => { out.push(e); if (out.length > 200000) throw new Error('Zu viele Dateien'); });
    return out;
  }
  async find(path, q) {
    const entries = [];
    let truncated = false;
    await this.walk(path, (e) => {
      if (match(e.name, q)) entries.push({ name: e.name, path: path + '/' + e.rel, dir: e.dir, size: e.size, mtime: e.mtime });
      if (entries.length >= 1000) { truncated = true; return false; }
      return true;
    });
    return { entries, truncated };
  }
  async read(path) { return { blob: await (await this.fileHandle(path)).getFile() }; }
  async readText(path, limit) { const f = (await this.read(path)).blob; return new Uint8Array(await f.slice(0, limit).arrayBuffer()); }

  // Schreiben aus Blob oder Datenstrom. Der Browser schreibt in eine Zwischendatei und ersetzt erst beim
  // Schließen – ein Abbruch hinterlässt keine halbe Datei.
  async write(dir, name, src, { offset = 0, onprogress, signal } = {}) {
    const dh = await this.dirHandle(dir);
    const fh = await dh.getFileHandle(name, { create: true });
    const w = await fh.createWritable({ keepExistingData: offset > 0 });
    try {
      if (offset) await w.seek(offset);
      const stream = src instanceof Blob ? src.slice(offset).stream() : src;
      const reader = stream.getReader();
      let done = 0;
      for (;;) {
        if (signal && signal.aborted) throw new DOMException('abgebrochen', 'AbortError');
        const { value, done: end } = await reader.read();
        if (end) break;
        await w.write(value);
        done += value.byteLength;
        if (onprogress) onprogress(done);
      }
      await w.close();
    } catch (e) {
      try { await w.abort(); } catch (_) { /* egal */ }
      throw e;
    }
  }
}

// ------------------------------------------------------------------ Ablage (ohne File System Access)
export class StageFS {
  constructor() {
    this.kind = 'stage';
    this.files = new Map(); // rel → File
    this.dirs = new Set();
  }
  title() { return 'Lokal – Ablage'; }
  join(dir, name) { return dir ? dir + '/' + name : name; }
  parentOf(p) { const s = seg(p); return s.length <= 1 ? '' : s.slice(0, -1).join('/'); }
  display(p) { return p ? 'Ablage\\' + seg(p).join('\\') : 'Ablage'; }

  add(rel, file) {
    const s = seg(rel);
    for (let i = 1; i < s.length; i++) this.dirs.add(s.slice(0, i).join('/'));
    this.files.set(s.join('/'), file);
  }
  addFiles(fileList) {
    for (const f of fileList) this.add(f.webkitRelativePath || f.name, f);
  }
  async addDataTransfer(dt) {
    const roots = [...dt.items].map((it) => (it.webkitGetAsEntry ? it.webkitGetAsEntry() : null)).filter(Boolean);
    if (!roots.length) { this.addFiles(dt.files); return; }
    const walk = async (entry, prefix) => {
      const rel = prefix ? prefix + '/' + entry.name : entry.name;
      if (entry.isFile) {
        this.add(rel, await new Promise((res, rej) => entry.file(res, rej)));
      } else {
        this.dirs.add(rel);
        const reader = entry.createReader();
        for (;;) {
          const batch = await new Promise((res, rej) => reader.readEntries(res, rej));
          if (!batch.length) break;
          for (const c of batch) await walk(c, rel);
        }
      }
    };
    for (const r of roots) await walk(r, '');
  }

  async list(path) {
    const depth = seg(path).length;
    const under = (p) => (path ? p.startsWith(path + '/') : true) && seg(p).length === depth + 1;
    const entries = [];
    for (const d of this.dirs) if (under(d)) entries.push({ name: seg(d).pop(), path: d, dir: true, size: 0, mtime: 0 });
    for (const [p, f] of this.files) if (under(p)) entries.push({ name: f.name, path: p, dir: false, size: f.size, mtime: f.lastModified });
    if (!path) {
      entries.push({ name: 'Dateien hinzufügen …', path: '', dir: false, kind: 'addfiles', size: 0, mtime: 0 });
      entries.push({ name: 'Ordner hinzufügen …', path: '', dir: false, kind: 'adddir', size: 0, mtime: 0 });
    }
    return { path, parent: this.parentOf(path), entries, total: 0, free: 0 };
  }
  async remove(entry) {
    for (const p of [...this.files.keys()]) if (p === entry.path || p.startsWith(entry.path + '/')) this.files.delete(p);
    for (const d of [...this.dirs]) if (d === entry.path || d.startsWith(entry.path + '/')) this.dirs.delete(d);
  }
  async tree(entry) {
    const out = [];
    for (const d of this.dirs) if (d.startsWith(entry.path + '/')) out.push({ rel: d.slice(entry.path.length + 1), dir: true, size: 0, mtime: 0 });
    for (const [p, f] of this.files) if (p.startsWith(entry.path + '/')) out.push({ rel: p.slice(entry.path.length + 1), dir: false, size: f.size, mtime: f.lastModified });
    out.sort((a, b) => (a.rel < b.rel ? -1 : 1));
    return out;
  }
  async find(path, q) {
    const entries = [];
    for (const [p, f] of this.files) if ((!path || p.startsWith(path + '/')) && match(f.name, q)) entries.push({ name: f.name, path: p, dir: false, size: f.size, mtime: f.lastModified });
    return { entries, truncated: false };
  }
  async read(path) { return { blob: this.files.get(path) }; }
  async readText(path, limit) { return new Uint8Array(await this.files.get(path).slice(0, limit).arrayBuffer()); }
}

export { extOf };
