// Bausteine für alle Verwaltungsseiten (siehe docs/GESTALTUNG.md): Seitenkopf, Werkzeugleiste, Tabelle mit
// Sortierung/Filter/Anzahl/Leerzustand, Formular, Schlüssel-Wert-Liste, Reiter, Bestätigungsdialog.
// Daten kommen nur über textContent ins DOM.
import { h, api, toast, fmtNum, card } from './util.js';
import { icon } from './icons.js';
import { handleError } from './app.js';

// ------------------------------------------------------------------ Seite

export function page(main, title, { sub = '', actions = [] } = {}) {
  const head = h('header', { class: 'ph' },
    h('div', { class: 'ph-t' }, h('h1', {}, title), sub ? h('p', { class: 'ph-s' }, sub) : null),
    actions.length ? h('div', { class: 'ph-a' }, ...actions) : null);
  const body = h('div', { class: 'page' }, head);
  main.append(body);
  return body;
}

export function tool(iconName, label, onclick, { primary = false, danger = false, title = '' } = {}) {
  const b = h('button', { class: primary ? 'primary' : danger ? 'danger' : '', title: title || label, onclick }, icon(iconName), label);
  return b;
}

// Zustandsabzeichen: läuft (grün), gestoppt (grau), Fehler (rot), Warnung (gelb)
const STATE = {
  running: ['ok', 'Wird ausgeführt'], stopped: ['off', 'Beendet'], starting: ['warn', 'Wird gestartet'], stopping: ['warn', 'Wird beendet'],
  paused: ['warn', 'Angehalten'], failed: ['err', 'Fehler'], exited: ['off', 'Abgeschlossen'],
  auto: ['', 'Automatisch'], manual: ['', 'Manuell'], disabled: ['off', 'Deaktiviert'], boot: ['', 'Start'], system: ['', 'System'], static: ['', 'Statisch'],
  critical: ['err', 'Kritisch'], error: ['err', 'Fehler'], warning: ['warn', 'Warnung'], info: ['', 'Information'],
  Ready: ['ok', 'Bereit'], Running: ['ok', 'Wird ausgeführt'], Disabled: ['off', 'Deaktiviert'], Queued: ['warn', 'In Warteschlange'],
};
export function stateTag(s) {
  const [cls, label] = STATE[s] || ['', s || '–'];
  return h('span', { class: 'st ' + cls }, h('i'), label);
}

// ------------------------------------------------------------------ Tabelle

