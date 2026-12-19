// Dateisystem des entfernten Rechners über die Agent-API.
import { api, state } from '../util.js';

export class HelperAuthError extends Error {}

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

// Ohne Angaben: der Agent dieser Seite. Mit base/token: der Oxygen-Helfer auf diesem PC (lokale Seite).
export class RemoteFS {
  constructor({ base = '', token = '', kind = 'remote', title = '' } = {}) {
    this.kind = kind;
    this.base = base;
    this.token = token;
    this.fixedTitle = title;
    this.canTrash = true;
    this.canAttrs = true;
    this.browse = true; // Laufwerksliste, eingetippte Pfade, „Gehe zu“
    this.places = [];
    this.drives = [];
  }
  get host() { return (state.info && state.info.hostname) || location.hostname; }
  title() { return this.fixedTitle || 'Remote – ' + this.host; }

  // Anfragen: an den eigenen Agenten mit Sitzung und CSRF, an den Helfer mit Kopplungsschlüssel
  headers(extra = {}) {
    return this.base ? { ...extra, Authorization: 'Bearer ' + this.token } : extra;
  }
  async call(path, { method = 'GET', json } = {}) {
    if (!this.base) return api(path, { method, json });
    const opts = { method, credentials: 'omit', headers: this.headers() };
    if (json !== undefined) { opts.headers['Content-Type'] = 'application/json'; opts.body = JSON.stringify(json); }
    let r;
    try { r = await fetch(this.base + path, opts); } catch (_) { throw new Error('Oxygen-Helfer auf diesem PC antwortet nicht'); }
    if (r.status === 401 || r.status === 403) throw new HelperAuthError((await r.text()).trim() || 'Kopplung mit dem Oxygen-Helfer abgelaufen');
    if (!r.ok) throw new Error((await r.text()).trim() || 'Fehler ' + r.status);
    return (r.headers.get('content-type') || '').includes('application/json') ? r.json() : r.text();
  }
  fetchRaw(path, init = {}) {
    return fetch(this.base + path, { ...init, credentials: this.base ? 'omit' : 'same-origin', headers: this.headers(init.headers || {}) });
  }
  join(dir, name) { return joinPath(dir, name); }
  parentOf(p) { return dirOf(p); }

  async list(path) {
    const d = await this.call('/api/files/list?path=' + enc(path));
    const entries = d.entries.map(map);
    if (!path) { this.places = d.places || []; this.drives = entries; }
    return { path: d.path, parent: d.parent, entries, total: d.total || 0, free: d.free || 0 };
  }
  async ensurePlaces() { if (!this.places.length) await this.list(''); return this.places; }

  async mkdir(dir, name) {
    try {
      await this.call('/api/files/mkdir', { method: 'POST', json: { path: joinPath(dir, name) } });
      return true;
    } catch (e) {
      if (/existiert bereits/.test(e.message)) return false;
      throw e;
    }
  }
  rename(entry, name) {
    return this.call('/api/files/rename', { method: 'POST', json: { from: entry.path, to: joinPath(dirOf(entry.path), name) } });
  }
  remove(entry, { trash = false, recursive = true } = {}) {
    return this.call('/api/files/delete', { method: 'POST', json: { path: entry.path, recursive, trash } });
  }
  async stat(path) {
    try { return await this.call('/api/files/stat?path=' + enc(path)); } catch (e) {
      if (/nicht gefunden/.test(e.message)) return null;
      throw e;
    }
  }
  async tree(entry) {
    const d = await this.call('/api/files/tree?path=' + enc(entry.path));
    if (d.truncated) throw new Error('Zu viele Dateien (mehr als 200.000) in „' + entry.name + '“');
    return d.entries.map((e) => ({ rel: e.rel, dir: e.dir, size: e.size, mtime: Date.parse(e.mtime) }));
  }
  async find(path, q) {
    const d = await this.call('/api/files/find?path=' + enc(path) + '&q=' + enc(q));
    return { entries: d.entries.map(map), truncated: d.truncated };
  }
  setAttrs(req) { return this.call('/api/files/attr', { method: 'POST', json: req }); }

