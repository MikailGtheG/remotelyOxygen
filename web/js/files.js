// Dateitransfer – zweispaltig wie der RemotelyAnywhere-Dateitransfer: links Lokal, rechts Remote.
// Symbolleiste „Gehen zu / Bearbeiten / Übertragen / Wählen“, Tastatur wie im Original (F2, F5, F6, F7, Entf …).
import { h, ask, toast, fmtBytes, fmtDate, fmtNum, pageHead } from './util.js';
import { icon } from './icons.js';
import { handleError } from './app.js';
import { RemoteFS, baseOf } from './fm/remote-fs.js';
import { LocalFS, StageFS, hasFSA, extOf } from './fm/local-fs.js';
import { helperStatus, pairHelper, helperFS, reportClient } from './fm/helper.js';
import { Transfer, planCopy, planSync, confirmDialog } from './fm/transfer.js';

const OPT_KEY = 'oxygen.fm';
const DRIVE_KIND = { fixed: 'Lokales Laufwerk', removable: 'Wechseldatenträger', remote: 'Netzlaufwerk', cdrom: 'CD/DVD-Laufwerk', ramdisk: 'RAM-Laufwerk' };
const PLACE_ICON = { desktop: 'desktop', documents: 'docs', downloads: 'download', home: 'home', pictures: 'image', videos: 'video', music: 'music' };
const EDIT_LIMIT = 2 << 20;

function loadOpts() {
  const d = { hidden: false, system: false, sort: 'name', dir: 1 };
  try { return { ...d, ...JSON.parse(localStorage.getItem(OPT_KEY) || '{}') }; } catch (_) { return d; }
}
function saveOpts(o) { try { localStorage.setItem(OPT_KEY, JSON.stringify(o)); } catch (_) { /* egal */ } }

const fmtStamp = (t) => fmtDate(t);

function globRe(pat) {
  return new RegExp('^' + pat.toLowerCase().replace(/[.+^${}()|[\]\\]/g, '\\$&').replace(/\*/g, '.*').replace(/\?/g, '.') + '$');
}

// ------------------------------------------------------------------ Aufklappmenü (hell, Fluent)
let openMenu = null;
function closeMenu() { if (openMenu) { openMenu.remove(); openMenu = null; } }
document.addEventListener('pointerdown', (e) => { if (openMenu && !openMenu.contains(e.target) && !e.target.closest('.fm-drop')) closeMenu(); }, true);

function dropMenu(anchor, items) {
  if (openMenu && openMenu.anchor === anchor) { closeMenu(); return; }
  closeMenu();
  const m = h('div', { class: 'fmenu', role: 'menu' });
  for (const it of items()) {
    if (it === '-') { m.append(h('hr')); continue; }
    if (it.head) { m.append(h('div', { class: 'fm-head' }, it.head)); continue; }
    const dis = it.disabled && it.disabled();
    const b = h('button', { class: 'mi' + (it.checked && it.checked() ? ' on' : ''), role: 'menuitem', disabled: dis },
      h('span', { class: 'mi-ico' }, it.checked ? (it.checked() ? icon('check') : null) : (it.icon ? icon(it.icon) : null)),
      h('span', { class: 'mi-l' }, it.label), h('span', { class: 'mi-k' }, it.key || ''));
    b.addEventListener('click', () => { closeMenu(); it.run(); });
    m.append(b);
  }
  const r = anchor.getBoundingClientRect();
  m.style.left = Math.round(r.left) + 'px';
  m.style.top = Math.round(r.bottom + 4) + 'px';
  m.anchor = anchor;
  document.body.append(m);
  const mr = m.getBoundingClientRect();
  if (mr.right > innerWidth - 8) m.style.left = Math.round(innerWidth - 8 - mr.width) + 'px';
  openMenu = m;
  const first = m.querySelector('button:not(:disabled)');
  if (first) first.focus();
  m.addEventListener('keydown', (e) => {
    const bs = [...m.querySelectorAll('button:not(:disabled)')];
    const i = bs.indexOf(document.activeElement);
    if (e.key === 'ArrowDown') { e.preventDefault(); bs[(i + 1) % bs.length].focus(); }
    if (e.key === 'ArrowUp') { e.preventDefault(); bs[(i - 1 + bs.length) % bs.length].focus(); }
    if (e.key === 'Escape') { e.preventDefault(); closeMenu(); anchor.focus(); }
  });
}

// „Ordner freigeben“ und ähnliche Zeilen: öffnen schon beim einfachen Klick
const isAdd = (e) => !!e && ['add', 'addfiles', 'adddir'].includes(e.kind);

