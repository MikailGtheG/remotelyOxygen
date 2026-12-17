import { equalBytes, checkEntry } from './integrity.js';
// Übertragung zwischen lokaler und entfernter Seite: Kopieren, Verschieben, Replizieren, Synchronisieren.
// Fortschritt, Konfliktabfrage (Überschreiben/Fortsetzen/Überspringen) und Abbruch wie im RA-Dateitransfer.
import { h, fmtBytes, fmtDate, fmtNum } from '../util.js';
import { kvGet, kvSet } from './store.js';

const relJoin = (fs, base, rel) => rel.split('/').reduce((p, s) => fs.join(p, s), base);
const isAbort = (e) => e && e.name === 'AbortError';
// Windows-Ziele und lokale Ordner unterscheiden Groß-/Kleinschreibung nicht
const caseless = (t) => t.dst.kind !== 'remote' || t.dstDir.includes('\\');

// ------------------------------------------------------------------ Dialoge
function fmtLeft(sec) {
  if (!isFinite(sec) || sec < 0) return '';
  sec = Math.round(sec);
  const m = Math.floor(sec / 60), s = sec % 60;
  return m >= 60 ? Math.floor(m / 60) + ' h ' + (m % 60) + ' min' : m + ':' + String(s).padStart(2, '0') + ' min';
}

function progressDialog(title, onCancel) {
  const cur = h('p', { class: 'xf-cur' }, 'Die Liste der zu kopierenden Dateien wird erstellt …');
  const bar = () => { const i = h('i'); return { el: h('span', { class: 'xf-bar' }, i), i }; };
  const b1 = bar(), b2 = bar();
  const t1 = h('span', { class: 'xf-val' }, ''), t2 = h('span', { class: 'xf-val' }, '');
  const speed = h('span', {}, ''), left = h('span', {}, '');
  const cancel = h('button', { onclick: onCancel }, 'Abbrechen');
  const d = h('dialog', { class: 'xfer' },
    h('h3', {}, title), cur,
    h('div', { class: 'xf-grid' },
      h('span', { class: 'muted' }, 'Aktuell'), b1.el, t1,
      h('span', { class: 'muted' }, 'Gesamt'), b2.el, t2),
    h('div', { class: 'xf-foot muted' }, speed, left),
    h('div', { class: 'bar' }, cancel));
  d.addEventListener('cancel', (e) => { e.preventDefault(); onCancel(); });
  document.body.append(d);
  d.showModal();
  const pct = (a, b) => (b ? Math.min(100, a / b * 100) : 100);
  return {
    text(s) { cur.textContent = s; },
    file(done, size) { b1.i.style.width = pct(done, size).toFixed(1) + '%'; t1.textContent = fmtNum(pct(done, size)) + ' % (' + fmtBytes(done) + ' / ' + fmtBytes(size) + ')'; },
    total(done, size, bps) {
      b2.i.style.width = pct(done, size).toFixed(1) + '%';
      t2.textContent = fmtNum(pct(done, size)) + ' % (' + fmtBytes(done) + ' / ' + fmtBytes(size) + ')';
      speed.textContent = bps ? 'Übertragungsgeschwindigkeit: ' + fmtBytes(bps) + '/s' : '';
      left.textContent = bps ? 'noch ' + fmtLeft((size - done) / bps) : '';
    },
    close() { d.close(); d.remove(); },
    el: d,
  };
}

