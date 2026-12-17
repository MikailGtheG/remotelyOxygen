// Dateisystem des entfernten Rechners über die Agent-API.
import { api, state } from '../util.js';

const enc = encodeURIComponent;

export function sepOf(p) { return p.includes('\\') ? '\\' : '/'; }
export function joinPath(dir, name) { return dir.endsWith('/') || dir.endsWith('\\') ? dir + name : dir + sepOf(dir) + name; }
export function dirOf(p) {
  const s = sepOf(p);
  const t = p.endsWith(s) && p.length > 3 ? p.slice(0, -1) : p;
  const i = t.lastIndexOf(s);
  if (i < 0) return '';
  const d = t.slice(0, i);
  if (/^[A-Za-z]:$/.test(d)) return d + '\\';
  return d === '' ? '/' : d;
}
export function baseOf(p) {
  const s = sepOf(p);
  const t = p.endsWith(s) && p.length > 1 ? p.slice(0, -1) : p;
  return t.slice(t.lastIndexOf(s) + 1) || p;
}

const map = (e) => ({ ...e, mtime: e.mtime ? Date.parse(e.mtime) : 0 });

export class RemoteFS {
  constructor() {
    this.kind = 'remote';
    this.canTrash = true;
    this.canAttrs = true;
    this.places = [];
    this.drives = [];
  }
  get host() { return (state.info && state.info.hostname) || location.hostname; }
  title() { return 'Remote – ' + this.host; }
  join(dir, name) { return joinPath(dir, name); }
  parentOf(p) { return dirOf(p); }

  async list(path) {
    const d = await api('/api/files/list?path=' + enc(path));
    const entries = d.entries.map(map);
    if (!path) { this.places = d.places || []; this.drives = entries; }
    return { path: d.path, parent: d.parent, entries, total: d.total || 0, free: d.free || 0 };
  }
  async ensurePlaces() { if (!this.places.length) await this.list(''); return this.places; }

  async mkdir(dir, name) {
    try {
      await api('/api/files/mkdir', { method: 'POST', json: { path: joinPath(dir, name) } });
      return true;
    } catch (e) {
      if (/existiert bereits/.test(e.message)) return false;
      throw e;
    }
  }
  rename(entry, name) {
    return api('/api/files/rename', { method: 'POST', json: { from: entry.path, to: joinPath(dirOf(entry.path), name) } });
  }
  remove(entry, { trash = false, recursive = true } = {}) {
    return api('/api/files/delete', { method: 'POST', json: { path: entry.path, recursive, trash } });
  }
  async stat(path) {
    try { const d = await api('/api/files/stat?path=' + enc(path)); return { ...d, entry: map(d.entry) }; } catch (e) {
      if (/nicht gefunden/.test(e.message)) return null;
      throw e;
    }
  }
  async tree(entry) {
    const d = await api('/api/files/tree?path=' + enc(entry.path));
    if (d.skipped) throw new Error('Unvollständige Dateiliste: ' + d.skipped + ' Einträge ausgelassen');
    if (d.truncated) throw new Error('Zu viele Dateien (mehr als 200.000) in „' + entry.name + '“');
    return d.entries.map((e) => ({ rel: e.rel, dir: e.dir, size: e.size, mtime: Date.parse(e.mtime) }));
  }
  async find(path, q) {
    const d = await api('/api/files/find?path=' + enc(path) + '&q=' + enc(q));
    return { entries: d.entries.map(map), truncated: d.truncated };
  }
  setAttrs(req) { return api('/api/files/attr', { method: 'POST', json: req }); }

  // Lesen: Datenstrom ab offset (HTTP Range)
  async read(path, offset, signal) {
    const headers = offset ? { Range: 'bytes=' + offset + '-' } : {};
    const r = await fetch('/api/files/download?path=' + enc(path), { credentials: 'same-origin', headers, signal });
    if (!r.ok) throw new Error((await r.text()).trim() || 'Fehler ' + r.status);
    if (offset && r.status !== 206) throw new Error('Fortsetzen wird vom Ziel nicht unterstützt');
    return { stream: r.body };
  }
  async readText(path, limit) {
    const r = await fetch('/api/files/download?path=' + enc(path), { credentials: 'same-origin', headers: { Range: 'bytes=0-' + (limit - 1) } });
    if (!r.ok) throw new Error((await r.text()).trim() || 'Fehler ' + r.status);
    return new Uint8Array(await r.arrayBuffer());
  }

  // Schreiben: Blob per XHR (für Fortschrittsanzeige), mtime bleibt erhalten
  write(dir, name, src, { offset = 0, mtime = 0, overwrite = false, onprogress, signal } = {}) {
    if (!(src instanceof Blob)) return Promise.reject(new Error('interner Fehler: Quelle ist kein Blob'));
    return new Promise((resolve, reject) => {
      let u = '/api/files/upload?dir=' + enc(dir) + '&name=' + enc(name);
      if (offset) u += '&offset=' + offset;
      else if (overwrite) u += '&overwrite=1';
      if (mtime) u += '&mtime=' + Math.round(mtime);
      const x = new XMLHttpRequest();
      x.open('POST', u);
      x.setRequestHeader('X-Oxygen-CSRF', state.me ? state.me.csrf : '');
      x.upload.onprogress = (e) => onprogress && onprogress(e.loaded);
      x.onload = () => (x.status >= 200 && x.status < 300 ? resolve(JSON.parse(x.responseText)) : reject(new Error(x.responseText.trim() || 'Fehler ' + x.status)));
      x.onerror = () => reject(new Error('Verbindung unterbrochen'));
      x.onabort = () => reject(new DOMException('abgebrochen', 'AbortError'));
      if (signal) signal.addEventListener('abort', () => x.abort(), { once: true });
      signal?.throwIfAborted();
      x.send(offset ? src.slice(offset) : src);
    });
  }
  downloadUrl(entry) {
    return (entry.dir ? '/api/files/zip?path=' : '/api/files/download?path=') + enc(entry.path);
  }
}