// table({ columns: [{key, label, num, width, render, sort}], rows, filterKeys, empty, onOpen, actions(row) })
// Liefert { el, set(rows), selected() }. Sortierung per Klick auf den Kopf, Filterfeld, Anzahlzeile.
export function table({ columns, empty = 'Keine Einträge', filter = true, onOpen = null, select = false, initialSort = null, toolbar = [], key = (r) => JSON.stringify(r), limit = 2000 }) {
  let rows = [], sortKey = initialSort ? initialSort[0] : null, dir = initialSort ? initialSort[1] : 1, q = '', sel = null;
  const tb = h('tbody');
  const count = h('span', { class: 'tc-n' });
  const fin = filter ? h('input', { type: 'search', class: 'tc-f', placeholder: 'Filtern …', 'aria-label': 'Filtern' }) : null;
  const ths = columns.map((c) => {
    const th = h('th', { class: (c.num ? 'num ' : '') + (c.sort === false ? '' : 'sortable') }, h('span', {}, c.label), h('span', { class: 'sort-i' }));
    if (c.sort !== false) th.addEventListener('click', () => { if (sortKey === c.key) dir *= -1; else { sortKey = c.key; dir = 1; } draw(); });
    return th;
  });
  const cols = h('colgroup', {}, ...columns.map((c) => h('col', { class: c.width ? 'w-' + c.width : '' })));
  const el = h('div', { class: 'tc' },
    h('div', { class: 'tc-bar' }, fin, ...toolbar, h('span', { class: 'grow' }), count),
    h('div', { class: 'tc-s' }, h('table', { class: 'grid' }, cols, h('thead', {}, h('tr', {}, ...ths)), tb)));
  if (fin) fin.addEventListener('input', () => { q = fin.value.toLowerCase(); draw(); });
  const val = (r, c) => (c.value ? c.value(r) : r[c.key]);
  function draw() {
    let list = rows;
    if (q) list = list.filter((r) => columns.some((c) => String(val(r, c) ?? '').toLowerCase().includes(q)));
    if (sortKey) {
      const c = columns.find((x) => x.key === sortKey);
      list = [...list].sort((a, b) => {
        const x = val(a, c), y = val(b, c);
        if (typeof x === 'number' && typeof y === 'number') return (x - y) * dir;
        return String(x ?? '').localeCompare(String(y ?? ''), 'de', { numeric: true, sensitivity: 'base' }) * dir;
      });
    }
    ths.forEach((th, i) => {
      const on = columns[i].key === sortKey;
      th.classList.toggle('on', on);
      th.querySelector('.sort-i').replaceChildren(on ? icon(dir > 0 ? 'up' : 'down') : '');
    });
    const total = list.length;
    if (list.length > limit) list = list.slice(0, limit);
    tb.replaceChildren(...list.map((r) => {
      const tr = h('tr', {}, ...columns.map((c) => {
        const v = c.render ? c.render(r) : val(r, c);
        return h('td', { class: (c.num ? 'num' : '') + (c.cls ? ' ' + c.cls : ''), title: typeof v === 'string' && v.length > 40 ? v : null }, v ?? '');
      }));
      if (select || onOpen) {
        tr.tabIndex = 0;
        tr.addEventListener('click', () => { sel = r; for (const x of tb.children) x.classList.remove('sel'); tr.classList.add('sel'); el.dispatchEvent(new CustomEvent('select', { detail: r })); });
        if (onOpen) tr.addEventListener('dblclick', () => onOpen(r));
        tr.addEventListener('keydown', (e) => { if (e.key === 'Enter' && onOpen) onOpen(r); });
        if (sel && key(r) === key(sel)) { tr.classList.add('sel'); sel = r; }
      }
      return tr;
    }));
    if (!list.length) tb.append(h('tr', { class: 'empty' }, h('td', { colspan: String(columns.length) }, rows.length ? 'Keine Treffer für „' + fin.value + '“' : empty)));
    count.textContent = (total === rows.length ? fmtNum(rows.length) : fmtNum(total) + ' von ' + fmtNum(rows.length)) + (rows.length === 1 ? ' Eintrag' : ' Einträge') + (total > limit ? ' (die ersten ' + fmtNum(limit) + ' angezeigt)' : '');
  }
  draw();
  return {
    el,
    set(r) { const k = sel && key(sel); rows = r || []; sel = k ? rows.find((x) => key(x) === k) || null : null; draw(); },
    selected: () => sel,
    loading() { tb.replaceChildren(h('tr', { class: 'empty' }, h('td', { colspan: String(columns.length) }, 'Wird geladen …'))); },
    error(msg) { tb.replaceChildren(h('tr', { class: 'empty err' }, h('td', { colspan: String(columns.length) }, msg))); count.textContent = ''; },
  };
}

// Lädt Daten in eine Tabelle; 501 (auf diesem System nicht verfügbar) wird als Hinweis gezeigt.
export async function fill(t, url, map = (x) => x) {
  t.loading();
  try {
    t.set(map(await api(url)));
  } catch (e) {
    if (e.name === 'AuthError' || e.constructor.name === 'AuthError') return handleError(e);
    t.error(e.message);
  }
}

// ------------------------------------------------------------------ Schlüssel/Wert, Formular, Reiter

export function kv(rows) {
  return h('dl', { class: 'kvl' }, ...rows.flatMap(([k, v]) => [h('dt', {}, k), h('dd', {}, v ?? '–')]));
}