// Konflikt: Datei existiert bereits (Texte wie RA)
function conflictDialog(name, oldE, newE, canResume) {
  return new Promise((resolve) => {
    const b = (label, v, cls) => h('button', { class: cls || '', onclick: () => done(v) }, label);
    const d = h('dialog', { class: 'conflict' },
      h('h3', {}, 'Datei existiert bereits'),
      h('p', {}, '„' + name + '“ existiert bereits.'),
      h('div', { class: 'cf-grid' },
        h('span', { class: 'muted' }, 'Alt'), h('span', {}, fmtBytes(oldE.size)), h('span', {}, fmtDate(oldE.mtime) || '–'),
        h('span', { class: 'muted' }, 'Neu'), h('span', {}, fmtBytes(newE.size)), h('span', {}, fmtDate(newE.mtime) || '–')),
      h('div', { class: 'cf-btns' },
        b('Überschreiben', 'overwrite', 'primary'), b('Alle überschreiben', 'overwriteAll'),
        canResume ? b('Fortsetzen', 'resume') : null, canResume ? b('Alle fortsetzen', 'resumeAll') : null,
        b('Überspringen', 'skip'), b('Alle überspringen', 'skipAll'),
        b('Abbrechen', 'cancel')));
    function done(v) { d.close(); d.remove(); resolve(v); }
    d.addEventListener('cancel', (e) => { e.preventDefault(); done('cancel'); });
    document.body.append(d);
    d.showModal();
  });
}

export function confirmDialog(title, lines, okLabel, { danger = false, note = '' } = {}) {
  return new Promise((resolve) => {
    const d = h('dialog', {},
      h('h3', {}, title),
      ...lines.map((l) => h('p', { class: 'cf-line' }, l)),
      note ? h('p', { class: 'muted small' }, note) : null,
      h('div', { class: 'bar' },
        h('button', { onclick: () => done(false) }, 'Abbrechen'),
        h('button', { class: danger ? 'danger' : 'primary', onclick: () => done(true) }, okLabel)));
    function done(v) { d.close(); d.remove(); resolve(v); }
    d.addEventListener('cancel', () => done(false));
    document.body.append(d);
    d.showModal();
  });
}

// ------------------------------------------------------------------ Abgleichstand
// Browser können die Änderungszeit lokal geschriebener Dateien nicht setzen. Damit Replizieren und
// Synchronisieren trotzdem stimmen, merkt sich der Browser nach jeder Übertragung Größe und Zeit beider Seiten.
function syncKey(localPath, remotePath) { return 'sync|' + location.host + '|' + remotePath + '|' + localPath; }

async function remember(local, remote) {
  await kvSet(syncKey(local.path, remote.path), { ls: local.size, lm: local.mtime, rs: remote.size, rm: remote.mtime });
}

// Vergleich zweier Dateien: 0 gleich, 1 lokal neuer, -1 entfernt neuer
async function compare(local, remote) {
  const rec = await kvGet(syncKey(local.path, remote.path));
  const lSame = rec && rec.ls === local.size && rec.lm === local.mtime;
  const rSame = rec && rec.rs === remote.size && rec.rm === remote.mtime;
  if (lSame && rSame) return 0;
  if (lSame) return -1;
  if (rSame) return 1;
  if (local.size === remote.size && Math.abs(local.mtime - remote.mtime) < 2000) return 0; // FAT: 2 s
  return local.mtime >= remote.mtime ? 1 : -1;
}

// ------------------------------------------------------------------ Ausführen
export class Transfer {
  constructor(title) {
    this.ctrl = new AbortController();
    this.title = title;
    this.ok = 0; this.skipped = 0; this.failed = []; this.failedRel = new Set();
    this.choice = null;
  }

