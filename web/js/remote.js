import { h, wsUrl, toast, state, api, AuthError } from './util.js';
import { handleError, refreshMe } from './app.js';
import { icon } from './icons.js';
import { chatPanel, watchUnread } from './chat.js';
import * as credential from './credential.js';
import { tileScreen } from './tiles.js';
import { helperStatus, reportClient } from './fm/helper.js';

// Bildqualität: JPEG-Qualität und Anteil der angezeigten Größe, die übertragen wird
const QUALITY = { hoch: [80, 1], mittel: [60, 1], niedrig: [50, 0.75], minimal: [40, 0.5] };
const SCALE = {
  fit: ['fit', 'Einpassen', 'Ganzer Bildschirm sichtbar, Seitenverhältnis bleibt'],
  stretch: ['stretch', 'Strecken', 'Füllt den ganzen Bereich, auch bei anderem Seitenverhältnis'],
  native: ['native', 'Originalgröße (1:1)', 'Ein Bildpunkt pro Bildpunkt, mit Bildlaufleisten'],
  auto: ['resolution', 'Auflösung anpassen', 'Der Rechner wechselt auf die Auflösung, die am besten in dieses Fenster passt. Nach der Fernsteuerung gilt wieder die Windows-Einstellung.'],
};
const STORE = 'oxygen.remote';
const DEFAULTS = { fps: 30, quality: 'hoch', scale: 'fit', fsScale: 'stretch', lens: 0, autoClose: true, capture: 'auto', transfer: 'tiles' };

function loadCfg() {
  try {
    const c = Object.assign({}, DEFAULTS, JSON.parse(localStorage.getItem(STORE) || '{}'));
    if (typeof c.fit === 'boolean') { c.scale = c.fit ? 'fit' : 'native'; delete c.fit; } // ältere Einstellung übernehmen
    if (!SCALE[c.scale]) c.scale = 'fit';
    if (!SCALE[c.fsScale]) c.fsScale = 'stretch';
    return c;
  } catch (_) { return { ...DEFAULTS }; }
}
function saveCfg(c) { try { localStorage.setItem(STORE, JSON.stringify(c)); } catch (_) { /* egal */ } }

// Symbolleisten-Knopf mit Tooltip (wie die Icon-Leiste der RA-Fernsteuerung)
const tbtn = (name, title, onclick, label) => h('button', { class: 'rbtn', title, 'aria-label': title, onclick }, icon(name), label || null);
const FIT_SLACK = 1.15; // Auflösung anpassen: bis hierhin 1:1 mit schmalem Rand statt unscharf vergrößert (wie fitSlack im Agenten)
const N = 10000; // gemeinsame Koordinaten für Markierungen