// form([[label, control, hint?], …]) – Beschriftung links, Feld rechts, Hinweis darunter
export function form(rows) {
  return h('div', { class: 'fg' }, ...rows.flatMap(([label, ctl, hint]) => {
    const id = ctl.id || 'f' + Math.random().toString(36).slice(2, 8);
    ctl.id = id;
    return [h('label', { for: id }, label), h('div', { class: 'fg-c' }, ctl, hint ? h('p', { class: 'hint' }, hint) : null)];
  }));
}

export function input(value = '', attrs = {}) { const i = h('input', attrs); i.value = value ?? ''; return i; }
export function check(on, label) { const c = h('input', { type: 'checkbox' }); c.checked = !!on; return { box: c, el: h('label', { class: 'chk' }, c, label) }; }
export function select(options, value) {
  const s = h('select', {}, ...options.map(([v, l]) => h('option', { value: v }, l)));
  s.value = value ?? options[0][0];
  return s;
}

export function tabs(items, onChange) {
  const bar = h('div', { class: 'tabs', role: 'tablist' });
  const btns = items.map(([id, label]) => {
    const b = h('button', { role: 'tab', class: 'tab', 'aria-selected': 'false' }, label);
    b.addEventListener('click', () => set(id));
    bar.append(b);
    return [id, b];
  });
  function set(id) { for (const [k, b] of btns) b.setAttribute('aria-selected', String(k === id)); onChange(id); }
  return { el: bar, set };
}

// Bestätigung mit Folgenbeschreibung; danger färbt den Knopf rot.
export function confirm(title, lines, okLabel, { danger = false } = {}) {
  return new Promise((resolve) => {
    const d = h('dialog', {}, h('h3', {}, title), ...[].concat(lines).map((l) => h('p', {}, l)),
      h('div', { class: 'bar' }, h('button', { onclick: () => done(false) }, 'Abbrechen'),
        h('button', { class: danger ? 'danger solid' : 'primary', onclick: () => done(true) }, okLabel)));
    function done(v) { d.close(); d.remove(); resolve(v); }
    d.addEventListener('cancel', () => done(false));
    document.body.append(d);
    d.showModal();
  });
}

// Dialog mit Formular; liefert die Werte der Felder oder null.
export function dialogForm(title, rows, okLabel = 'Übernehmen', { text = '', wide = false } = {}) {
  return new Promise((resolve) => {
    const d = h('dialog', { class: wide ? 'wide' : '' }, h('h3', {}, title), text ? h('p', { class: 'muted' }, text) : null, form(rows),
      h('div', { class: 'bar' }, h('button', { onclick: () => done(false) }, 'Abbrechen'), h('button', { class: 'primary', onclick: () => done(true) }, okLabel)));
    function done(v) { d.close(); d.remove(); resolve(v ? rows.map((r) => (r[1].type === 'checkbox' ? r[1].checked : r[1].value)) : null); }
    d.addEventListener('cancel', () => done(false));
    d.addEventListener('keydown', (e) => { if (e.key === 'Enter' && e.target.tagName === 'INPUT') { e.preventDefault(); done(true); } });
    document.body.append(d);
    d.showModal();
    const first = d.querySelector('input, select, textarea');
    if (first) first.focus();
  });
}

// POST mit Meldung; gibt true bei Erfolg zurück.
export async function post(url, json, okMsg) {
  try {
    const r = await api(url, { method: 'POST', json });
    if (okMsg) toast(okMsg);
    return r || true;
  } catch (e) {
    handleError(e);
    return false;
  }
}

// Abschnitt (einklappbare Karte wie bei RA)
export function section(id, title, tools = []) {
  return card(id, title, { tools });
}

// Hinweiszeile (Info/Warnung) ohne Seitenstreifen
export function note(text, kind = 'info') {
  return h('p', { class: 'note ' + kind }, icon(kind === 'warn' ? 'warn' : 'info'), h('span', {}, text));
}