  async run(tasks, { move = null } = {}) {
    const dlg = progressDialog(this.title, () => this.ctrl.abort());
    const total = tasks.reduce((s, t) => s + (t.t === 'file' ? t.size : 0), 0);
    let doneBytes = 0;
    const samples = [];
    const listing = new Map();
    const bps = () => {
      const now = performance.now();
      while (samples.length > 2 && now - samples[0][0] > 4000) samples.shift();
      if (samples.length < 2) return 0;
      const [t0, b0] = samples[0], [t1, b1] = samples[samples.length - 1];
      return t1 > t0 ? (b1 - b0) / (t1 - t0) * 1000 : 0;
    };
    dlg.total(0, total, 0);
    try {
      for (const t of tasks) {
        if (this.ctrl.signal.aborted) throw new DOMException('abgebrochen', 'AbortError');
        try {
          if (t.t === 'mkdir') {
            dlg.text('Ordner „' + t.name + '“ wird angelegt …');
            await t.fs.mkdir(t.dir, t.name);
            listing.delete(t.fs.join(t.dir, t.name));
          } else if (t.t === 'delete') {
            dlg.text('„' + t.entry.name + '“ wird gelöscht …');
            if (this.failed.length || this.skipped) break;
            await checkEntry(t.fs, t.entry.path, t.entry);
            this.ctrl.signal.throwIfAborted();
            await t.fs.remove(t.entry, { recursive: false });
          } else {
            await this.copyFile(t, dlg, listing, (n) => {
              dlg.file(n, t.size);
              dlg.total(doneBytes + n, total, bps());
              samples.push([performance.now(), doneBytes + n]);
            });
            doneBytes += t.size;
            dlg.total(doneBytes, total, bps());
            if (move && t.result === 'ok') {
              await checkEntry(t.src, t.srcPath, { ...t, dir: false });
              this.ctrl.signal.throwIfAborted();
              await t.src.remove({ path: t.srcPath, name: t.name, dir: false }, { recursive: false });
            }
          }
        } catch (e) {
          if (isAbort(e)) throw e;
          this.failed.push((t.name || (t.entry && t.entry.name)) + ': ' + e.message);
          if (t.rel) this.failedRel.add(t.rel);
        }
      }
      if (move && !this.failed.length && !this.skipped) {
        // Nur geplante, inzwischen leere Ordner, von innen nach außen.
        for (const t of tasks.filter((x) => x.t === 'mkdir').reverse()) {
          this.ctrl.signal.throwIfAborted();
          await move.fs.remove(t.source, { recursive: false })
            .catch((err) => this.failed.push(t.name + ': ' + err.message));
        }
      }
    } catch (e) {
      if (!isAbort(e)) throw e;
      this.cancelled = true;
    } finally {
      dlg.close();
    }
    return this;
  }

  async copyFile(t, dlg, listing, progress) {
    dlg.text('„' + t.name + '“ wird kopiert');
    dlg.file(0, t.size);
    let offset = 0, overwrite = !!t.overwrite;
    if (!t.overwrite) {
      if (!listing.has(t.dstDir)) {
        const m = new Map();
        for (const e of (await t.dst.list(t.dstDir)).entries) m.set(caseless(t) ? e.name.toLowerCase() : e.name, e);
        listing.set(t.dstDir, m);
      }
      const m = listing.get(t.dstDir);
      const old = m && m.get(caseless(t) ? t.name.toLowerCase() : t.name);
      if (old) {
        if (old.dir) throw new Error('Am Ziel gibt es einen Ordner mit diesem Namen');
        const canResume = old.size < t.size && t.dst.kind !== 'stage';
        let c = this.choice;
        if (c === 'resumeAll' && !canResume) c = null;
        if (!c) {
          c = await conflictDialog(t.name, old, t, canResume);
          if (c.endsWith('All')) this.choice = c;
        }
        if (c === 'cancel') { this.ctrl.abort(); throw new DOMException('abgebrochen', 'AbortError'); }
        if (c.startsWith('skip')) { this.skipped++; t.result = 'skip'; if (t.rel) this.failedRel.add(t.rel); return; }
        if (c.startsWith('resume')) offset = old.size;
        overwrite = true;
      }
    }
    const dstPath = t.dst.join(t.dstDir, t.name);
    const signal = this.ctrl.signal;
    if (t.expected) await checkEntry(t.dst, dstPath, t.expected);
    if (t.sync) await checkEntry(t.src, t.srcPath, { ...t, dir: false });
    if (offset && !await equalBytes(t.src, t.srcPath, t.dst, dstPath, offset, signal, true)) {
      throw new Error('Fortsetzen abgelehnt: Dateiinhalt stimmt nicht überein');
    }
    signal.throwIfAborted();
    const src = await t.src.read(t.srcPath, offset, this.ctrl.signal);
    await t.dst.write(t.dstDir, t.name, src.blob || src.stream, {
      offset, overwrite, mtime: t.mtime, signal: this.ctrl.signal,
      onprogress: (n) => progress(offset + n),
    });
    listing.delete(t.dstDir);
    dlg.text('„' + t.name + '“ wird geprüft');
    if (!await equalBytes(t.src, t.srcPath, t.dst, dstPath, t.size, signal)) {
      throw new Error('Integritätsprüfung fehlgeschlagen – Quelle bleibt erhalten');
    }
    signal.throwIfAborted();
    progress(t.size);
    t.result = 'ok';
    this.ok++;
    // Abgleichstand merken (nur zwischen lokal und entfernt)
    if (t.src.kind === 'local' && t.dst.kind === 'remote') {
      await remember({ path: t.srcPath, size: t.size, mtime: t.mtime }, { path: dstPath, size: t.size, mtime: Math.round(t.mtime) });
    } else if (t.src.kind === 'remote' && t.dst.kind === 'local') {
      const st = await t.dst.stat(dstPath);
      if (st) await remember({ path: dstPath, size: st.entry.size, mtime: st.entry.mtime }, { path: t.srcPath, size: t.size, mtime: t.mtime });
    }
  }