// ------------------------------------------------------------------ Fenster (eine Seite)
class Pane {
  constructor(fm, fs, side) {
    this.fm = fm; this.fs = fs; this.side = side;
    this.path = ''; this.parent = ''; this.entries = []; this.rows = [];
    this.sel = new Set(); this.cursor = 0; this.anchor = 0;
    this.total = 0; this.free = 0; this.search = null;
    this.typed = ''; this.typedAt = 0;

    this.titleEl = h('span', { class: 'pn-t' });
    this.pathInput = h('input', { class: 'pn-path', spellcheck: 'false', 'aria-label': 'Pfad' });
    this.pathIco = h('span', { class: 'pn-pico' }, icon('folder'));
    const dd = h('button', { class: 'pn-dd fm-drop', title: 'Laufwerke und Orte', 'aria-label': 'Laufwerke und Orte' }, icon('down'));
    dd.addEventListener('click', () => dropMenu(dd, () => this.placesMenu()));
    this.pathInput.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') { e.preventDefault(); this.goTyped(this.pathInput.value.trim()); }
      if (e.key === 'Escape') { this.pathInput.value = this.displayPath(); this.list.focus(); }
    });
    this.upBtn = h('button', { class: 'pn-b', title: 'Hoch (Rücktaste)', 'aria-label': 'Hoch', onclick: () => this.up() }, icon('up'));
    const refresh = h('button', { class: 'pn-b', title: 'Aktualisieren (Strg+R)', 'aria-label': 'Aktualisieren', onclick: () => this.reload() }, icon('refresh'));

    this.colgroup = h('colgroup', {}, h('col'), h('col', { class: 'c-type' }), h('col', { class: 'c-size' }), h('col', { class: 'c-date' }));
    const th = (key, label, cls) => {
      const el = h('th', { class: cls || '', 'data-sort': key }, h('span', {}, label), h('span', { class: 'sort-i' }));
      el.addEventListener('click', () => this.fm.setSort(key));
      return el;
    };
    this.thead = h('thead', {}, h('tr', {}, th('name', 'Name'), th('type', 'Typ'), th('size', 'Größe', 'num'), th('date', 'Geändert')));
    this.tbody = h('tbody');
    this.hint = h('div', { class: 'pn-hint hidden' });
    this.list = h('div', { class: 'pn-list', tabindex: '0', role: 'grid', 'aria-label': side === 'left' ? 'Lokale Dateien' : 'Entfernte Dateien' },
      h('table', { class: 'pn-table' }, this.colgroup, this.thead, this.tbody), this.hint);
    this.infoEl = h('div', { class: 'pn-info' });
    this.statusEl = h('div', { class: 'pn-status' });
    this.el = h('section', { class: 'pane' },
      h('div', { class: 'pn-h' }, icon(fs.kind === 'remote' ? 'remote' : 'computer'), this.titleEl),
      h('div', { class: 'pn-bar' }, refresh, this.upBtn, h('div', { class: 'pn-combo' }, this.pathIco, this.pathInput, dd)),
      this.banner = h('div', { class: 'pn-banner hidden', role: 'status' }),
      this.list,
      h('div', { class: 'pn-foot' }, this.infoEl, this.statusEl));

    this.el.addEventListener('pointerdown', () => this.fm.activate(this));
    this.list.addEventListener('focus', () => this.fm.activate(this));
    this.list.addEventListener('keydown', (e) => this.onKey(e));
    this.tbody.addEventListener('click', (e) => this.onClick(e));
    this.tbody.addEventListener('dblclick', (e) => { const i = this.rowIndex(e); if (i >= 0 && !isAdd(this.rows[i])) this.open(i); });
    this.tbody.addEventListener('contextmenu', (e) => this.onContext(e));
    this.list.addEventListener('dragstart', (e) => this.onDragStart(e));
    this.list.addEventListener('dragover', (e) => this.onDragOver(e));
    this.list.addEventListener('dragleave', () => this.list.classList.remove('drop'));
    this.list.addEventListener('drop', (e) => this.onDrop(e));
  }

  displayPath() {
    if (this.search) return 'Suchergebnisse für „' + this.search.q + '“';
    return this.fs.display ? this.fs.display(this.path) : (this.path || 'Laufwerksliste');
  }

  async go(path, { select = null, keepSel = false } = {}) {
    const prev = this.path;
    const d = await this.fs.list(path);
    this.search = null;
    this.path = d.path; this.parent = d.parent; this.entries = d.entries;
    this.total = d.total; this.free = d.free;
    if (!keepSel || prev !== this.path) this.sel.clear();
    this.build();
    let ci = 0;
    const want = select || (prev && prev !== this.path && this.fs.parentOf(prev) === this.path ? prev : null);
    if (want) { const k = this.rows.findIndex((r) => r.path === want || r.name === want); if (k >= 0) ci = k; }
    if (!keepSel || prev !== this.path) { this.cursor = ci; this.anchor = ci; }
    this.render();
    this.fm.update();
  }
  reload() {
    if (this.search) return this.runSearch(this.search.q, this.search.base);
    return this.go(this.path, { keepSel: true }).catch(handleError);
  }
  up() {
    if (this.search) return this.go(this.search.base).catch(handleError);
    if (!this.path) return;
    return this.go(this.parent).catch(handleError);
  }
  async goTyped(v) {
    try {
      if (!v) return await this.go('');
      if (!this.fs.browse) { toast('Lokale Pfade bitte über die Liste oder „Ordner freigeben …“ wählen – oder den Oxygen-Helfer verbinden', true); return; }
      const st = await this.fs.stat(v);
      if (!st) throw new Error('„' + v + '“ wurde nicht gefunden');
      if (st.entry.dir) await this.go(st.entry.path);
      else await this.go(this.fs.parentOf(st.entry.path), { select: st.entry.path });
      this.list.focus();
    } catch (e) { handleError(e); }
  }

  // anderes Dateisystem für diese Seite (z. B. Oxygen-Helfer statt Browser-Ordner)
  setFs(fs) {
    this.fs = fs;
    this.path = '';
    this.search = null;
    this.hint.classList.add('hidden');
    this.hint.replaceChildren();
    return this.go('');
  }

  isDriveList() { return !this.path && this.fs.browse && !this.search; }

  // sichtbare Zeilen: Filter, Sortierung, „..“ oben
  build() {
    const o = this.fm.opts;
    let es = this.entries.filter((e) => (o.hidden || !e.hidden) && (o.system || !e.system) || e.kind);
    const pseudo = es.filter((e) => e.kind === 'add' || e.kind === 'addfiles' || e.kind === 'adddir');
    es = es.filter((e) => !pseudo.includes(e));
    if (!this.isDriveList()) {
      const k = o.sort, dir = o.dir;
      const val = (e) => (k === 'size' ? e.size : k === 'date' ? e.mtime : k === 'type' ? (e.dir ? '' : extOf(e.name)) : e.name.toLowerCase());
      es.sort((a, b) => {
        if (a.dir !== b.dir) return a.dir ? -1 : 1;
        const x = val(a), y = val(b);
        const c = x < y ? -1 : x > y ? 1 : 0;
        return (c || (a.name.toLowerCase() < b.name.toLowerCase() ? -1 : 1)) * dir;
      });
    }
    const rows = [];
    if (this.search) rows.push({ parentRow: true, name: '..', path: this.search.base });
    else if (this.path) rows.push({ parentRow: true, name: '..', path: this.parent });
    rows.push(...es);
    if (this.isDriveList() && this.fs.places && this.fs.places.length) rows.push({ sep: 'Orte' }, ...this.fs.places);
    if (pseudo.length && this.fs.fsa && !this.path && !this.search) rows.push({ sep: 'Ordner freigeben' });
    rows.push(...pseudo);
    this.rows = rows;
  }

  cells(e) {
    if (e.sep) return [h('td', { class: 'pn-sep', colspan: '4' }, e.sep)];
    let ico = 'file', name = e.name, sub = null, type = '', size = '', date = '';
    if (e.parentRow) { ico = 'up'; type = 'übergeordnet'; }
    else if (e.kind === 'add' && e.start) { ico = PLACE_ICON[e.start] || 'folderPlus'; type = 'freigeben'; }
    else if (e.kind === 'add' || e.kind === 'adddir') { ico = 'folderPlus'; }
    else if (e.kind === 'addfiles') { ico = 'filePlus'; }
    else if (e.kind && DRIVE_KIND[e.kind] && this.isDriveList()) {
      ico = 'drive'; sub = e.label || null; type = DRIVE_KIND[e.kind];
      size = e.total ? fmtBytes(e.total) : ''; date = e.total ? 'Frei: ' + fmtBytes(e.free) : '';
    } else if (e.kind && PLACE_ICON[e.kind]) { ico = PLACE_ICON[e.kind]; type = 'Ort'; sub = e.path; }
    else if (e.kind === 'localroot') { ico = 'folderLink'; type = 'Freigabe'; }
    else {
      ico = e.dir ? 'folder' : 'file';
      type = e.dir ? 'Ordner' : extOf(e.name);
      size = e.dir ? '' : fmtBytes(e.size);
      date = fmtStamp(e.mtime);
      if (this.search) sub = this.fs.parentOf(e.path);
    }
    const nm = h('td', { class: 'nm' }, h('span', { class: 'nm-w' }, icon(ico, 'ic-' + ico),
      h('span', { class: 'nm-t' }, name), sub ? h('span', { class: 'nm-s' }, sub) : null));
    return [nm, h('td', { class: 'ty' }, type), h('td', { class: 'num' }, size), h('td', { class: 'dt' }, date)];
  }

  // Auswahl und Cursor an den vorhandenen Zeilen zeigen. Ein Klick darf die Zeilen nicht neu aufbauen: Sonst
  // verschwindet das angeklickte Element, und Doppelklick wie Ziehen mit der Maus laufen ins Leere.
  mark() {
    this.rows.forEach((e, i) => {
      const c = this.tbody.children[i].classList;
      c.toggle('sel', this.sel.has(e.path) && !e.parentRow && !e.sep && !e.kind);
      c.toggle('cur', i === this.cursor);
    });
  }

  render() {
    this.tbody.replaceChildren(...this.rows.map((e, i) => {
      const tr = h('tr', { 'data-i': i, class: (e.sep ? 'sep' : '') + (e.hidden ? ' dim' : ''), draggable: e.sep || e.parentRow || e.kind ? 'false' : 'true' }, ...this.cells(e));
      return tr;
    }));
    this.mark();
    if (!this.rows.length) this.tbody.append(h('tr', {}, h('td', { class: 'empty', colspan: '4' }, 'Leerer Ordner')));
    for (const th of this.thead.querySelectorAll('th')) {
      const on = th.dataset.sort === this.fm.opts.sort && !this.isDriveList();
      th.classList.toggle('on', on);
      th.querySelector('.sort-i').replaceChildren(on ? icon(this.fm.opts.dir > 0 ? 'up' : 'down') : '');
    }
    this.titleEl.textContent = this.fs.title();
    this.pathInput.value = this.displayPath();
    this.pathInput.readOnly = !this.fs.browse;
    this.pathIco.replaceChildren(icon(this.search ? 'search' : this.path ? 'folder' : 'drive'));
    this.upBtn.disabled = !this.path && !this.search;
    if (this.fs.fsa) {
      const show = !this.path && !this.search;
      this.hint.classList.toggle('hidden', !show);
      if (show && !this.hint.childNodes.length) {
        this.hint.append(icon('info'), h('span', {}, 'Ein Klick auf einen Ort gibt ihn frei; der Browser fragt einmal nach Erlaubnis, danach steht der Ordner hier wie ein Laufwerk. ',
          'Ganze Laufwerke wie C:\\ gibt kein Browser frei – dafür gibt es den Oxygen-Helfer (Hinweis oben). Ohne Helfer Dateien einfach aus dem Explorer auf die Remote-Seite ziehen.'));
      }
    }
    this.status();
    this.scrollToCursor();
  }

  real() { return this.rows.filter((e) => !e.parentRow && !e.sep && !(e.kind && !DRIVE_KIND[e.kind] && !PLACE_ICON[e.kind] && e.kind !== 'localroot')); }
  // Auswahl für Aktionen: markierte Einträge, sonst der Eintrag unter dem Cursor
  selected() {
    const marked = this.real().filter((e) => this.sel.has(e.path));
    if (marked.length) return marked;
    const c = this.rows[this.cursor];
    return c && !c.parentRow && !c.sep && !(c.kind && ['add', 'addfiles', 'adddir'].includes(c.kind)) ? [c] : [];
  }
  inFolder() { return !!this.path && !this.search; }

  status() {
    const files = this.real().filter((e) => !e.kind);
    const marked = files.filter((e) => this.sel.has(e.path));
    const sum = (a) => a.reduce((s, e) => s + (e.dir ? 0 : e.size), 0);
    let s = fmtNum(marked.length) + ' von ' + fmtNum(files.length) + ' Dateien ausgewählt; Größe: ' + fmtBytes(sum(marked)) + ' von ' + fmtBytes(sum(files));
    if (this.free) s += '; frei ' + fmtBytes(this.free);
    if (this.isDriveList()) s = 'Laufwerksliste';
    this.statusEl.textContent = s;
    const c = this.rows[this.cursor];
    let info = ' ';
    if (c && c.parentRow) info = 'übergeordnet: ' + (this.fs.display ? this.fs.display(c.path) : c.path || 'Laufwerksliste');
    else if (c && !c.sep && !c.kind) info = c.name + (c.dir ? '' : '; Größe: ' + fmtBytes(c.size)) + (c.mtime ? '; geändert: ' + fmtStamp(c.mtime) : '');
    else if (c && c.kind && DRIVE_KIND[c.kind]) info = c.name + (c.label ? ' (' + c.label + ')' : '') + (c.total ? '; ' + fmtBytes(c.total) + ', frei ' + fmtBytes(c.free) : '');
    this.infoEl.textContent = info;
  }

  scrollToCursor() {
    const tr = this.tbody.children[this.cursor];
    if (!tr) return;
    const L = this.list, head = this.thead.offsetHeight;
    if (tr.offsetTop - head < L.scrollTop) L.scrollTop = tr.offsetTop - head;
    else if (tr.offsetTop + tr.offsetHeight > L.scrollTop + L.clientHeight) L.scrollTop = tr.offsetTop + tr.offsetHeight - L.clientHeight;
  }

  rowIndex(e) { const tr = e.target.closest('tr[data-i]'); return tr ? Number(tr.dataset.i) : -1; }

  setCursor(i, { extend = false, toggle = false, only = false } = {}) {
    i = Math.max(0, Math.min(this.rows.length - 1, i));
    if (this.rows[i] && this.rows[i].sep) i += i >= this.cursor ? 1 : -1;
    i = Math.max(0, Math.min(this.rows.length - 1, i));
    const sel = (e) => e && !e.parentRow && !e.sep && !(e.kind && ['add', 'addfiles', 'adddir'].includes(e.kind));
    if (extend) {
      this.sel.clear();
      const [a, b] = [Math.min(this.anchor, i), Math.max(this.anchor, i)];
      for (let k = a; k <= b; k++) if (sel(this.rows[k])) this.sel.add(this.rows[k].path);
    } else if (toggle) {
      const e = this.rows[i];
      if (sel(e)) { if (this.sel.has(e.path)) this.sel.delete(e.path); else this.sel.add(e.path); }
      this.anchor = i;
    } else if (only) {
      this.sel.clear();
      if (sel(this.rows[i])) this.sel.add(this.rows[i].path);
      this.anchor = i;
    }
    this.cursor = i;
    this.mark();
    this.status();
    this.scrollToCursor();
    this.fm.update();
  }

  onClick(e) {
    const i = this.rowIndex(e);
    if (i < 0) return;
    this.list.focus();
    if (e.shiftKey) this.setCursor(i, { extend: true });
    else if (e.ctrlKey || e.metaKey) this.setCursor(i, { toggle: true });
    else this.setCursor(i, { only: true });
    const r = this.rows[i];
    if (isAdd(r)) this.open(i);
  }

  onContext(e) {
    const i = this.rowIndex(e);
    if (i < 0) return;
    e.preventDefault();
    if (!this.sel.has(this.rows[i].path)) this.setCursor(i, { only: true });
    const anchor = h('span', { class: 'ctx-anchor' });
    anchor.style.left = e.clientX + 'px'; anchor.style.top = e.clientY + 'px';
    document.body.append(anchor);
    dropMenu(anchor, () => this.fm.contextItems());
    setTimeout(() => anchor.remove(), 0);
  }

  async open(i) {
    const e = this.rows[i];
    if (!e || e.sep) return;
    try {
      if (e.parentRow) return void await (this.search ? this.go(this.search.base) : this.go(e.path));
      if (e.kind === 'add') { const id = await this.fs.addRoot(e.start); return void await this.go(id); }
      if (e.kind === 'addfiles' || e.kind === 'adddir') return this.fm.pickStage(e.kind === 'adddir');
      if (e.dir) return void await this.go(e.path);
      if (this.search) return void await this.go(this.fs.parentOf(e.path), { select: e.path });
      this.fm.cmd('edit');
    } catch (err) { if (err.name !== 'AbortError') handleError(err); }
  }

  async runSearch(q, base) {
    try {
      toast('Suche läuft …');
      const r = await this.fs.find(base, q);
      this.search = { q, base };
      this.entries = r.entries;
      this.sel.clear(); this.cursor = 0; this.anchor = 0;
      this.build(); this.render(); this.fm.update();
      toast(fmtNum(r.entries.length) + ' Treffer' + (r.truncated ? ' (gekürzt)' : ''));
    } catch (e) { handleError(e); }
  }

  onKey(e) {
    const fm = this.fm, k = e.key, ctrl = e.ctrlKey || e.metaKey;
    const page = Math.max(1, Math.floor(this.list.clientHeight / 32) - 1);
    const move = (i) => { e.preventDefault(); this.setCursor(i, e.shiftKey ? { extend: true } : { only: !ctrl }); };
    if (k === 'ArrowDown') return move(this.cursor + 1);
    if (k === 'ArrowUp') return move(this.cursor - 1);
    if (k === 'PageDown') return move(this.cursor + page);
    if (k === 'PageUp') return move(this.cursor - page);
    if (k === 'Home') return move(0);
    if (k === 'End') return move(this.rows.length - 1);
    if (k === 'Tab') { e.preventDefault(); fm.other(this).list.focus(); return; }
    if (k === 'Enter' && e.altKey) { e.preventDefault(); return fm.cmd('props'); }
    if (k === 'Enter') { e.preventDefault(); return this.open(this.cursor); }
    if (k === 'Backspace') { e.preventDefault(); return this.up(); }
    if (k === ' ' || k === 'Insert') { e.preventDefault(); this.setCursor(this.cursor, { toggle: true }); if (k === 'Insert') this.setCursor(this.cursor + 1); return; }
    const map = { F2: 'rename', F4: 'edit', F5: 'copy', F6: 'move', F7: 'mkdir', Delete: e.shiftKey ? 'deleteNow' : 'delete', F8: 'delete' };
    if (map[k] && !ctrl) { e.preventDefault(); return fm.cmd(map[k]); }
    if (ctrl && k.toLowerCase() === 'a') { e.preventDefault(); return fm.cmd('selAll'); }
    if (ctrl && k.toLowerCase() === 'r') { e.preventDefault(); return this.reload(); }
    if (ctrl && k.toLowerCase() === 'f') { e.preventDefault(); return fm.cmd('find'); }
    if (ctrl && k.toLowerCase() === 'g') { e.preventDefault(); return fm.cmd('goto'); }
    if (ctrl && k === '\\') { e.preventDefault(); return this.go('').catch(handleError); }
    if (k === '+' && !ctrl) { e.preventDefault(); return fm.cmd('selPattern'); }
    if (k === '-' && !ctrl) { e.preventDefault(); return fm.cmd('deselPattern'); }
    if (k === '*' && !ctrl) { e.preventDefault(); return fm.cmd('selInvert'); }
    // Tippen springt zum ersten passenden Namen
    if (k.length === 1 && !ctrl && !e.altKey) {
      const now = Date.now();
      this.typed = (now - this.typedAt < 900 ? this.typed : '') + k.toLowerCase();
      this.typedAt = now;
      const i = this.rows.findIndex((r) => !r.sep && !r.parentRow && r.name.toLowerCase().startsWith(this.typed));
      if (i >= 0) this.setCursor(i, { only: true });
    }
  }

  // Ziehen & Ablegen zwischen den Seiten und aus dem Explorer
  onDragStart(e) {
    const i = this.rowIndex(e);
    if (i < 0) return;
    if (!this.sel.has(this.rows[i].path)) this.setCursor(i, { only: true });
    e.dataTransfer.setData('application/x-oxygen-pane', this.side);
    e.dataTransfer.effectAllowed = 'copyMove';
  }
  onDragOver(e) {
    const types = [...e.dataTransfer.types];
    const internal = types.includes('application/x-oxygen-pane');
    if (!internal && !types.includes('Files')) return;
    if (!internal && this.fs.kind !== 'stage' && !this.inFolder()) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = e.shiftKey ? 'move' : 'copy';
    this.list.classList.add('drop');
  }
  async onDrop(e) {
    e.preventDefault();
    this.list.classList.remove('drop');
    const from = e.dataTransfer.getData('application/x-oxygen-pane');
    this.fm.activate(this);
    if (from) {
      if (from === this.side) return;
      this.fm.activate(this.fm.other(this));
      return this.fm.cmd(e.shiftKey ? 'move' : 'copy');
    }
    try {
      if (this.fs.kind === 'stage') { await this.fs.addDataTransfer(e.dataTransfer); return void await this.go(this.path); }
      const tmp = new StageFS();
      await tmp.addDataTransfer(e.dataTransfer);
      const top = (await tmp.list('')).entries.filter((x) => !x.kind);
      await this.fm.copyFrom(tmp, top, this, false);
    } catch (err) { handleError(err); }
  }

  placesMenu() {
    const items = [{ label: 'Laufwerksliste', icon: 'drive', key: 'Strg+\\', run: () => this.go('').catch(handleError) }];
    if (this.fs.browse) {
      const add = (list) => list.forEach((d) => items.push({ label: d.name + (d.label ? ' (' + d.label + ')' : ''), icon: PLACE_ICON[d.kind] || 'drive', run: () => this.go(d.path).catch(handleError) }));
      if (this.fs.drives.length) { items.push('-'); add(this.fs.drives); }
      if (this.fs.places.length) { items.push('-'); add(this.fs.places); }
    } else if (this.fs.fsa) {
      items.push('-');
      for (const r of this.fs.roots || []) items.push({ label: r.name, icon: 'folderLink', run: () => this.go(r.id).catch(handleError) });
      items.push({ label: 'Ordner freigeben …', icon: 'folderPlus', run: () => this.fs.addRoot().then((id) => this.go(id)).catch((e) => e.name !== 'AbortError' && handleError(e)) });
    }
    return items;
  }
}