export function remoteView(main, me, { monitor = false } = {}) {
  const cfg = loadCfg();
  // Eingabe erlaubt: Admins und eingeladene Gäste mit Bedienrecht (nie bei der Überwachung)
  const admin = (me.role === 'admin' || !!(me.features.guest && me.features.control)) && !monitor;
  const canModes = admin && me.role === 'admin' && !!me.features.modes;
  const canCapture = me.role === 'admin' && typeof me.features.capture === 'string';
  const host = (state.info && state.info.hostname) || location.hostname;
  let screens = me.features.screens || { w: 0, h: 0 };
  // Monitorauswahl: -1 = alle Monitore; sonst Nummer in der Liste des Agenten (Hauptbildschirm zuerst)
  let monitors = [], mon = -1;
  const area = () => (mon >= 0 && monitors[mon] ? monitors[mon] : screens);
  let ws = null, alive = true, wsOk = false, secure = false, why = '', away = false, noDisplay = false;
  let tool = null; // null = Fernsteuerung, 'pen' = Whiteboard, 'laser' = Laserpointer

  // ---------------- Grundgerüst
  const dot = h('span', { class: 'dot', title: 'Verbindung wird aufgebaut' });
  // Mit tiles zeichnet eine Canvas nur die geänderten Bereiche; ältere Agenten (XP) liefern MJPEG in ein Bild.
  const tiles = !!me.features.tiles;
  const img = tiles
    ? tileScreen('Bildschirm von ' + host)
    : h('img', { class: 'screen', alt: 'Bildschirm von ' + host, tabindex: '0', draggable: 'false' });
  const ink = h('canvas', { class: 'ink' }); // sofortige Vorschau eigener Striche, bis der Agent sie im Bild zeigt
  const still = h('canvas', { class: 'still hidden', 'aria-hidden': 'true' }); // letztes Bild während einer Unterbrechung
  const ghost = h('canvas', { class: 'ghost hidden', 'aria-hidden': 'true' }); // Zeiger des Rechners, wenn ihn jemand anders bewegt
  const frame = h('div', { class: 'frame' }, img, still, ink, ghost);
  const stage = h('div', { class: 'stage' }, frame);
  const secureBar = h('div', { class: 'securebar hidden' }, icon('security'),
    h('span'));
  const infoBar = h('div', { class: 'securebar hidden' }, icon('info'), h('span'));
  const nodisp = h('div', { class: 'nodisplay hidden', role: 'status' }, icon('remote'),
    h('b', {}, 'Keine aktive Anzeige'),
    h('span', {}, 'Windows stellt gerade keinen Bildschirm bereit (kein Monitor angeschlossen oder Anzeige aus). Die Verbindung wird automatisch wieder aufgenommen.'));
  stage.append(nodisp);

  // Anmeldeangebot (wie RA): Zeigt Windows eine Kennwortabfrage, mit dem eigenen Konto anmelden
  const offer = h('form', { class: 'offer hidden', 'aria-label': 'Am Rechner anmelden' });
  stage.append(offer);
  let prompt = null;
  let cursor = null; // Mauszeiger des Rechners (Nachricht "cur")
  const shapes = new Map(); // Zeigerformen nach ID
  function hideOffer() {
    const had = offer.contains(document.activeElement);
    offer.classList.add('hidden');
    offer.replaceChildren();
    if (had) img.focus();
  }
  function showOffer(p) {
    prompt = p;
    if (!p || !p.kind || (p.kind === 'password' && !p.ready)) { hideOffer(); return; }
    const later = h('button', { type: 'button', onclick: hideOffer }, p.kind === 'pin' ? 'Schließen' : 'Nicht jetzt');
    if (p.kind === 'pin') {
      offer.replaceChildren(icon('info'), h('p', {}, 'Windows fragt nach der PIN. Für die Anmeldung als ', h('b', {}, me.name), ' unter „Anmeldeoptionen“ das Kennwort wählen.'), later);
      offer.classList.remove('hidden');
      return;
    }
    const field = credential.current() ? null : h('input', { type: 'password', required: true, autocomplete: 'off', placeholder: 'Kennwort', 'aria-label': 'Kennwort von ' + me.name });
    const go = h('button', { type: 'submit', class: 'primary' }, p.uac ? 'Bestätigen' : 'Anmelden');
    offer.onsubmit = async (e) => {
      e.preventDefault();
      go.disabled = true;
      releaseKeys();
      try {
        await api('/api/remote/signin', { method: 'POST', json: { password: field ? field.value : credential.current().password } });
        hideOffer();
      } catch (err) {
        go.disabled = false;
        if (field) { field.value = ''; field.focus(); }
        handleError(err);
      }
    };
    offer.replaceChildren(icon('security'),
      h('p', {}, p.uac ? 'Windows-Abfrage als ' : 'Am Rechner als ', h('b', {}, me.name), p.uac ? ' bestätigen?' : ' anmelden?'), ...(field ? [field] : []), go, later);
    offer.classList.remove('hidden');
  }

  const lensBtn = tbtn('lens', 'Lupe (L)', () => setLens(cfg.lens ? 0 : 2));
  const lensLvl = h('select', { class: 'hidden', title: 'Vergrößerung', onchange: () => setLens(Number(lensLvl.value)) },
    ...[2, 3, 4, 6].map((n) => h('option', { value: n }, n + '×')));
  const cadBtn = tbtn('cad', 'Strg+Alt+Entf senden', () => special('{CAD}'));

  // Menüs
  let openMenu = null;
  const closeMenus = () => { if (openMenu) { openMenu.remove(); openMenu = null; } };
  const menuBtn = (iconName, title, build, label, cls = '') => {
    const wrap = h('span', { class: 'rel' });
    const b = tbtn(iconName, title, (e) => {
      e.stopPropagation();
      const had = openMenu && openMenu.parentNode === wrap;
      closeMenus();
      if (!had) { openMenu = h('div', { class: 'menu' + (cls ? ' ' + cls : ''), onclick: (ev) => ev.stopPropagation() }, ...build()); wrap.append(openMenu); }
    }, label);
    wrap.append(b);
    return wrap;
  };

  // Skalierung: Einpassen, Strecken, 1:1 – getrennt für Fenster und Vollbild gespeichert
  const fullscreen = () => document.fullscreenElement === root;
  const scaleKey = () => (fullscreen() ? 'fsScale' : 'scale');
  const scaleMode = () => (cfg[scaleKey()] === 'auto' && !canModes ? 'fit' : cfg[scaleKey()]);
  const scaleMenu = menuBtn(SCALE[cfg.scale][0], 'Skalierung', () => Object.entries(SCALE).filter(([k]) => k !== 'auto' || canModes).map(([k, [ic, label, hint]]) =>
    h('button', { class: 'mi radio' + (scaleMode() === k ? ' sel' : ''), role: 'menuitemradio', 'aria-checked': String(scaleMode() === k), title: hint,
      onclick: () => { cfg[scaleKey()] = k; saveCfg(cfg); closeMenus(); layout(); } }, icon(ic), label)));
  const scaleBtn = scaleMenu.firstChild;

  const keysMenu = menuBtn('keys', 'Tastenkombinationen', () => [
    ['Strg+Alt+Entf', '{CAD}'], ['Alt+Tab', '%{TAB}'], ['Windows-Taste (Start)', '{WIN}'], ['Windows+R (Ausführen)', '#r'],
    ['Windows+D (Desktop)', '#d'], ['Strg+Esc (Start)', '^{ESC}'], ['Windows+E (Explorer)', '#e'], ['Windows+L (Sperren)', '#l'], ['Strg+Umschalt+Esc (Task-Manager)', '^+{ESC}'], ['Alt+F4', '%{F4}'],
  ].map(([l, k]) => h('button', { class: 'mi', onclick: () => { closeMenus(); special(k); } }, l)));

  const optMenu = menuBtn('options', 'Optionen', () => {
    const q = h('select', { onchange: () => { cfg.quality = q.value; saveCfg(cfg); startStream(); } },
      ...Object.keys(QUALITY).map((k) => h('option', { value: k, selected: k === cfg.quality }, k[0].toUpperCase() + k.slice(1))));
    const f = h('select', { onchange: () => { cfg.fps = Number(f.value); saveCfg(cfg); startStream(); } },
      ...[5, 10, 15, 30, 60].map((n) => h('option', { value: n, selected: n === cfg.fps }, n + ' Bilder/s')));
    const t = h('input', { placeholder: 'Text eingeben…', disabled: !admin });
    const send = () => { if (t.value) { ws && wsSend({ t: 'txt', s: t.value }); t.value = ''; closeMenus(); img.focus(); } };
    t.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); send(); } });
    const ac = h('input', { type: 'checkbox', checked: cfg.autoClose, onchange: () => { cfg.autoClose = ac.checked; saveCfg(cfg); } });
    const items = [
      h('label', {}, 'Bildqualität', q),
      h('label', {}, 'Bildrate', f),
    ];
    if (canCapture) items.push(captureField());
    if (tiles) {
      const u = h('select', { 'aria-label': 'Übertragung', onchange: () => { cfg.transfer = u.value; saveCfg(cfg); startStream(); } },
        h('option', { value: 'tiles', selected: cfg.transfer !== 'full' }, 'Nur Änderungen'),
        h('option', { value: 'full', selected: cfg.transfer === 'full' }, 'Ganze Bilder'));
      items.push(h('label', { title: '„Nur Änderungen“ spart Datenmenge und Zeit' }, 'Übertragung', u));
    }
    if (canModes) items.push(resolutionField());
    items.push(h('hr'),
      h('div', { class: 'row' }, t, h('button', { class: 'mi', disabled: !admin, onclick: send }, 'Senden')),
      h('hr'),
      h('label', { class: 'chk' }, 'Verbinden-Dialog automatisch schließen', ac));
    return items;
  }, 'Optionen');

  // Aufnahmeverfahren des Rechners; der erste Eintrag nennt, was gerade läuft
  function captureField() {
    const auto = h('option', { value: 'auto', selected: cfg.capture !== 'gdi' }, 'Automatisch (DXGI)');
    const sel = h('select', { 'aria-label': 'Aufnahme', onchange: () => { cfg.capture = sel.value; saveCfg(cfg); closeMenus(); startStream(); } },
      auto, h('option', { value: 'gdi', selected: cfg.capture === 'gdi' }, 'GDI (bisheriges Verfahren)'));
    if (cfg.capture !== 'gdi') {
      api('/api/me').then((m) => { if (m.features.capture) auto.textContent = 'Automatisch – läuft über ' + m.features.capture; }).catch(() => {});
    }
    return h('label', { title: 'Gilt für alle, die diesen Rechner gerade sehen' }, 'Aufnahme', sel);
  }

  // Bildschirmauflösung des Rechners (wie RA): gilt bis zum Ende der letzten Fernsteuerung
  function resolutionField() {
    const sel = h('select', { disabled: true, 'aria-label': 'Bildschirmauflösung' }, h('option', {}, 'wird geladen …'));
    const target = monitors[mon] || monitors.find((m) => m.primary);
    const device = target?.device || '';
    api('/api/remote/modes?device=' + encodeURIComponent(device)).then((r) => {
      const cur = r.current.w + ' × ' + r.current.h;
      sel.replaceChildren(
        h('option', { value: 'restore' }, r.changed ? 'Zurücksetzen (Windows)' : 'Windows (' + cur + ')'),
        ...r.modes.map((m) => h('option', { value: m.w + 'x' + m.h, selected: r.changed && m.w === r.current.w && m.h === r.current.h }, m.w + ' × ' + m.h)));
      if (!r.changed) sel.value = 'restore';
      sel.disabled = false;
    }).catch((e) => { sel.replaceChildren(h('option', {}, 'nicht verfügbar')); handleError(e); });
    sel.addEventListener('change', async () => {
      const v = sel.value;
      const json = v === 'restore' ? { restore: true } : { w: Number(v.split('x')[0]), h: Number(v.split('x')[1]) };
      sel.disabled = true;
      if (scaleMode() === 'auto') { cfg[scaleKey()] = 'fit'; saveCfg(cfg); fitted.clear(); } // von Hand gewählt: nicht wieder anpassen
      try {
        await api('/api/remote/mode', { method: 'POST', json: { ...json, device } });
        const m = await api('/api/me');
        if (m.features && m.features.screens) screens = m.features.screens;
        toast(v === 'restore' ? 'Auflösung aus den Windows-Einstellungen wiederhergestellt' : 'Auflösung ' + json.w + ' × ' + json.h + ' eingestellt – wird nach der Fernsteuerung zurückgesetzt');
        closeMenus();
        startStream();
      } catch (e) { handleError(e); sel.disabled = false; }
    });
    return h('label', { title: 'Gilt bis zum Ende der letzten Fernsteuerung, dann stellt der Agent die Windows-Einstellung wieder her' }, target ? 'Auflösung · ' + target.name : 'Auflösung (Hauptbildschirm)', sel);
  }

  // Zwischenablage (nur mit Bedienrechten): Text zwischen diesem Gerät und dem Rechner austauschen
  const clipMenu = menuBtn('clipboard', 'Zwischenablage', () => [
    h('button', { class: 'mi', onclick: async () => {
      closeMenus();
      try {
        const r = await api('/api/remote/clipboard');
        try { await navigator.clipboard.writeText(r.text); toast('Zwischenablage des Rechners übernommen (' + r.text.length + ' Zeichen)'); }
        catch (_) { clipDialog('Zwischenablage des Rechners', r.text, null); }
      } catch (e) { handleError(e); }
    } }, 'Vom Rechner in diese Zwischenablage'),
    h('button', { class: 'mi', onclick: async () => {
      closeMenus();
      let text = null;
      try { text = await navigator.clipboard.readText(); } catch (_) { /* Browser erlaubt kein Lesen: Feld zum Einfügen */ }
      if (text === null) { clipDialog('Text an den Rechner senden', '', sendClip); return; }
      sendClip(text);
    } }, 'Aus dieser Zwischenablage zum Rechner'),
  ]);
  async function sendClip(text) {
    try { await api('/api/remote/clipboard', { method: 'POST', json: { text } }); toast('Text liegt in der Zwischenablage des Rechners (Strg+V)'); img.focus(); }
    catch (e) { handleError(e); }
  }
  function clipDialog(title, value, onSend) {
    const ta = h('textarea', { rows: '8', spellcheck: 'false' });
    ta.value = value;
    const d = h('dialog', { class: 'wide' }, h('h3', {}, title), h('p', { class: 'muted' }, onSend ? 'Text hier einfügen (Strg+V):' : 'Text markieren und kopieren (Strg+C):'), ta,
      h('div', { class: 'bar' }, h('button', { onclick: () => { d.close(); d.remove(); } }, 'Schließen'),
        onSend ? h('button', { class: 'primary', onclick: () => { onSend(ta.value); d.close(); d.remove(); } }, 'Senden') : null));
    document.body.append(d);
    d.showModal();
    ta.focus();
    ta.select();
  }

  // Whiteboard und Laserpointer (wie RA): für alle Zuschauer im Bild sichtbar
  const penBtn = tbtn('pen', 'Whiteboard – auf dem Bildschirm zeichnen (W)', () => setTool(tool === 'pen' ? null : 'pen'));
  const laserBtn = tbtn('laser', 'Laserpointer (P)', () => setTool(tool === 'laser' ? null : 'laser'));
  const undoBtn = tbtn('undo', 'Letzten eigenen Strich entfernen (Strg+Z)', () => wsSend({ t: 'an', tool: 'undo' }));
  const clearBtn = tbtn('eraser', 'Alle Zeichnungen löschen', () => wsSend({ t: 'an', tool: 'clear' }));
  const drawExtras = h('span', { class: 'rgroup hidden' }, undoBtn, clearBtn);
  function setTool(t) {
    tool = admin ? t : null;
    penBtn.classList.toggle('on', tool === 'pen');
    laserBtn.classList.toggle('on', tool === 'laser');
    penBtn.setAttribute('aria-pressed', String(tool === 'pen'));
    laserBtn.setAttribute('aria-pressed', String(tool === 'laser'));
    drawExtras.classList.toggle('hidden', tool !== 'pen');
    stage.classList.toggle('drawing', !!tool);
    showCursor();
    if (tool) wsSend({ t: 'rel' }); // nichts bleibt gedrückt, solange gezeichnet wird
    img.focus();
  }

  const fullBtn = tbtn('full', 'Vollbild (F11)', toggleFullscreen);
  function toggleFullscreen() {
    if (fullscreen()) document.exitFullscreen().catch(() => {});
    else root.requestFullscreen({ navigationUI: 'hide' }).then(() => { if (admin && navigator.keyboard && navigator.keyboard.lock) navigator.keyboard.lock().catch(() => {}); }).catch(() => toast('Vollbild wurde vom Browser abgelehnt', true));
  }
  const closeBtn = tbtn('close', 'Fernsteuerung beenden', () => { location.hash = '#/dashboard'; });

  // Chat mit dem Benutzer am Rechner als Seitenleiste (wie in der RA-Fernsteuerung)
  const side = h('aside', { class: 'rside hidden', 'aria-label': 'Chat' });
  const chatBtn = tbtn('chat', 'Chat mit dem Benutzer am Rechner', () => toggleChat());
  chatBtn.setAttribute('aria-pressed', 'false');
  const chatCount = h('span', { class: 'nbadge hidden' });
  chatBtn.append(chatCount);
  let chatClose = null;
  function toggleChat(force) {
    const open = force !== undefined ? force : !chatClose;
    if (open && !chatClose) {
      side.classList.remove('hidden');
      side.replaceChildren(h('div', { class: 'rside-h' }, h('b', {}, 'Chat'), h('span', { class: 'grow' }), tbtn('close', 'Chat schließen', () => toggleChat(false))));
      chatClose = chatPanel(side, { compact: true });
      side.querySelector('textarea').focus();
    } else if (!open && chatClose) {
      chatClose(); chatClose = null;
      side.classList.add('hidden');
      img.focus();
    }
    chatBtn.setAttribute('aria-pressed', String(!!chatClose));
    if (chatClose) chatCount.classList.add('hidden');
    requestAnimationFrame(layout);
  }
  const stopUnread = watchUnread((n) => { chatCount.textContent = n > 9 ? '9+' : String(n); chatCount.classList.toggle('hidden', !n || !!chatClose); });
  if (!admin) { cadBtn.disabled = true; keysMenu.firstChild.disabled = true; }

  // Teilnehmer mit ihrer Mauszeigerfarbe; ein Klick öffnet die Legende (wer greift von wo zu)
  let peers = [];
  let myColor = '#1e90ff';
  const okColor = (c) => (/^#[0-9a-f]{6}$/i.test(c) ? c : '#888');
  const swatch = (c) => { const sw = h('i', { class: 'sw' }); sw.style.background = okColor(c); return sw; };
  const peerCount = h('span', { class: 'pcount' });
  const peersEl = h('span', { class: 'peers' });
  // ---------------- Monitore: einzelnen Monitor zeigen, virtuellen Monitor schalten (nur Admins)
  const monMenu = menuBtn('monitors', 'Monitore', () => monitorItems(), null, 'mons');
  const monBtn = monMenu.firstChild;
  monMenu.classList.toggle('hidden', me.role !== 'admin'); // für andere erst, wenn mehrere Monitore da sind
  let vstate = null; // Zustand des virtuellen Monitors (nur Admins)
  const monKey = 'oxygen.remote.mon.' + host;
  try { mon = Number(localStorage.getItem(monKey) ?? -1); } catch (_) { mon = -1; }
  const monLabel = (m, i) => (m.primary ? 'Hauptbildschirm' : 'Monitor ' + (i + 1)) + (m.name ? ' – ' + m.name : '');
  function setMonitors(list) {
    const before = JSON.stringify(monitors.map((m) => [m.device, m.x, m.y, m.w, m.h]));
    monitors = list;
    if (list.length) { // Gesamtgröße folgt den Monitoren (z. B. nach dem Zuschalten des virtuellen Monitors)
      screens = { ...screens, w: Math.max(...list.map((m) => m.x + m.w)), h: Math.max(...list.map((m) => m.y + m.h)) };
    }
    if (mon >= monitors.length || monitors.length < 2) selectMonitor(-1, false);
    monMenu.classList.toggle('hidden', monitors.length < 2 && me.role !== 'admin');
    monTitle();
    if (JSON.stringify(monitors.map((m) => [m.device, m.x, m.y, m.w, m.h])) !== before) { layout(); startStream(); }
    if (openMenu && openMenu.classList.contains('mons')) openMenu.replaceChildren(...monitorItems());
  }
  function monTitle() { monBtn.title = mon >= 0 && monitors[mon] ? 'Monitore – gezeigt: ' + monLabel(monitors[mon], mon) : 'Monitore'; }
  function selectMonitor(i, restart = true) {
    if (i === mon) return;
    mon = i;
    try { localStorage.setItem(monKey, String(i)); } catch (_) { /* egal */ }
    wsSend({ t: 'mon', i });
    monBtn.setAttribute('aria-pressed', String(i >= 0));
    monTitle();
    if (restart) { closeMenus(); layout(); startStream(); }
  }
  function monitorItems() {
    const radio = (i, label, sub, extra) => h('button', { class: 'mi radio' + (mon === i ? ' sel' : ''), role: 'menuitemradio', 'aria-checked': String(mon === i),
      onclick: () => selectMonitor(i) }, icon(i < 0 ? 'monitors' : 'remote'), h('span', { class: 'mi-l' }, label, h('small', {}, sub)), extra || null);
    const items = [h('div', { class: 'mh' }, 'Anzeige')];
    items.push(radio(-1, 'Alle Monitore', screens.w + ' × ' + screens.h));
    monitors.forEach((m, i) => items.push(radio(i, monLabel(m, i), m.w + ' × ' + m.h, m.virtual ? h('span', { class: 'tag' }, 'virtuell') : null)));
    if (monitors.length < 2) items.push(h('p', { class: 'vnote' }, 'Dieser Rechner hat einen Monitor.'));
    if (me.role === 'admin' && !monitor && !me.features.legacy) items.push(h('hr'), virtualBox());
    return items;
  }
  function virtualBox() {
    const box = h('div', { class: 'vbox' }, h('div', { class: 'mh' }, 'Virtueller Monitor'), h('p', { class: 'vnote' }, 'wird geladen …'));
    const render = () => {
      const st = vstate || {};
      if (!st.installed) {
        box.replaceChildren(h('div', { class: 'mh' }, 'Virtueller Monitor'),
          h('p', { class: 'vnote' }, 'Nicht installiert. Im Setup die Aufgabe „Virtuellen Monitor bereitstellen“ wählen (still: /MERGETASKS="vdd").'));
        return;
      }
      const cur = !st.enabled ? 'off' : st.ready === false ? 'pending' : st.reason === 'always' ? 'always' : st.reason === 'auto' ? 'auto' : 'session';
      const opt = (val, label, sub, dis) => h('button', { class: 'mi radio' + (cur === val ? ' sel' : ''), role: 'menuitemradio', 'aria-checked': String(cur === val), disabled: !!dis,
        onclick: () => setVirtual(val) }, h('span', { class: 'ico-sp', 'aria-hidden': 'true' }), h('span', { class: 'mi-l' }, label, h('small', {}, sub)));
      box.replaceChildren(...[h('div', { class: 'mh' }, 'Virtueller Monitor'),
        st.problem && st.problem !== 22 ? h('p', { class: 'vnote' }, 'Der Treiber ist nicht gestartet (Geräte-Manager-Code ' + st.problem + '). Aktivieren startet ihn neu.') : null,
        cur === 'pending' ? h('p', { class: 'vnote' }, 'Treiber gestartet, aber keine eigene Anzeige erkannt. Erneut aktivieren oder Windows-Anzeigeeinstellungen prüfen.') : null,
        cur === 'auto' ? h('p', { class: 'vnote' }, 'Aktiv, weil an diesem Rechner kein Monitor angeschlossen ist.') : null,
        opt('off', 'Aus', 'kein zusätzlicher Monitor', cur === 'auto'),
        opt('session', 'Für diese Sitzung', 'unsichtbar am Ort, danach wieder aus'),
        opt('always', 'Dauerhaft', 'bleibt auch nach der Fernsteuerung'),
        h('p', { class: 'vnote' }, 'Der Fernzugriff wird am Hauptbildschirm und im Infobereich angezeigt.')].filter(Boolean));
    };
    if (vstate) render();
    api('/api/remote/virtual').then((r) => { vstate = r.virtual; render(); }).catch(() => { box.replaceChildren(h('p', { class: 'vnote' }, 'Monitorstatus konnte nicht geladen werden.')); });
    return box;
  }
  async function setVirtual(mode) {
    if (mode === 'auto') return;
    try {
      const r = await api('/api/remote/virtual', { method: 'POST', json: { mode } });
      vstate = r.virtual;
      let confirmed = false;
      // Windows braucht einen Moment, bis der Monitor da ist: einige Male nachfragen und ihn dann zeigen
      const want = mode !== 'off';
      for (let i = 0; i < 10 && alive; i++) {
        await new Promise((res) => setTimeout(res, 700));
        const list = (await api('/api/remote/virtual')).monitors || [];
        const vi = list.findIndex((m) => m.virtual);
        if ((vi >= 0) === want) {
          setMonitors(list);
          if (want) selectMonitor(vi);
          confirmed = true;
          break;
        }
      }
      if (!alive) return;
      if (!confirmed) throw new Error('Windows hat die Änderung der Monitorliste nicht bestätigt.');
      toast(want ? 'Virtueller Monitor bereit' : 'Virtueller Monitor ausgeschaltet');
      if (openMenu && openMenu.classList.contains('mons')) openMenu.replaceChildren(...monitorItems());
    } catch (e) { handleError(e); }
  }

  const legendMenu = menuBtn('group', 'Teilnehmer – wer greift von wo zu', () => legend(), null, 'legend');
  legendMenu.firstChild.append(peerCount);
  peersEl.addEventListener('click', (e) => { e.stopPropagation(); legendMenu.firstChild.click(); });
  function showPeers(list) {
    peers = list;
    peerCount.textContent = String(list.length);
    peersEl.classList.toggle('hidden', list.length < 2);
    peersEl.replaceChildren(...list.map((p) => h('span', { class: 'peer' + (p.me ? ' me' : ''), title: p.me ? 'Sie – Ihr eigener Zeiger ist nicht markiert' : 'Mauszeiger von ' + p.name + ' in dieser Farbe' },
      swatch(p.color), p.me ? 'Sie' : (p.clientUser || p.name) + (p.chatPeer ? ' · #' + p.chatPeer.slice(0, 6) : ''))));
    const me1 = list.find((p) => p.me);
    if (me1) myColor = okColor(me1.color);
    if (openMenu && openMenu.classList.contains('legend')) openMenu.replaceChildren(...legend()); // offen: live aktualisieren
  }
  function legend() {
    const since = (t) => (t ? new Date(t).toLocaleTimeString('de-DE', { hour: '2-digit', minute: '2-digit' }) : '–');
    const rows = peers.map((p) => {
      const kv = [];
      const add = (k, v, hint) => { if (v) kv.push(h('dt', {}, k), h('dd', { title: hint || null }, v)); };
      const computer = p.clientComputer ? p.clientComputer : p.host || '';
      add('Sitzung', p.chatPeer ? '#' + p.chatPeer.slice(0, 6) : '');
      add('Rechner', computer, p.clientComputer ? 'laut Oxygen-Helfer auf diesem PC' : p.host ? 'per DNS ermittelt' : '');
      add('IP-Adresse', p.ip);
      add('Benutzer dort', p.clientUser || (p.ip ? 'unbekannt (kein Oxygen-Helfer)' : ''), p.clientUser ? 'laut Oxygen-Helfer: dort angemeldetes Windows-Konto' : '');
      add('Browser', p.agent);
      add('Seit', since(p.since));
      return h('li', { class: 'lg' + (p.me ? ' me' : '') },
        h('div', { class: 'lg-h' }, swatch(p.color), h('b', {}, p.me ? p.name + ' (Sie)' : p.name),
          h('span', { class: 'lg-mode' + (p.control ? ' ctl' : '') }, p.control ? 'steuert' : 'sieht zu')),
        kv.length ? h('dl', {}, ...kv) : null);
    });
    return [h('div', { class: 'lg-t' }, 'Verbunden mit ' + host, h('span', {}, peers.length + (peers.length === 1 ? ' Teilnehmer' : ' Teilnehmer'))),
      h('ol', { class: 'lg-list' }, ...rows),
      me.role === 'admin' ? null : h('p', { class: 'lg-note' }, 'Details zu Rechnern und Adressen sehen nur Administratoren.')];
  }

  const bar = h('div', { class: 'rbar' },
    h('span', { class: 'host' }, dot, host, admin ? null : h('span', { class: 'badge' }, monitor ? 'Überwachung – nur ansehen' : 'nur ansehen')),
    peersEl,
    h('span', { class: 'grow' }),
    legendMenu, h('span', { class: 'sepv' }),
    lensBtn, lensLvl, monMenu, scaleMenu,
    admin && !me.features.legacy ? h('span', { class: 'sepv' }) : null, ...(admin && !me.features.legacy ? [penBtn, laserBtn, drawExtras] : []),
    h('span', { class: 'sepv' }), cadBtn, keysMenu, me.role === 'admin' && !monitor && !me.features.legacy ? clipMenu : null,
    h('span', { class: 'sepv' }), monitor || me.features.legacy ? null : chatBtn, optMenu, fullBtn, closeBtn);
  const hotzone = h('div', { class: 'hotzone', 'aria-hidden': 'true' }); // im Vollbild: Leiste erscheint am oberen Rand
  const root = h('div', { class: 'remote' }, bar, secureBar, infoBar, h('div', { class: 'rbody' }, stage, side), hotzone);
  main.append(root);
  document.addEventListener('click', closeMenus);

  // ---------------- Vollbild: Leiste ausblenden, oben einblenden (wie RA)
  let hideTimer = 0;
  const peek = (on) => {
    clearTimeout(hideTimer);
    root.classList.toggle('peek', on);
    if (on) hideTimer = setTimeout(() => { if (!bar.matches(':hover') && !openMenu) root.classList.remove('peek'); }, 2500);
  };
  hotzone.addEventListener('pointerenter', () => peek(true));
  bar.addEventListener('pointerleave', () => peek(true));
  function onFullscreen() {
    root.classList.toggle('fs', fullscreen());
    root.classList.remove('peek');
    fullBtn.title = fullscreen() ? 'Vollbild beenden' : 'Vollbild (F11)';
    fullBtn.setAttribute('aria-pressed', String(fullscreen()));
    closeMenus();
    if (fullscreen()) peek(true);
    requestAnimationFrame(layout);
    img.focus();
  }
  document.addEventListener('fullscreenchange', onFullscreen);

  // ---------------- Auflösung anpassen (wie VMware und Remotedesktop): Der Rechner folgt der Fenstergröße
  const fitted = new Set(); // Anzeigen, die diese Ansicht umgestellt hat
  let fitKey = '', fitTimer = 0, fitBusy = false, fitError = '';
  function fitTarget() {
    const m = monitors[mon] || monitors.find((x) => x.primary);
    const dpr = window.devicePixelRatio || 1;
    return { device: m?.device || '', w: Math.round(stage.clientWidth * dpr), h: Math.round(stage.clientHeight * dpr) };
  }
  function autoFit() {
    if (scaleMode() !== 'auto') {
      clearTimeout(fitTimer);
      fitKey = '';
      for (const device of fitted) api('/api/remote/mode', { method: 'POST', json: { restore: true, device } }).catch(handleError);
      fitted.clear();
      return;
    }
    if (!wsOk || !monitors.length) return;
    if (mon < 0 && monitors.length > 1) { selectMonitor(monitors.findIndex((m) => m.primary)); return; } // ein Fenster, ein Monitor
    if (fitBusy || JSON.stringify(fitTarget()) === fitKey) return;
    clearTimeout(fitTimer);
    fitTimer = setTimeout(runFit, fitKey ? 350 : 0); // beim Ziehen am Fenster erst das Ende abwarten
  }
  async function runFit() {
    const t = fitTarget();
    if (!alive || !wsOk || fitBusy || scaleMode() !== 'auto' || t.w < 64 || t.h < 64) return;
    fitBusy = true;
    fitKey = JSON.stringify(t);
    try {
      const r = await api('/api/remote/mode', { method: 'POST', json: { fit: true, ...t } });
      if (r.changed) fitted.add(t.device);
      fitError = '';
    } catch (e) {
      if (fitError !== e.message) handleError(e); // dieselbe Meldung nicht bei jeder Größenänderung
      fitError = e.message;
    } finally { fitBusy = false; }
    if (alive) autoFit(); // Fenster inzwischen anders oder Modus gewechselt
  }

  // ---------------- Bildgröße: Einpassen, Strecken, 1:1, Auflösung anpassen
  let natW = 0, natH = 0, lastReq = '';
  function layout() {
    const mode = scaleMode();
    autoFit();
    scaleBtn.replaceChildren(icon(SCALE[mode][0]));
    scaleBtn.title = 'Skalierung: ' + SCALE[mode][1];
    stage.classList.toggle('native', mode === 'native');
    const sw = stage.clientWidth, sh = stage.clientHeight;
    const nw = area().w || img.naturalWidth, nh = area().h || img.naturalHeight;
    if (!sw || !sh || !nw || !nh) return;
    let w = nw, hh = nh;
    if (mode === 'fit') { const s = Math.min(sw / nw, sh / nh); w = nw * s; hh = nh * s; }
    else if (mode === 'auto') {
      const dpr = window.devicePixelRatio || 1;
      let s = Math.min(sw / nw, sh / nh);
      if (s * dpr > 1 && s * dpr < FIT_SLACK) s = 1 / dpr;
      w = nw * s; hh = nh * s;
    } else if (mode === 'stretch') { w = sw; hh = sh; }
    frame.style.width = Math.round(w) + 'px';
    frame.style.height = Math.round(hh) + 'px';
    sizeInk();
    placeGhost();
    // Nur so viele Bildpunkte übertragen, wie angezeigt werden (spart Bandbreite, bleibt scharf)
    const want = streamSize(w, hh, nw, nh);
    if (want !== lastReq && !layout.pending) {
      layout.pending = setTimeout(() => { layout.pending = 0; if (streamSize(frame.clientWidth, frame.clientHeight, nw, nh) !== lastReq) startStream(); }, 400);
    }
  }
  function streamSize(w, hh, nw, nh) {
    const f = (QUALITY[cfg.quality] || QUALITY.hoch)[1] * Math.min(2, window.devicePixelRatio || 1);
    const tw = Math.round(w * f), th = Math.round(hh * f);
    if (tw >= nw * 0.95 || th >= nh * 0.95 || nw * nh > 3840 * 2160) return 'full';
    return Math.max(64, tw) + 'x' + Math.max(64, th);
  }
  const ro = new ResizeObserver(() => layout());
  ro.observe(stage);

  // ---------------- Verbinden-Dialog
  const steps = [h('li', {}, h('span', { class: 'ck' }, '✓'), 'Netzwerk verbinden'),
    h('li', {}, h('span', { class: 'ck' }, '✓'), 'Verschlüsselung aktivieren'),
    h('li', {}, h('span', { class: 'ck' }, '✓'), 'Bildschirm übertragen')];
  const autoClose = h('input', { type: 'checkbox', checked: cfg.autoClose, onchange: () => { cfg.autoClose = autoClose.checked; saveCfg(cfg); } });
  const connect = h('div', { class: 'connect' }, h('div', { class: 'box', role: 'dialog', 'aria-label': 'Verbindung wird hergestellt' },
    h('div', { class: 'box-h' }, h('img', { src: '/img/logo-32.png', alt: '' }), 'remotelyOxygen'),
    h('div', { class: 'box-b' }, h('div', { class: 'title' }, 'Verbinden …', h('b', {}, host)), h('div', { class: 'spin' }), h('ul', { class: 'steps' }, ...steps)),
    h('div', { class: 'box-f' }, h('label', {}, autoClose, ' Dialog automatisch schließen'),
      h('button', { onclick: () => { if (connected) connect.remove(); else location.hash = '#/dashboard'; } }, 'Abbrechen'))));
  let connected = false;
  stage.append(connect);
  const done = (i) => {
    steps[i].classList.add('done');
    if (!connected && steps.every((s) => s.classList.contains('done'))) {
      connected = true;
      const sp = connect.querySelector('.spin');
      sp.classList.add('ok');
      sp.textContent = '✓';
      connect.querySelector('.box-f button').textContent = 'Schließen';
      if (cfg.autoClose) setTimeout(() => connect.remove(), 500);
      img.focus();
    }
  };
  steps[0].classList.add('done'); // Seite ist über HTTPS geladen

  // ---------------- Unterbrechung und Windows-Anmeldung: letztes Bild stehen lassen und sagen, worauf gewartet wird
  let waiting = '', lostAt = 0, lostTimer = 0, seenSignIn = !!me.features.signin;
  const waitTitle = h('span'), waitText = h('p', { class: 'muted' });
  const waitSteps = h('ul', { class: 'steps' },
    h('li', { class: 'done' }, h('span', { class: 'ck' }, '✓'), 'Bei Windows angemeldet'),
    h('li', {}, h('span', { class: 'ck' }, '✓'), 'Desktop laden'),
    h('li', {}, h('span', { class: 'ck' }, '✓'), 'Fernsteuerung fortsetzen'));
  const waitBox = h('div', { class: 'connect' }, h('div', { class: 'box', role: 'status' },
    h('div', { class: 'box-h' }, h('img', { src: '/img/logo-32.png', alt: '' }), 'remotelyOxygen'),
    h('div', { class: 'box-b' }, h('div', { class: 'title' }, waitTitle, h('b', {}, host)), h('div', { class: 'spin' }), h('div', {}, waitSteps, waitText))));
  // kind: 'logon' = Windows lädt den Desktop, 'lost' = Rechner antwortet nicht, '' = verbunden
  function wait(kind) {
    if (kind === waiting) return;
    if (!waiting && img.naturalWidth) {
      still.width = img.naturalWidth; still.height = img.naturalHeight;
      try { still.getContext('2d').drawImage(img, 0, 0); still.classList.remove('hidden'); } catch (_) { /* kein Bild */ }
    }
    waiting = kind;
    if (kind) stage.append(waitBox); else waitBox.remove();
    waitSteps.classList.toggle('hidden', kind !== 'logon');
    waitTitle.textContent = kind === 'logon' ? 'Windows-Anmeldung' : 'Verbindung unterbrochen';
    waitText.textContent = kind === 'lost' ? 'Der Rechner antwortet gerade nicht. Die Fernsteuerung geht weiter, sobald er wieder erreichbar ist.' : '';
    if (kind) showOffer(null);
  }
  function lost() {
    wsOk = false;
    cursor = null; showCursor();
    if (!lostAt) lostAt = Date.now();
    state.offline = true;
    if (prompt) showOffer(null);
    if (waiting === 'logon') waitSteps.children[1].classList.add('done'); // Port wird übergeben
    else if (!lostTimer) lostTimer = setTimeout(() => wait('lost'), 1200); // kurze Aussetzer nicht zeigen
  }
  async function back() {
    clearTimeout(lostTimer); lostTimer = 0;
    state.offline = false;
    if (!lostAt) return;
    lostAt = 0;
    startStream();
    try { await refreshMe(); } catch (e) { handleError(e); }
    if (!alive) return;
    applyMe();
    if (seenSignIn && !me.features.signin) toast('Bei Windows angemeldet. Alle Funktionen stehen bereit.');
    seenSignIn = !!me.features.signin;
  }
  function applyMe() {
    clipMenu.classList.toggle('hidden', !!me.features.signin);
    chatBtn.classList.toggle('hidden', !!me.features.signin);
    if (me.features.signin && chatClose) toggleChat(false);
    showBars();
  }
  const WHY = {
    gone: 'Windows zeigt einen gesicherten Bildschirm, den der Dienst „remotelyOxygen“ gerade nicht bereitstellt. Das dauert sonst nur wenige Sekunden.',
    other: 'Am Rechner arbeitet ein anderes Windows-Konto. Dessen Bildschirm wird nicht übertragen.',
    guest: 'Sperrbildschirm oder Benutzerkontensteuerung aktiv. Eingaben sind hier nur Administratoren erlaubt.',
    '': 'Sperrbildschirm oder Benutzerkontensteuerung aktiv. Eingaben sind erst danach wieder möglich.',
  };
  function showBars() {
    secureBar.classList.toggle('hidden', !secure);
    secureBar.lastChild.textContent = WHY[why] || WHY[''];
    const info = secure ? '' : away ? 'Die Windows-Sitzung ist gerade nicht am Rechner geöffnet, zum Beispiel wegen Remotedesktop. Mit der Anmeldung hier holen Sie sie zurück; eine Remotedesktop-Verbindung wird dabei getrennt.'
      : me.features.signin ? 'Windows-Anmeldebildschirm. Alle weiteren Funktionen stehen nach der Anmeldung am Rechner bereit.' : '';
    infoBar.lastChild.textContent = info;
    infoBar.classList.toggle('hidden', !info);
  }
  applyMe();

  // ---------------- Bild & Status
  function setStatus() {
    const live = img.naturalWidth > 0 && !noDisplay;
    dot.className = 'dot ' + (live && (wsOk || !admin) ? 'ok' : 'warn');
    dot.title = noDisplay ? 'Keine aktive Anzeige' : live ? (admin ? (wsOk ? 'Verbunden' : 'Eingabe getrennt – verbinde neu') : 'Verbunden (nur ansehen)') : 'Warte auf Bild';
    showBars();
    showCursor();
    nodisp.classList.toggle('hidden', !noDisplay);
    frame.classList.toggle('hidden', noDisplay);
    if (img.naturalWidth !== natW || img.naturalHeight !== natH) { natW = img.naturalWidth; natH = img.naturalHeight; layout(); }
  }
  const statTimer = setInterval(setStatus, 800);
  function startStream() {
    const q = QUALITY[cfg.quality] || QUALITY.hoch;
    const nw = area().w || img.naturalWidth, nh = area().h || img.naturalHeight;
    lastReq = nw && frame.clientWidth ? streamSize(frame.clientWidth, frame.clientHeight, nw, nh) : 'full';
    const size = lastReq === 'full' ? '&scale=100' : '&width=' + lastReq.split('x')[0] + '&height=' + lastReq.split('x')[1];
    const url = '/api/remote/stream?fps=' + cfg.fps + size + '&q=' + q[0] + (mon >= 0 ? '&mon=' + mon : '') + (me.features.cursor ? '&cursor=0' : '') + '&r=' + Math.random();
    const choice = (canCapture ? '&capture=' + (cfg.capture === 'gdi' ? 'gdi' : 'auto') : '') + (cfg.transfer === 'full' ? '&full=1' : '');
    if (tiles) img.open(url + choice + '&tiles=1'); else img.src = url + choice;
  }
  img.addEventListener('load', () => { done(2); if (!lostAt) { still.classList.add('hidden'); if (waiting) wait(''); } if (noDisplay) { noDisplay = false; setStatus(); } });
  // Stream weg: Anzeige fehlt (503) oder Netz unterbrochen – nachfragen und in Ruhe neu verbinden
  img.addEventListener('error', async () => {
    if (!alive) return;
    try {
      if (lostAt) return; // der Rechner ist weg: weiter, sobald die Eingabeverbindung wieder steht
      const m = await api('/api/me');
      noDisplay = !!(m.features && m.features.displayAvailable === false);
      if (m.features && m.features.screens) screens = m.features.screens;
    } catch (_) { /* Anmeldung abgelaufen: app.js zeigt die Anmeldung */ }
    setStatus();
    setTimeout(() => alive && startStream(), noDisplay ? 5000 : 2000);
  });

  function wsSend(o) { if (ws && ws.readyState === 1) ws.send(JSON.stringify(o)); }
  function special(keys) {
    if (!ws || ws.readyState !== 1) { toast('Keine Verbindung zur Fernsteuerung', true); return; }
    img.focus();
    releaseKeys();
    wsSend({ t: 'sk', s: keys });
  }
  function connectWs() {
    ws = new WebSocket(wsUrl('/api/remote/input' + (admin ? '' : '?view=1')));
    ws.onopen = () => { wsOk = true; fitKey = ''; back(); done(1); if (mon >= 0) wsSend({ t: 'mon', i: mon }); };
    ws.onmessage = (e) => {
      let m; try { m = JSON.parse(e.data); } catch (_) { return; }
      if (m.t === 'hi' && m.screens) { screens = m.screens; setMonitors(m.monitors || []); layout(); }
      if (m.t === 'mons' && Array.isArray(m.list)) setMonitors(m.list);
      if (m.t === 'cur') setCursor(m);
      if (m.t === 'peers' && Array.isArray(m.list)) showPeers(m.list);
      if (m.t === 'screens' && m.screens) { screens = m.screens; setMonitors(m.monitors || []); layout(); }
      if (m.t === 'secure') {
        if (m.on && !secure) wsSend({ t: 'rel' });
        secure = !!m.on; why = m.why || ''; away = !!m.away;
        if (m.phase === 'logon') wait('logon');
        else if (waiting === 'logon' && !lostAt) { wait(''); still.classList.add('hidden'); }
        setStatus();
      }
      if (m.t === 'cred') showOffer(m.prompt);
      if (m.t === 'err') toast(m.s, true);
    };
    ws.onclose = () => {
      if (!alive) return;
      lost();
      setTimeout(async () => {
        if (!alive) return;
        // Ein abgelehnter WebSocket verrät den Grund nicht: Sitzung weg oder Rechner nicht erreichbar?
        try { await api('/api/me'); } catch (e) { if (e instanceof AuthError) handleError(e); }
        if (alive) connectWs();
      }, waiting === 'logon' ? 300 : 1000);
    };
  }

  // ---------------- Lupe
  const lens = h('canvas', { class: 'lens hidden', width: '240', height: '240' });
  document.body.append(lens);
  const lctx = lens.getContext('2d');
  let lensPos = null, lensRaf = 0;
  function setLens(n) {
    cfg.lens = n; saveCfg(cfg);
    lensBtn.classList.toggle('on', !!n);
    lensBtn.setAttribute('aria-pressed', String(!!n));
    lensLvl.classList.toggle('hidden', !n);
    if (n) lensLvl.value = String(n);
    stage.classList.toggle('lens-on', !!n);
    showCursor();
    if (!n) lens.classList.add('hidden');
  }
  function drawLens() {
    lensRaf = 0;
    if (!cfg.lens || !lensPos || !img.naturalWidth) { lens.classList.add('hidden'); return; }
    const r = img.getBoundingClientRect();
    const size = 240, z = cfg.lens;
    // Bildpunkt unter dem Mauszeiger (in Pixeln des übertragenen Bildes)
    const sx = (lensPos.x - r.left) * img.naturalWidth / r.width;
    const sy = (lensPos.y - r.top) * img.naturalHeight / r.height;
    const srcW = size / z * (img.naturalWidth / r.width), srcH = size / z * (img.naturalHeight / r.height);
    lctx.imageSmoothingEnabled = z < 3;
    lctx.fillStyle = '#000';
    lctx.fillRect(0, 0, size, size);
    lctx.drawImage(img, sx - srcW / 2, sy - srcH / 2, srcW, srcH, 0, 0, size, size);
    lctx.strokeStyle = 'rgba(0,160,245,.9)'; // Fadenkreuz in der Mitte
    lctx.lineWidth = 1;
    lctx.beginPath(); lctx.moveTo(size / 2 - 8, size / 2); lctx.lineTo(size / 2 + 8, size / 2);
    lctx.moveTo(size / 2, size / 2 - 8); lctx.lineTo(size / 2, size / 2 + 8); lctx.stroke();
    lens.style.left = (lensPos.x - size / 2) + 'px';
    lens.style.top = (lensPos.y - size / 2) + 'px';
    lens.classList.remove('hidden');
    if (cfg.lens) lensRaf = requestAnimationFrame(drawLens); // weiterzeichnen, solange sich das Bild ändert
  }
  frame.addEventListener('pointermove', (e) => { lensPos = { x: e.clientX, y: e.clientY }; if (cfg.lens && !lensRaf) lensRaf = requestAnimationFrame(drawLens); });
  frame.addEventListener('pointerleave', () => { lensPos = null; lens.classList.add('hidden'); });
  window.addEventListener('keydown', onKeyShortcut);
  function onKeyShortcut(e) { // Kürzel nur, wenn die Tastatur nicht an den entfernten Rechner geht
    const typing = e.target instanceof HTMLInputElement || e.target instanceof HTMLTextAreaElement || e.target instanceof HTMLSelectElement;
    if (e.key === 'Escape' && tool) { setTool(null); return; }
    if (tool === 'pen' && (e.ctrlKey || e.metaKey) && e.key === 'z') { e.preventDefault(); wsSend({ t: 'an', tool: 'undo' }); return; }
    if (e.key === 'F11') { e.preventDefault(); toggleFullscreen(); return; }
    if (document.activeElement === img && !tool || typing || e.ctrlKey || e.altKey || e.metaKey) return;
    if (e.key === 'l') setLens(cfg.lens ? 0 : 2);
    else if (e.key === 'w' && admin) setTool(tool === 'pen' ? null : 'pen');
    else if (e.key === 'p' && admin) setTool(tool === 'laser' ? null : 'laser');
  }
  setLens(cfg.lens);

  // ---------------- Whiteboard / Laser: Koordinaten 0…10000 bezogen auf das ganze Bild
  const ictx = ink.getContext('2d');
  function sizeInk() {
    const dpr = window.devicePixelRatio || 1;
    ink.width = Math.round(frame.clientWidth * dpr);
    ink.height = Math.round(frame.clientHeight * dpr);
  }
  const norm = (e) => {
    const r = frame.getBoundingClientRect();
    return [Math.round(Math.max(0, Math.min(1, (e.clientX - r.left) / r.width)) * N), Math.round(Math.max(0, Math.min(1, (e.clientY - r.top) / r.height)) * N)];
  };
  let stroke = null, lastLaser = 0, inkClear = 0;
  function sendStroke(final) {
    if (!stroke || stroke.length < 2) return;
    wsSend({ t: 'an', tool: 'pen', pts: stroke });
    stroke = final ? null : [stroke[stroke.length - 1]]; // nächster Abschnitt schließt nahtlos an
    clearTimeout(inkClear);
    inkClear = setTimeout(() => { if (!stroke) ictx.clearRect(0, 0, ink.width, ink.height); }, 700); // dann zeigt der Agent den Strich im Bild
  }
  function inkTo(p) {
    const prev = stroke[stroke.length - 1];
    ictx.strokeStyle = myColor;
    ictx.lineWidth = 3 * (window.devicePixelRatio || 1);
    ictx.lineCap = 'round';
    ictx.beginPath();
    ictx.moveTo(prev[0] / N * ink.width, prev[1] / N * ink.height);
    ictx.lineTo(p[0] / N * ink.width, p[1] / N * ink.height);
    ictx.stroke();
  }

  // ---------------- Mauszeiger ohne Verzögerung (wie RDP): Der Browser zeigt ihn selbst in der Form des Rechners.
  // Bewegt ihn dort jemand anders, erscheint er zusätzlich an der echten Stelle.
  function setCursor(m) {
    if (m.png) {
      const shape = { id: m.id, hx: m.hx || 0, hy: m.hy || 0, img: new Image(), ready: false };
      shape.img.src = 'data:image/png;base64,' + m.png;
      shape.img.decode().then(() => { shape.ready = true; showCursor(); }).catch(() => {}); // bis dahin gilt die alte Form
      shapes.set(m.id, shape);
      if (shapes.size > 64) shapes.delete(shapes.keys().next().value);
    }
    cursor = m;
    showCursor();
  }
  function showCursor() {
    let css = '';
    const shape = cursor && shapes.get(cursor.id);
    if (cursor && active() && !tool && !cfg.lens) {
      if (cursor.hide) css = 'none';
      else if (shape && !shape.ready) css = img.style.cursor;
      else if (shape && shape.img.width <= 128 && shape.img.height <= 128) css = `url("${shape.img.src}") ${shape.hx} ${shape.hy}, default`;
    }
    if (img.style.cursor !== css) img.style.cursor = css;
    placeGhost();
  }
  function placeGhost() {
    const a = area(), shape = cursor && cursor.at && shapes.get(cursor.id);
    const x = cursor ? (cursor.x || 0) - (a.x || 0) : 0, y = cursor ? (cursor.y || 0) - (a.y || 0) : 0;
    const show = !!shape && shape.ready && !waiting && x >= 0 && y >= 0 && x < a.w && y < a.h;
    ghost.classList.toggle('hidden', !show);
    if (!show) return;
    const sx = frame.clientWidth / a.w, sy = frame.clientHeight / a.h;
    if (ghost.dataset.id !== shape.id) {
      ghost.dataset.id = shape.id;
      ghost.width = shape.img.width; ghost.height = shape.img.height;
      ghost.getContext('2d').drawImage(shape.img, 0, 0);
    }
    ghost.style.width = shape.img.width * sx + 'px';
    ghost.style.height = shape.img.height * sy + 'px';
    ghost.style.transform = `translate(${(x - shape.hx) * sx}px, ${(y - shape.hy) * sy}px)`;
  }

  // ---------------- Eingabe (Fernsteuerung) oder Zeichnen
  const active = () => admin && wsOk && !secure;
  function pos(e) {
    const r = frame.getBoundingClientRect();
    const a = area();
    if (!r.width || !a.w) return null;
    const x = Math.floor((e.clientX - r.left) * a.w / r.width);
    const y = Math.floor((e.clientY - r.top) * a.h / r.height);
    return { t: 'm', x: Math.max(0, Math.min(a.w - 1, x)), y: Math.max(0, Math.min(a.h - 1, y)), iw: a.w, ih: a.h };
  }
  // Bewegungen gehen sofort hinaus, höchstens alle 4 ms. Staut sich die Leitung, zählt nur die neueste Position.
  let pending = null, moveTimer = 0, lastMove = 0, lastX = -1, lastY = -1;
  const flush = () => {
    clearTimeout(moveTimer); moveTimer = 0;
    if (!pending) return;
    lastMove = performance.now(); lastX = pending.x; lastY = pending.y;
    wsSend(pending); pending = null;
  };
  function pump() {
    moveTimer = 0;
    if (!pending) return;
    const rest = 4 - (performance.now() - lastMove);
    if (rest <= 0 && ws && ws.bufferedAmount < 1024) flush();
    else moveTimer = setTimeout(pump, Math.max(1, rest));
  }
  function move(e) {
    if (tool || !active()) return;
    const p = pos(e);
    if (!p || (!pending && p.x === lastX && p.y === lastY)) return; // pointerrawupdate und pointermove melden dieselbe Stelle
    pending = p;
    if (!moveTimer) pump();
  }
  // pointerrawupdate (Chromium) kommt sofort, pointermove erst mit dem nächsten Bildaufbau des Browsers
  if ('onpointerrawupdate' in window) frame.addEventListener('pointerrawupdate', move);
  frame.addEventListener('pointermove', (e) => {
    if (!admin || !wsOk) return;
    if (tool === 'laser') {
      const now = performance.now();
      if (now - lastLaser > 40) { lastLaser = now; const [x, y] = norm(e); wsSend({ t: 'an', tool: 'laser', x, y }); }
      return;
    }
    if (tool === 'pen') {
      if (!stroke) return;
      const p = norm(e), prev = stroke[stroke.length - 1];
      if (Math.abs(p[0] - prev[0]) + Math.abs(p[1] - prev[1]) < 8) return;
      inkTo(p);
      stroke.push(p);
      if (stroke.length >= 120) sendStroke(false);
      return;
    }
    move(e);
  });
  frame.addEventListener('pointerdown', (e) => {
    closeMenus();
    if (tool === 'pen' && admin && e.button === 0) {
      e.preventDefault(); img.focus();
      try { frame.setPointerCapture(e.pointerId); } catch (_) { /* egal */ }
      clearTimeout(inkClear);
      stroke = [norm(e)];
      return;
    }
    if (tool || !active()) return;
    e.preventDefault(); img.focus();
    try { frame.setPointerCapture(e.pointerId); } catch (_) { /* egal */ }
    pending = pos(e); flush();
    if (e.button <= 2) wsSend({ t: 'd', b: e.button });
  });
  const strokeEnd = () => { if (stroke) { if (stroke.length === 1) stroke.push([stroke[0][0] + 1, stroke[0][1]]); sendStroke(true); } };
  frame.addEventListener('pointerup', (e) => {
    if (tool === 'pen') { strokeEnd(); return; }
    if (tool || !active()) return;
    e.preventDefault(); pending = pos(e); flush();
    if (e.button <= 2) wsSend({ t: 'u', b: e.button });
  });
  frame.addEventListener('pointercancel', strokeEnd);
  frame.addEventListener('contextmenu', (e) => e.preventDefault());
  img.addEventListener('dragstart', (e) => e.preventDefault());
  let accX = 0, accY = 0;
  frame.addEventListener('wheel', (e) => {
    if (tool || !active()) return;
    e.preventDefault();
    const mul = e.deltaMode === 1 ? 40 : e.deltaMode === 2 ? 800 : 1;
    accY += e.deltaY * mul; accX += e.deltaX * mul;
    const sy = Math.trunc(accY / 100), sx = Math.trunc(accX / 100);
    if (sy || sx) { accY -= sy * 100; accX -= sx * 100; wsSend({ t: 'w', dy: -sy * 120, dx: sx * 120 }); }
  }, { passive: false });
  // Nach Fokuswechseln kann das erste Ereignis bereits ein Tastengriff sein.
  const held = new Set();
  function releaseKeys() {
    held.clear();
    wsSend({ t: 'rel' });
  }
  function forwardKey(e) {
    if (tool || !active() || !e.code || e.code === 'F11') return;
    e.preventDefault();
    const down = e.type === 'keydown';
    // AltGr (deutsch: @ € \ { } [ ] | ~): Browser melden dabei ctrlKey und altKey als false, obwohl die Tasten
    // gehalten werden. Ohne diese Ausnahme ließe der Abgleich AltGr vor dem Zeichen los und aus @ würde q.
    const altGr = e.getModifierState('AltGraph');
    if (altGr && down && !e.code.startsWith('Alt') && e.code !== 'ControlLeft' && !held.has('AltRight')) {
      held.add('AltRight');
      wsSend({ t: 'kd', c: 'AltRight' });
    }
    for (const [prefix, pressed] of [['Control', e.ctrlKey], ['Alt', e.altKey], ['Shift', e.shiftKey], ['Meta', e.metaKey]]) {
      if (e.code.startsWith(prefix) || (altGr && (prefix === 'Control' || prefix === 'Alt'))) continue;
      const left = prefix + 'Left', right = prefix + 'Right';
      if (pressed && down && !held.has(left) && !held.has(right)) {
        held.add(left);
        wsSend({ t: 'kd', c: left });
      } else if (!pressed) {
        for (const code of [left, right]) if (held.delete(code)) wsSend({ t: 'ku', c: code });
      }
    }
    if (down) held.add(e.code);
    else if (!held.delete(e.code)) return;
    wsSend({ t: down ? 'kd' : 'ku', c: e.code });
  }
  img.addEventListener('keydown', forwardKey);
  img.addEventListener('keyup', forwardKey);
  img.addEventListener('blur', releaseKeys);
  window.addEventListener('blur', releaseKeys);

  layout();
  startStream();
  connectWs();
  helperStatus().then(reportClient); // Rechner und Windows-Benutzer dieses PCs für die Legende (nur mit Helfer)
  setStatus();
  return () => {
    alive = false;
    ro.disconnect();
    stopUnread();
    if (chatClose) chatClose();
    clearInterval(statTimer);
    clearTimeout(lostTimer);
    state.offline = false;
    clearTimeout(hideTimer);
    clearTimeout(layout.pending);
    clearTimeout(fitTimer);
    clearTimeout(moveTimer);
    cancelAnimationFrame(lensRaf);
    lens.remove();
    document.removeEventListener('click', closeMenus);
    document.removeEventListener('fullscreenchange', onFullscreen);
    window.removeEventListener('keydown', onKeyShortcut);
    window.removeEventListener('blur', releaseKeys);
    wsSend({ t: 'rel' });
    if (ws) ws.close();
    if (tiles) img.close(); else img.removeAttribute('src'); // beendet den Bildstrom
    if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
  };
}