  summary(verb = 'übertragen') {
    if (this.cancelled) return { msg: 'Operation wurde abgebrochen. ' + this.ok + ' Datei(en) ' + verb + '.', err: true };
    if (this.failed.length) return { msg: this.ok + ' erfolgreich ' + verb + ', ' + this.failed.length + ' fehlgeschlagen: ' + this.failed.slice(0, 3).join('; '), err: true };
    if (!this.ok && !this.skipped) return { msg: 'Keine Dateien kopiert.', err: false };
    return { msg: this.ok + ' Datei(en) erfolgreich ' + verb + (this.skipped ? ', ' + this.skipped + ' übersprungen' : '') + '.', err: false };
  }
}

// Aufgabenliste zum Kopieren/Verschieben markierter Einträge
export async function planCopy(src, entries, dst, dstDir, onStatus) {
  const tasks = [];
  for (const e of entries) {
    if (e.dir) {
      onStatus && onStatus('Liste der Verzeichnisse von „' + e.name + '“ wird gelesen …');
      tasks.push({ t: 'mkdir', fs: dst, source: e, dir: dstDir, name: e.name, rel: e.name });
      for (const it of await src.tree(e)) {
        const parts = it.rel.split('/');
        const name = parts.pop();
        const dDir = relJoin(dst, dstDir, [e.name, ...parts].join('/'));
        if (it.dir) tasks.push({ t: 'mkdir', fs: dst, source: { path: relJoin(src, e.path, it.rel), name, dir: true }, dir: dDir, name, rel: e.name + '/' + it.rel });
        else tasks.push({ t: 'file', src, srcPath: relJoin(src, e.path, it.rel), dst, dstDir: dDir, name, size: it.size, mtime: it.mtime, rel: e.name + '/' + it.rel });
      }
    } else {
      tasks.push({ t: 'file', src, srcPath: e.path, dst, dstDir, name: e.name, size: e.size, mtime: e.mtime, rel: e.name });
    }
  }
  return tasks;
}