// ------------------------------------------------------------------ Ansicht
export function filesView(main, me) {
  const remote = new RemoteFS();
  if (me && me.features.legacy) remote.canTrash = false; // Windows XP: kein Papierkorb über die Schnittstelle
  const local = hasFSA ? new LocalFS() : new StageFS();
  const fm = {
    opts: loadOpts(),
    active: null,
    setSort(key) {
      if (this.opts.sort === key) this.opts.dir *= -1; else { this.opts.sort = key; this.opts.dir = 1; }
      saveOpts(this.opts);
      for (const p of [L, R]) { p.build(); p.render(); }
    },
    activate(p) {
      if (this.active === p) return;
      this.active = p;
      L.el.classList.toggle('active', p === L);
      R.el.classList.toggle('active', p === R);
      this.update();
    },
    other(p) { return p === L ? R : L; },
    update: () => updateTools(),
    cmd: (c) => run(c),
    contextItems: () => contextItems(),
    pickStage: (dirs) => pickStage(dirs),
    copyFrom: (src, entries, dstPane, move) => copyFrom(src, entries, dstPane, move),
  };
  const L = new Pane(fm, local, 'left');
  const R = new Pane(fm, remote, 'right');

  // Symbolleiste wie RA: Gruppen mit Aufklappmenü und Symbolknöpfen
  const tools = {};
  const tb = (id, ic, title) => (tools[id] = h('button', { class: 'tb', title, 'aria-label': title, onclick: () => run(id) }, icon(ic)));
  const group = (label, items, ...btns) => {
    const b = h('button', { class: 'tb-g fm-drop', 'aria-haspopup': 'menu' }, label, icon('down'));
    b.addEventListener('click', () => dropMenu(b, items));
    return h('div', { class: 'tb-grp' }, b, ...btns);
  };
  const goItems = () => [
    { label: 'Laufwerksliste', icon: 'drive', key: 'Strg+\\', run: () => fm.active.go('').catch(handleError) },
    { label: 'Hoch', icon: 'up', key: 'Rücktaste', disabled: () => !fm.active.path && !fm.active.search, run: () => fm.active.up() },
    { label: 'Gehe zu Ordner …', icon: 'goto', key: 'Strg+G', disabled: () => !fm.active.fs.browse, run: () => run('goto') },
    { label: 'Aktualisieren', icon: 'refresh', key: 'Strg+R', run: () => fm.active.reload() },
    ...(fm.active.fs.browse && fm.active.fs.places.length ? ['-', { head: 'Orte auf ' + (fm.active.fs === remote ? remote.host : 'diesem PC') }, ...fm.active.fs.places.map((p) => ({ label: p.name, icon: PLACE_ICON[p.kind], run: () => fm.active.go(p.path).catch(handleError) }))] : []),
  ];
  const editItems = () => [
    { label: 'Neuer Ordner …', icon: 'folderPlus', key: 'F7', disabled: () => !can('mkdir'), run: () => run('mkdir') },
    { label: 'Umbenennen …', icon: 'rename', key: 'F2', disabled: () => !can('rename'), run: () => run('rename') },
    { label: 'Bearbeiten', icon: 'edit', key: 'F4', disabled: () => !can('edit'), run: () => run('edit') },
    '-',
    { label: 'In Papierkorb verschieben', icon: 'trash', key: 'Entf', disabled: () => !can('delete') || !fm.active.fs.canTrash, run: () => run('delete') },
    { label: 'Löschen', icon: 'delete', key: fm.active.fs.canTrash ? 'Umschalt+Entf' : 'Entf', disabled: () => !can('delete'), run: () => run('deleteNow') },
    '-',
    { label: 'Dateien suchen …', icon: 'search', key: 'Strg+F', disabled: () => !can('find'), run: () => run('find') },
    { label: 'Eigenschaften', icon: 'props', key: 'Alt+Eingabe', disabled: () => !can('props'), run: () => run('props') },
  ];
  const xferItems = () => [
    { label: 'Kopieren', icon: 'copy', key: 'F5', disabled: () => !can('copy'), run: () => run('copy') },
    { label: 'Verschieben', icon: 'move', key: 'F6', disabled: () => !can('move'), run: () => run('move') },
    '-',
    { label: 'Replizieren', icon: 'replicate', disabled: () => !can('sync'), run: () => run('replicate') },
    { label: 'Aktuelle Ordner synchronisieren', icon: 'sync', disabled: () => !can('sync'), run: () => run('merge') },
    ...(L.fs.kind === 'stage' ? ['-', { label: 'Dateien zur Ablage hinzufügen …', icon: 'filePlus', run: () => pickStage(false) }, { label: 'Ordner zur Ablage hinzufügen …', icon: 'folderPlus', run: () => pickStage(true) }] : []),
  ];
  const selItems = () => [
    { label: 'Alles markieren', icon: 'selAll', key: 'Strg+A', run: () => run('selAll') },
    { label: 'Markierung aufheben', icon: 'selNone', run: () => run('selNone') },
    { label: 'Markierung umkehren', icon: 'selInvert', key: '*', run: () => run('selInvert') },
    '-',
    { label: 'Dateien auswählen …', icon: 'selPlus', key: '+', run: () => run('selPattern') },
    { label: 'Auswahl der Dateien aufheben …', icon: 'selMinus', key: '−', run: () => run('deselPattern') },
  ];
  const viewItems = () => [
    { label: 'Ausgeblendete Dateien anzeigen', checked: () => fm.opts.hidden, run: () => toggleOpt('hidden') },
    { label: 'Systemdateien anzeigen', checked: () => fm.opts.system, run: () => toggleOpt('system') },
    '-',
    ...[['name', 'Nach Namen sortieren'], ['type', 'Nach Typ sortieren'], ['size', 'Nach Größe sortieren'], ['date', 'Nach Datum sortieren']]
      .map(([k, l]) => ({ label: l, checked: () => fm.opts.sort === k, run: () => fm.setSort(k) })),
  ];
  function toggleOpt(k) { fm.opts[k] = !fm.opts[k]; saveOpts(fm.opts); for (const p of [L, R]) { p.build(); p.render(); } }

  const toolbar = h('div', { class: 'fm-tools' },
    group('Gehen zu', goItems, tb('drives', 'drive', 'Laufwerksliste'), tb('up', 'up', 'Hoch (Rücktaste)')),
    h('span', { class: 'tb-sep' }),
    group('Bearbeiten', editItems, tb('mkdir', 'folderPlus', 'Neuer Ordner (F7)'), tb('rename', 'rename', 'Umbenennen (F2)'), tb('delete', 'trash', 'Löschen (Entf)'), tb('props', 'props', 'Eigenschaften (Alt+Eingabe)')),
    h('span', { class: 'tb-sep' }),
    group('Übertragen', xferItems, tb('copy', 'copy', 'Kopieren (F5)'), tb('move', 'move', 'Verschieben (F6)'), tb('replicate', 'replicate', 'Replizieren'), tb('merge', 'sync', 'Aktuelle Ordner synchronisieren')),
    h('span', { class: 'tb-sep' }),
    group('Wählen', selItems, tb('selAll', 'selAll', 'Alles markieren (Strg+A)'), tb('selNone', 'selNone', 'Markierung aufheben')),
    h('span', { class: 'grow' }),
    tb('find', 'search', 'Dateien suchen (Strg+F)'),
    group('Ansicht', viewItems));

  const panes = h('div', { class: 'fm-panes' }, L.el, R.el);
  const stageInput = h('input', { type: 'file', multiple: true, class: 'hidden' });
  stageInput.addEventListener('change', async () => { if (L.fs.kind === 'stage') L.fs.addFiles([...stageInput.files]); stageInput.value = ''; await L.go(L.path).catch(handleError); });
  const page = h('div', { class: 'page fill' }, pageHead('files', 'Dateitransfer'), h('div', { class: 'fm' }, toolbar, panes), stageInput);
  main.append(page);

  if (local.kind === 'stage') {
    L.hint.classList.remove('hidden');
    L.hint.append(icon('info'), h('span', {},
      'Dieser Browser gibt Webseiten keinen direkten Zugriff auf lokale Ordner (z. B. Firefox, Safari oder Brave ohne Freigabe). ',
      'Dateien hier ablegen oder hinzufügen; Downloads landen im Download-Ordner. Alle Funktionen bleiben nutzbar.'));
  }

  function pickStage(dirs) {
    stageInput.toggleAttribute('webkitdirectory', dirs);
    stageInput.click();
  }

  // ---------------------------------------------------------------- Befehle
  function can(c) {
    const p = fm.active, o = fm.other(p), sel = p.selected(), fs = p.fs;
    const plain = sel.filter((e) => !e.kind);
    switch (c) {
      case 'mkdir': return p.inFolder() && fs.kind !== 'stage';
      case 'rename': return plain.length === 1 && p.inFolder() && fs.kind !== 'stage';
      case 'edit': return plain.length === 1 && !plain[0].dir && fs.kind !== 'stage' && plain[0].size <= EDIT_LIMIT;
      case 'delete': return sel.length > 0 && sel.every((e) => !e.kind || e.kind === 'localroot') && (p.inFolder() || fs.kind !== 'remote');
      case 'props': return plain.length > 0 && fs.kind === 'remote';
      case 'find': return p.inFolder() || (fs.kind === 'stage');
      case 'copy': return plain.length > 0 && (o.inFolder() || o.fs.kind === 'stage');
      case 'move': return plain.length > 0 && o.inFolder() && fs.kind !== 'stage' && o.fs.kind !== 'stage';
      case 'sync': return p.inFolder() && o.inFolder() && fs.kind !== 'stage' && o.fs.kind !== 'stage';
      default: return true;
    }
  }
  function updateTools() {
    if (!fm.active) return;
    const map = { mkdir: 'mkdir', rename: 'rename', delete: 'delete', props: 'props', copy: 'copy', move: 'move', replicate: 'sync', merge: 'sync', find: 'find' };
    for (const [id, c] of Object.entries(map)) tools[id].disabled = !can(c);
    tools.up.disabled = !fm.active.path && !fm.active.search;
    tools.copy.title = 'Kopieren (F5): ' + (fm.active === L ? 'Lokal → Remote' : 'Remote → Lokal');
    tools.move.title = 'Verschieben (F6): ' + (fm.active === L ? 'Lokal → Remote' : 'Remote → Lokal');
  }
  function contextItems() {
    const it = [];
    if (can('copy')) it.push({ label: fm.active === L ? 'Nach Remote kopieren' : 'Nach Lokal kopieren', icon: 'copy', key: 'F5', run: () => run('copy') });
    if (can('move')) it.push({ label: 'Verschieben', icon: 'move', key: 'F6', run: () => run('move') });
    if (it.length) it.push('-');
    if (can('edit')) it.push({ label: 'Bearbeiten', icon: 'edit', key: 'F4', run: () => run('edit') });
    if (can('rename')) it.push({ label: 'Umbenennen …', icon: 'rename', key: 'F2', run: () => run('rename') });
    if (can('delete')) it.push({ label: fm.active.fs.canTrash ? 'In Papierkorb verschieben' : (fm.active.fs.kind === 'stage' ? 'Aus Ablage entfernen' : 'Löschen'), icon: fm.active.fs.canTrash ? 'trash' : 'delete', key: 'Entf', run: () => run('delete') });
    if (can('delete') && fm.active.fs.canTrash) it.push({ label: 'Endgültig löschen', icon: 'delete', key: 'Umschalt+Entf', run: () => run('deleteNow') });
    if (fm.active.inFolder() && can('mkdir')) it.push('-', { label: 'Neuer Ordner …', icon: 'folderPlus', key: 'F7', run: () => run('mkdir') });
    if (can('props')) it.push('-', { label: 'Eigenschaften', icon: 'props', key: 'Alt+Eingabe', run: () => run('props') });
    return it.length ? it : [{ label: 'Keine Aktion verfügbar', disabled: () => true, run() {} }];
  }

  async function run(c) {
    const p = fm.active;
    try {
      switch (c) {
        case 'drives': return await p.go('');
        case 'up': return await p.up();
        case 'goto': {
          if (p.fs.kind !== 'remote') return;
          const v = await ask('Gehe zu Ordner', { text: 'Springe vom aktuellen Ordner nach:', input: p.path, ok: 'Öffnen' });
          if (v) await p.goTyped(v.trim());
          return;
        }
        case 'mkdir': {
          if (!can('mkdir')) return;
          const n = await ask('Neuer Ordner', { text: 'Ordner erstellen:', input: 'Neuer Ordner', ok: 'Erstellen' });
          if (!n) return;
          if (!(await p.fs.mkdir(p.path, n.trim()))) throw new Error('„' + n + '“ existiert bereits');
          return await p.go(p.path, { select: p.fs.join(p.path, n.trim()) });
        }
        case 'rename': {
          if (!can('rename')) return;
          const e = p.selected()[0];
          const n = await ask('Umbenennen', { text: 'Neuen Namen eingeben:', input: e.name, ok: 'Umbenennen' });
          if (!n || n === e.name) return;
          await p.fs.rename(e, n.trim());
          return await p.go(p.path, { select: p.fs.join(p.path, n.trim()) });
        }
        case 'delete': case 'deleteNow': return await del(p, c === 'delete' && p.fs.canTrash);
        case 'edit': if (can('edit')) await edit(p, p.selected()[0]); return;
        case 'props': if (can('props')) await props(p, p.selected()); return;
        case 'find': {
          if (!can('find')) return;
          const base = p.search ? p.search.base : p.path;
          const q = await ask('Dateien suchen', { text: 'Suche in „' + (p.fs.display ? p.fs.display(base) : base) + '“ und allen Unterordnern. Teil des Namens oder Muster wie *.pdf:', input: '', ok: 'Suchen' });
          if (q && q.trim()) await p.runSearch(q.trim(), base);
          return;
        }
        case 'copy': case 'move': {
          if (!can(c)) return;
          return await copyFrom(p.fs, p.selected(), fm.other(p), c === 'move', p);
        }
        case 'replicate': case 'merge': if (can('sync')) await sync(c, p, fm.other(p)); return;
        case 'selAll': p.real().forEach((e) => !e.kind && p.sel.add(e.path)); break;
        case 'selNone': p.sel.clear(); break;
        case 'selInvert': p.real().forEach((e) => { if (e.kind || e.dir) return; if (p.sel.has(e.path)) p.sel.delete(e.path); else p.sel.add(e.path); }); break;
        case 'selPattern': case 'deselPattern': {
          const add = c === 'selPattern';
          let v = await ask(add ? 'Dateien auswählen' : 'Auswahl aufheben', { text: (add ? 'Wählen Sie Dateien aus' : 'Wählen Sie Dateien ab') + ' (führender „\\“ = inklusive Verzeichnisse):', input: '*.*', ok: 'OK' });
          if (!v) return;
          v = v.trim();
          const dirs = v.startsWith('\\');
          const re = globRe((dirs ? v.slice(1) : v).replace(/^\*\.\*$/, '*'));
          for (const e of p.real()) {
            if (e.kind || (e.dir && !dirs) || !re.test(e.name.toLowerCase())) continue;
            if (add) p.sel.add(e.path); else p.sel.delete(e.path);
          }
          break;
        }
        default: return;
      }
      p.render(); updateTools();
    } catch (e) { if (e.name !== 'AbortError') handleError(e); }
  }

  async function del(p, trash) {
    const sel = p.selected();
    if (!sel.length) return;
    const names = sel.slice(0, 5).map((e) => '„' + e.name + '“' + (e.dir && !e.kind ? ' (Ordner mit Inhalt)' : ''));
    if (sel.length > 5) names.push('… und ' + (sel.length - 5) + ' weitere');
    if (p.fs.kind === 'stage' || sel.every((e) => e.kind === 'localroot')) {
      for (const e of sel) await p.fs.remove(e);
      return p.go(p.path);
    }
    const ok = await confirmDialog(trash ? 'In Papierkorb verschieben' : 'Löschen',
      [(trash ? 'Sollen diese ' : 'Sind Sie sicher, dass Sie diese ') + sel.length + (sel.length === 1 ? ' Element ' : ' Elemente ') + (trash ? 'in den Papierkorb verschoben werden?' : 'endgültig löschen wollen?'), ...names],
      trash ? 'In Papierkorb' : 'Löschen', { danger: !trash, note: trash ? 'Ist auf dem Laufwerk kein Papierkorb aktiv, schlägt das Verschieben fehl – dann „Löschen“ verwenden.' : (p.fs.fsa ? 'Lokal gelöschte Dateien landen nicht im Papierkorb.' : 'Das lässt sich nicht rückgängig machen.') });
    if (!ok) return;
    let failed = 0;
    for (const e of sel) {
      try { await p.fs.remove(e, { trash, recursive: true }); } catch (err) { failed++; toast('„' + e.name + '“: ' + err.message, true); }
    }
    await p.go(p.path);
    if (!failed) toast(sel.length + (sel.length === 1 ? ' Element ' : ' Elemente ') + (trash ? 'in den Papierkorb verschoben' : 'gelöscht'));
  }

  async function copyFrom(srcFs, entries, dstPane, move, srcPane = null) {
    entries = entries.filter((e) => !e.kind);
    if (!entries.length) return;
    // Ziel ohne lokalen Ordnerzugriff: über den Browser herunterladen (Ordner als ZIP)
    if (dstPane.fs.kind === 'stage') {
      for (const e of entries) {
        const a = h('a', { href: srcFs.downloadUrl(e), download: '' });
        document.body.append(a); a.click(); a.remove();
        await new Promise((r) => setTimeout(r, 400));
      }
      toast(entries.length + ' Download(s) gestartet' + (entries.some((e) => e.dir) ? ' – Ordner kommen als ZIP' : ''));
      return;
    }
    if (!dstPane.inFolder()) throw new Error('Bitte auf der Zielseite zuerst einen Ordner öffnen');
    const files = entries.filter((e) => !e.dir), dirs = entries.filter((e) => e.dir);
    const desc = [files.length ? files.length + ' Datei(en), ' + fmtBytes(files.reduce((s, e) => s + e.size, 0)) : '', dirs.length ? dirs.length + ' Ordner mit Inhalt' : ''].filter(Boolean).join(' und ');
    const dir = !srcPane ? 'Explorer >>> ' + (dstPane === R ? 'Remote' : 'Lokal') : srcPane === L ? 'Lokal >>> Remote' : 'Remote >>> Lokal';
    const ok = await confirmDialog(move ? 'Verschieben' : 'Kopieren',
      ['Sollen die markierten Dateien und Ordner (' + entries.length + ' Einträge: ' + desc + ') ' + (move ? 'verschoben' : 'kopiert') + ' werden?', 'Ziel: ' + dstPane.displayPath()],
      move ? 'Verschieben' : 'Kopieren');
    if (!ok) return;
    const tr = new Transfer(dir);
    const tasks = await planCopy(srcFs, entries, dstPane.fs, dstPane.path);
    await tr.run(tasks, { move: move ? { fs: srcFs, dirs } : null });
    const s = tr.summary(move ? 'verschoben' : 'übertragen');
    toast(s.msg, s.err);
    await dstPane.go(dstPane.path, { keepSel: true }).catch(() => {});
    if (srcPane && move) await srcPane.go(srcPane.path).catch(() => {});
  }

  async function sync(mode, a, b) {
    toast('Dateiliste für den Abgleich wird vorbereitet …');
    const { tasks, summary: s } = await planSync(mode, a.fs, a.path, b.fs, b.path);
    const n = (c, bytes) => fmtNum(c) + ' Dateien (' + fmtBytes(bytes) + ')';
    const arrow = a === L ? ['>>>', '<<<'] : ['<<<', '>>>'];
    const lines = mode === 'replicate'
      ? ['Quelle: ' + a.displayPath(), 'Ziel: ' + b.displayPath(), 'Aktuell: ' + n(s.same, s.sameBytes), 'Kopieren: ' + n(s.copyTo, s.copyToBytes), 'Aktualisieren: ' + n(s.syncTo, s.syncToBytes), 'Löschen am Ziel: ' + fmtNum(s.del) + ' Einträge']
      : ['Aktuell: ' + n(s.same, s.sameBytes), 'Kopieren ' + arrow[0] + ' ' + n(s.copyTo, s.copyToBytes), 'Kopieren ' + arrow[1] + ' ' + n(s.copyFrom, s.copyFromBytes),
        'Synchronisieren ' + arrow[0] + ' ' + n(s.syncTo, s.syncToBytes), 'Synchronisieren ' + arrow[1] + ' ' + n(s.syncFrom, s.syncFromBytes),
        ...(s.conflicts.length ? ['Übersprungen (Ordner und Datei gleichen Namens): ' + s.conflicts.slice(0, 3).join(', ') + (s.conflicts.length > 3 ? ' …' : '')] : [])];
    if (!tasks.length) { toast(mode === 'replicate' ? 'Alle Dateien sind aktuell.' : 'Die Ordner sind bereits abgeglichen.'); return; }
    const ok = await confirmDialog(mode === 'replicate' ? 'Replizieren' : 'Aktuelle Ordner synchronisieren', lines, 'Starten', {
      danger: mode === 'replicate' && s.del > 0,
      note: mode === 'replicate' ? 'Was im Ziel, aber nicht in der Quelle existiert, wird gelöscht.' : 'Nur auf einer Seite vorhandene Dateien werden kopiert, bei Unterschieden gewinnt die neuere Datei.',
    });
    if (!ok) return;
    const tr = new Transfer(mode === 'replicate' ? (a === L ? 'Lokal >>sync>> Remote' : 'Remote >>sync>> Lokal') : 'Lokal <<>> Remote');
    await tr.run(tasks);
    const r = tr.summary('übertragen');
    toast(tr.cancelled ? r.msg : (mode === 'replicate' ? 'Replikation abgeschlossen. ' : 'Synchronisation abgeschlossen. ') + r.msg, r.err);
    await Promise.all([a.go(a.path, { keepSel: true }), b.go(b.path, { keepSel: true })]).catch(() => {});
  }

  // Bearbeiten: Textdateien bis 2 MB direkt im Browser
  async function edit(p, e) {
    const bytes = await p.fs.readText(e.path, EDIT_LIMIT + 1);
    if (bytes.length > EDIT_LIMIT) throw new Error('Datei ist zu groß zum Bearbeiten (höchstens 2 MB)');
    if (bytes.includes(0)) throw new Error('„' + e.name + '“ ist keine Textdatei');
    let text;
    try { text = new TextDecoder('utf-8', { fatal: true }).decode(bytes); } catch (_) { text = new TextDecoder('windows-1252').decode(bytes); }
    const crlf = text.includes('\r\n');
    const ta = h('textarea', { class: 'ed-text', spellcheck: 'false', wrap: 'off' });
    ta.value = crlf ? text.replace(/\r\n/g, '\n') : text;
    const pos = h('span', { class: 'muted' });
    const upd = () => { const v = ta.value.slice(0, ta.selectionStart); pos.textContent = 'Zeile ' + (v.split('\n').length) + ', Spalte ' + (v.length - v.lastIndexOf('\n')) + ' · ' + (crlf ? 'CRLF' : 'LF') + ' · UTF-8'; };
    ta.addEventListener('keyup', upd); ta.addEventListener('click', upd);
    ta.addEventListener('keydown', (ev) => {
      if (ev.key === 'Tab') { ev.preventDefault(); ta.setRangeText('\t', ta.selectionStart, ta.selectionEnd, 'end'); }
      if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === 's') { ev.preventDefault(); save(); }
    });
    const saveBtn = h('button', { class: 'primary', onclick: () => save() }, icon('save'), 'Speichern');
    const d = h('dialog', { class: 'editor' },
      h('div', { class: 'ed-h' }, icon('edit'), h('b', {}, e.name), h('span', { class: 'muted ed-p' }, p.fs.display ? p.fs.display(p.fs.parentOf(e.path)) : p.fs.parentOf(e.path))),
      ta,
      h('div', { class: 'ed-f' }, pos, h('span', { class: 'grow' }), h('button', { onclick: () => close() }, 'Schließen'), saveBtn));
    const orig = ta.value;
    async function save() {
      saveBtn.disabled = true;
      try {
        const out = crlf ? ta.value.replace(/\n/g, '\r\n') : ta.value;
        await p.fs.write(p.fs.parentOf(e.path), e.name, new Blob([out]), { overwrite: true, mtime: Date.now() });
        toast('„' + e.name + '“ gespeichert');
        d.dataset.saved = ta.value;
        await p.go(p.path, { keepSel: true });
      } catch (err) { handleError(err); } finally { saveBtn.disabled = false; }
    }
    async function close() {
      const last = d.dataset.saved !== undefined ? d.dataset.saved : orig;
      if (ta.value !== last && !(await confirmDialog('Änderungen verwerfen?', ['Die Änderungen an „' + e.name + '“ wurden nicht gespeichert.'], 'Verwerfen', { danger: true }))) return;
      d.close(); d.remove(); p.list.focus();
    }
    d.addEventListener('cancel', (ev) => { ev.preventDefault(); close(); });
    document.body.append(d);
    d.showModal();
    ta.focus(); ta.setSelectionRange(0, 0); upd();
  }

  // Eigenschaften und Attribute (Windows: Schreibgeschützt/Versteckt/System/Archiv, Unix: Rechte)
  async function props(p, sel) {
    sel = sel.filter((e) => !e.kind);
    const st = await p.fs.stat(sel[0].path);
    const e = st.entry;
    const unix = !!e.mode;
    const kv = (k, v) => [h('span', { class: 'muted' }, k), h('span', { class: 'pv' }, v || '–')];
    const many = sel.length > 1;
    const rows = many
      ? [...kv('Auswahl', sel.length + ' Elemente'), ...kv('Größe', fmtBytes(sel.reduce((s, x) => s + (x.dir ? 0 : x.size), 0)) + (sel.some((x) => x.dir) ? ' (ohne Ordnerinhalte)' : '')), ...kv('Ort', p.displayPath())]
      : [...kv('Name', e.name), ...kv('Typ', e.dir ? 'Ordner' : (extOf(e.name) ? extOf(e.name).toUpperCase() + '-Datei' : 'Datei')), ...kv('Ort', p.fs.parentOf(e.path)),
        ...(e.dir ? [] : kv('Größe', fmtBytes(e.size) + ' (' + fmtNum(e.size) + ' Bytes)')),
        ...(st.created ? kv('Erstellt', fmtDate(st.created)) : []), ...kv('Geändert', fmtDate(e.mtime)), ...(st.accessed ? kv('Letzter Zugriff', fmtDate(st.accessed)) : []),
        ...(unix ? [...kv('Besitzer', e.owner), ...kv('Gruppe', e.group)] : [])];
    const changed = {};
    let attrBox;
    if (!unix) {
      const cb = (key, label) => {
        const vals = sel.map((x) => !!x[key]);
        const c = h('input', { type: 'checkbox' });
        c.checked = vals.every(Boolean);
        c.indeterminate = !c.checked && vals.some(Boolean);
        c.addEventListener('change', () => { changed[key] = c.checked; });
        return h('label', { class: 'chk' }, c, label);
      };
      attrBox = h('div', { class: 'attr-grid' }, cb('readonly', 'Schreibgeschützt'), cb('hidden', 'Versteckt'), cb('system', 'System'), cb('archive', 'Archivierbar'));
    } else {
      const grid = h('div', { class: 'perm-grid' }, h('span'), h('span', { class: 'muted' }, 'Lesen'), h('span', { class: 'muted' }, 'Schreiben'), h('span', { class: 'muted' }, 'Ausführen'));
      const bits = e.mode.split('');
      ['Besitzer', 'Gruppe', 'Andere'].forEach((who, r) => {
        grid.append(h('span', {}, who));
        for (let c = 0; c < 3; c++) {
          const box = h('input', { type: 'checkbox' });
          box.checked = bits[r * 3 + c] !== '-';
          box.addEventListener('change', () => { bits[r * 3 + c] = box.checked ? 'rwx'[c] : '-'; changed.mode = bits.join(''); });
          grid.append(h('span', { class: 'pc' }, box));
        }
      });
      attrBox = grid;
    }
    const rec = h('input', { type: 'checkbox' });
    const anyDir = sel.some((x) => x.dir);
    return new Promise((resolve) => {
      const d = h('dialog', { class: 'props' },
        h('div', { class: 'pr-h' }, icon(many ? 'files' : e.dir ? 'folder' : 'file', 'pr-ico'), h('h3', {}, many ? sel.length + ' Elemente' : e.name)),
        h('div', { class: 'pr-grid' }, ...rows),
        h('h4', {}, unix ? 'Berechtigungen' : 'Attribute'), attrBox,
        anyDir ? h('label', { class: 'chk sub' }, rec, 'In allen Unterordnern setzen') : null,
        h('div', { class: 'bar' }, h('button', { onclick: () => done(false) }, 'Abbrechen'), h('button', { class: 'primary', onclick: () => done(true) }, 'Übernehmen')));
      async function done(apply) {
        if (apply && Object.keys(changed).length) {
          try {
            for (const x of sel) await p.fs.setAttrs({ path: x.path, recursive: x.dir && rec.checked, ...changed });
            toast('Eigenschaften übernommen');
            await p.go(p.path, { keepSel: true });
          } catch (err) { handleError(err); return; }
        }
        d.close(); d.remove(); p.list.focus(); resolve();
      }
      d.addEventListener('cancel', (ev) => { ev.preventDefault(); done(false); });
      document.body.append(d);
      d.showModal();
    });
  }

  // Oxygen-Helfer (statt ActiveX): mit Kopplung zeigt die linke Seite alle Laufwerke dieses PCs wie bei RA
  let helperOn = false;
  async function useHelper(st) {
    helperOn = true;
    L.banner.classList.add('hidden');
    reportClient(st);
    await L.setFs(helperFS(st)).catch(handleError);
    updateTools();
  }
  function helperBanner(st) {
    if (helperOn) return;
    const b = L.banner;
    b.classList.remove('hidden');
    if (st.present) {
      const go = h('button', { class: 'primary' }, 'Diesen PC verbinden');
      go.addEventListener('click', async () => {
        go.disabled = true;
        b.replaceChildren(icon('computer'), h('span', {}, 'Bitte an diesem PC im Fenster „remotelyOxygen-Helfer“ bestätigen …'));
        try { await useHelper(await pairHelper()); toast('Alle Laufwerke dieses PCs sind verbunden'); }
        catch (e) { toast(e.message, true); helperBanner(st); }
      });
      b.replaceChildren(icon('computer'), h('span', {}, h('b', {}, 'Oxygen-Helfer gefunden. '), 'Verbinden Sie diesen PC, um wie bei RemotelyAnywhere auf alle Laufwerke zuzugreifen, auch C:\\.'), go);
    } else {
      const again = h('button', {}, 'Erneut prüfen');
      again.addEventListener('click', async () => { again.disabled = true; const s2 = await helperStatus(1500); if (s2.paired) useHelper(s2); else helperBanner(s2); });
      b.replaceChildren(icon('computer'), h('span', {}, h('b', {}, 'Alle Laufwerke dieses PCs: '), 'Oxygen-Helfer auf diesem PC starten. ',
        me.features.legacy ? 'Er liegt dem Setup und den Releases bei.' : h('a', { href: '/api/helper/download', download: 'oxygen-helper.exe' }, 'Helfer herunterladen')), again);
    }
  }

  // Start: links Helfer oder zuletzt freigegebener Ordner, rechts Laufwerksliste
  fm.activate(R);
  (async () => {
    await R.go('').catch(handleError);
    const st = await helperStatus();
    if (st.paired) { await useHelper(st); return; }
    helperBanner(st);
    if (local.fsa) {
      const roots = await local.loadRoots();
      if (roots.length) {
        const perm = await roots[0].handle.queryPermission({ mode: 'readwrite' }).catch(() => 'denied');
        if (perm === 'granted') { await L.go(roots[0].id).catch(() => L.go('')); return; }
      }
    }
    await L.go('').catch(handleError);
  })();
  setTimeout(() => R.list.focus(), 0);
  return () => closeMenu();
}

export { baseOf };