  // Lesen: Datenstrom ab offset (HTTP Range)
  async read(path, offset, signal) {
    const headers = offset ? { Range: 'bytes=' + offset + '-' } : {};
    const r = await this.fetchRaw('/api/files/download?path=' + enc(path), { headers, signal });
    if (!r.ok) throw new Error((await r.text()).trim() || 'Fehler ' + r.status);
    if (offset && r.status !== 206) throw new Error('Fortsetzen wird vom Ziel nicht unterstützt');
    return { stream: r.body };
  }
  async readText(path, limit) {
    const r = await this.fetchRaw('/api/files/download?path=' + enc(path), { headers: { Range: 'bytes=0-' + (limit - 1) } });
    if (!r.ok) throw new Error((await r.text()).trim() || 'Fehler ' + r.status);
    return new Uint8Array(await r.arrayBuffer());
  }

  // Schreiben: Blob per XHR (für Fortschrittsanzeige), mtime bleibt erhalten
  // Datenstrom (z. B. von einem anderen Agenten): in Abschnitten anhängen, damit beliebig große Dateien
  // ohne Zwischenspeicher im Browser übertragen werden
  async writeStream(dir, name, stream, { offset = 0, mtime = 0, overwrite = false, onprogress, signal } = {}) {
    const CHUNK = 16 << 20;
    const reader = stream.getReader();
    let parts = [], size = 0, pos = offset, first = true;
    const flush = async (last) => {
      const blob = new Blob(parts);
      parts = []; size = 0;
      const base = pos;
      await this.write(dir, name, blob, { offset: 0, append: base, final: last, mtime: last ? mtime : 0, overwrite: first && overwrite && !base, signal,
        onprogress: (n) => onprogress && onprogress(base - offset + n) });
      pos += blob.size;
      first = false;
    };
    try {
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        parts.push(value); size += value.byteLength;
        if (size >= CHUNK) await flush(false);
      }
      if (size || first) await flush(true);
      else if (mtime) await this.write(dir, name, new Blob([]), { append: pos, final: true, mtime, signal });
    } finally { reader.releaseLock(); }
    return { ok: true };
  }

  write(dir, name, src, { offset = 0, append = 0, final = false, mtime = 0, overwrite = false, onprogress, signal } = {}) {
    if (src && typeof src.getReader === 'function') return this.writeStream(dir, name, src, { offset, mtime, overwrite, onprogress, signal });
    if (!(src instanceof Blob)) return Promise.reject(new Error('interner Fehler: Quelle ist kein Blob'));
    return new Promise((resolve, reject) => {
      let u = '/api/files/upload?dir=' + enc(dir) + '&name=' + enc(name);
      if (append) u += '&offset=' + append + '&append=1' + (final ? '&final=1' : '');
      else if (offset) u += '&offset=' + offset;
      else if (overwrite) u += '&overwrite=1';
      if (mtime) u += '&mtime=' + Math.round(mtime);
      const x = new XMLHttpRequest();
      x.open('POST', this.base + u);
      if (this.base) x.setRequestHeader('Authorization', 'Bearer ' + this.token);
      else x.setRequestHeader('X-Oxygen-CSRF', state.me ? state.me.csrf : '');
      x.upload.onprogress = (e) => onprogress && onprogress(e.loaded);
      x.onload = () => (x.status >= 200 && x.status < 300 ? resolve(JSON.parse(x.responseText)) : reject(new Error(x.responseText.trim() || 'Fehler ' + x.status)));
      x.onerror = () => reject(new Error('Verbindung unterbrochen'));
      x.onabort = () => reject(new DOMException('abgebrochen', 'AbortError'));
      if (signal) signal.addEventListener('abort', () => x.abort(), { once: true });
      x.send(offset ? src.slice(offset) : src); // append: src ist bereits nur der neue Abschnitt
    });
  }
  downloadUrl(entry) {
    return (entry.dir ? '/api/files/zip?path=' : '/api/files/download?path=') + enc(entry.path);
  }
}