// Replizieren (A → B, B wird wie A; Überzähliges in B wird gelöscht) und Synchronisieren (beide Richtungen,
// neuere Datei gewinnt). Liefert Aufgaben und eine Zusammenfassung wie RA.
export async function planSync(mode, A, aDir, B, bDir) {
  const tree = async (fs, dir) => new Map((await fs.tree({ path: dir, name: dir, dir: true })).map((e) => [e.rel, e]));
  const [ta, tb] = await Promise.all([tree(A, aDir), tree(B, bDir)]);
  const names = new Map();
  for (const rel of [...ta.keys(), ...tb.keys()]) {
    const key = rel.toLowerCase();
    if (names.has(key) && names.get(key) !== rel) throw new Error('Mehrdeutige Schreibweise: ' + rel);
    names.set(key, rel);
  }
  const loc = A.kind === 'local' ? A : B.kind === 'local' ? B : null;
  const pathIn = (fs, dir, rel) => relJoin(fs, dir, rel);
  const split = (fs, dir, rel) => { const p = rel.split('/'); const name = p.pop(); return { dir: relJoin(fs, dir, p.join('/')), name }; };
  const fileTask = (src, sDir, dst, dDir, e, overwrite) => {
    const { dir, name } = split(dst, dDir, e.rel);
    const expected = (dst === B ? tb : ta).get(e.rel);
    return { t: 'file', sync: true, expected, src, srcPath: pathIn(src, sDir, e.rel), dst, dstDir: dir, name, size: e.size, mtime: e.mtime, overwrite: !!expected, rel: e.rel };
  };
  const mk = (fs, dDir, rel) => { const { dir, name } = split(fs, dDir, rel); return { t: 'mkdir', fs, dir, name, rel }; };
  const cmp = async (a, b, rel) => {
    if (!loc) return a.size === b.size && Math.abs(a.mtime - b.mtime) < 2000 ? 0 : (a.mtime >= b.mtime ? 1 : -1);
    const l = A === loc ? { path: pathIn(A, aDir, rel), size: a.size, mtime: a.mtime } : { path: pathIn(B, bDir, rel), size: b.size, mtime: b.mtime };
    const r = A === loc ? { path: pathIn(B, bDir, rel), size: b.size, mtime: b.mtime } : { path: pathIn(A, aDir, rel), size: a.size, mtime: a.mtime };
    const c = await compare(l, r);
    return A === loc ? c : -c; // >0: A neuer
  };
  const tasks = [], dels = [];
  const s = { same: 0, sameBytes: 0, copyTo: 0, copyToBytes: 0, syncTo: 0, syncToBytes: 0, copyFrom: 0, copyFromBytes: 0, syncFrom: 0, syncFromBytes: 0, del: 0, delBytes: 0, conflicts: [] };
  for (const [rel, a] of ta) {
    const b = tb.get(rel);
    if (!b) {
      tasks.push(a.dir ? mk(B, bDir, rel) : fileTask(A, aDir, B, bDir, a, true));
      if (!a.dir) { s.copyTo++; s.copyToBytes += a.size; }
      continue;
    }
    if (a.dir !== b.dir) throw new Error('Typkonflikt zwischen Datei und Ordner: ' + rel);
    if (a.dir) continue;
    let c = await cmp(a, b, rel);
    if (c === 0 && !await equalBytes(A, pathIn(A, aDir, rel), B, pathIn(B, bDir, rel), a.size)) {
      if (mode !== 'replicate') throw new Error('Gleiche Metadaten, unterschiedliche Inhalte: ' + rel);
      c = 1;
    }
    if (c === 0) { s.same++; s.sameBytes += a.size; continue; }
    if (mode === 'replicate' || c > 0) { tasks.push(fileTask(A, aDir, B, bDir, a, true)); s.syncTo++; s.syncToBytes += a.size; }
    else { tasks.push(fileTask(B, bDir, A, aDir, b, true)); s.syncFrom++; s.syncFromBytes += b.size; }
  }
  for (const [rel, b] of tb) {
    if (ta.has(rel)) continue;
    const parent = rel.includes('/') ? rel.slice(0, rel.lastIndexOf('/')) : '';
    if (mode === 'replicate') {
      dels.push({ t: 'delete', fs: B, entry: { ...b, path: pathIn(B, bDir, rel), name: rel.split('/').pop(), dir: b.dir } });
      s.del++; if (!b.dir) s.delBytes += b.size;
    } else {
      tasks.push(b.dir ? mk(A, aDir, rel) : fileTask(B, bDir, A, aDir, b, true));
      if (!b.dir) { s.copyFrom++; s.copyFromBytes += b.size; }
    }
  }
  // Erst nach erfolgreicher Prüfung löschen, Kinder vor Eltern.
  return { tasks: [...tasks, ...dels.reverse()], summary: s };
}
