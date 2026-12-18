import { h, wsUrl, toast, state, api } from './util.js';
import { handleError } from './app.js';
import { icon } from './icons.js';

const QUALITY = { hoch: [100, 80], mittel: [100, 60], niedrig: [75, 50], minimal: [50, 40] };
const STORE = 'oxygen.remote';
const DEFAULTS = { fps: 15, quality: 'hoch', fit: true, lens: 0, autoClose: true };

function loadCfg() {
  try { return Object.assign({}, DEFAULTS, JSON.parse(localStorage.getItem(STORE) || '{}')); }
  catch (_) { return { ...DEFAULTS }; }
}
function saveCfg(c) { try { localStorage.setItem(STORE, JSON.stringify(c)); } catch (_) { /* egal */ } }

// Symbolleisten-Knopf mit Tooltip (wie die Icon-Leiste der RA-Fernsteuerung)
const tbtn = (name, title, onclick, label) => h('button', { class: 'rbtn', title, 'aria-label': title, onclick }, icon(name), label || null);

export function remoteView(main, me, { monitor = false } = {}) {
  const cfg = loadCfg();
  // Eingabe erlaubt: Admins und eingeladene Gäste mit Bedienrecht (nie bei der Überwachung)
  const admin = (me.role === 'admin' || !!(me.features.guest && me.features.control)) && !monitor;
  const host = (state.info && state.info.hostname) || location.hostname;
  let screens = me.features.screens || { w: 0, h: 0 };
  let ws = null, alive = true, wsOk = false, secure = false;

  // ---------------- Grundgerüst
  const dot = h('span', { class: 'dot', title: 'Verbindung wird aufgebaut' });
  const img = h('img', { class: 'screen', alt: 'Bildschirm von ' + host, tabindex: '0', draggable: 'false' });
  const stage = h('div', { class: 'stage' + (cfg.fit ? '' : ' native') }, img);
  const secureBar = h('div', { class: 'securebar hidden' }, icon('security'),
    'Sperrbildschirm oder Benutzerkontensteuerung aktiv – Eingaben sind erst mit dem Windows-Dienst (Phase 2) möglich.');

  const lensBtn = tbtn('lens', 'Lupe (L)', () => setLens(cfg.lens ? 0 : 2));
  const lensLvl = h('select', { class: 'hidden', title: 'Vergrößerung', onchange: () => setLens(Number(lensLvl.value)) },
    ...[2, 3, 4, 6].map((n) => h('option', { value: n }, n + '×')));
  const fitBtn = tbtn(cfg.fit ? 'full' : 'fit', cfg.fit ? 'Originalgröße (1:1)' : 'An Fenster anpassen', () => {
    cfg.fit = !cfg.fit; saveCfg(cfg); stage.classList.toggle('native', !cfg.fit);
    fitBtn.replaceChildren(icon(cfg.fit ? 'full' : 'fit'));
    fitBtn.title = cfg.fit ? 'Originalgröße (1:1)' : 'An Fenster anpassen';
  });
  const cadBtn = tbtn('cad', 'Strg+Alt+Entf senden', () => special('{CAD}'));

  // Menüs
  let openMenu = null;
  const closeMenus = () => { if (openMenu) { openMenu.remove(); openMenu = null; } };
  const menuBtn = (iconName, title, build, label) => {
    const wrap = h('span', { class: 'rel' });
    const b = tbtn(iconName, title, (e) => {
      e.stopPropagation();
      const had = openMenu && openMenu.parentNode === wrap;
      closeMenus();
      if (!had) { openMenu = h('div', { class: 'menu', onclick: (ev) => ev.stopPropagation() }, ...build()); wrap.append(openMenu); }
    }, label);
    wrap.append(b);
    return wrap;
  };
  const keysMenu = menuBtn('keys', 'Tastenkombinationen', () => [
    ['Strg+Alt+Entf', '{CAD}'], ['Alt+Tab', '%{TAB}'], ['Windows-Taste (Start)', '^{ESC}'], ['Windows+R (Ausführen)', '#r'],
    ['Windows+E (Explorer)', '#e'], ['Windows+L (Sperren)', '#l'], ['Strg+Umschalt+Esc (Task-Manager)', '^+{ESC}'], ['Alt+F4', '%{F4}'],
  ].map(([l, k]) => h('button', { class: 'mi', onclick: () => { closeMenus(); special(k); } }, l)));
  const optMenu = menuBtn('options', 'Optionen', () => {
    const q = h('select', { onchange: () => { cfg.quality = q.value; saveCfg(cfg); startStream(); } },
      ...Object.keys(QUALITY).map((k) => h('option', { value: k, selected: k === cfg.quality }, k[0].toUpperCase() + k.slice(1))));
    const f = h('select', { onchange: () => { cfg.fps = Number(f.value); saveCfg(cfg); startStream(); } },
      ...[5, 10, 15, 30].map((n) => h('option', { value: n, selected: n === cfg.fps }, n + ' Bilder/s')));
    const t = h('input', { placeholder: 'Text eingeben…', disabled: !admin });
    const send = () => { if (t.value) { ws && wsSend({ t: 'txt', s: t.value }); t.value = ''; closeMenus(); img.focus(); } };
    t.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); send(); } });
    const ac = h('input', { type: 'checkbox', checked: cfg.autoClose, onchange: () => { cfg.autoClose = ac.checked; saveCfg(cfg); } });
    return [
      h('label', {}, 'Bildqualität', q),
      h('label', {}, 'Bildrate', f),
      h('hr'),
      h('div', { class: 'row' }, t, h('button', { class: 'mi', disabled: !admin, onclick: send }, 'Senden')),
      h('hr'),
      h('label', {}, 'Verbinden-Dialog automatisch schließen', ac),
    ];
  }, 'Optionen');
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
  const fullBtn = tbtn('full', 'Vollbild', () => {
    if (document.fullscreenElement) document.exitFullscreen();
    else root.requestFullscreen().then(() => { if (admin && navigator.keyboard && navigator.keyboard.lock) navigator.keyboard.lock().catch(() => {}); }).catch(() => {});
  });
  const closeBtn = tbtn('close', 'Fernsteuerung beenden', () => { location.hash = '#/dashboard'; });
  if (!admin) { cadBtn.disabled = true; keysMenu.firstChild.disabled = true; }

  const bar = h('div', { class: 'rbar' },
    h('span', { class: 'host' }, dot, host, admin ? null : h('span', { class: 'badge' }, monitor ? 'Überwachung – nur ansehen' : 'nur ansehen')),
    h('span', { class: 'grow' }),
    lensBtn, lensLvl, fitBtn, h('span', { class: 'sepv' }), cadBtn, keysMenu, me.role === 'admin' && !monitor ? clipMenu : null, h('span', { class: 'sepv' }), optMenu, fullBtn, closeBtn);
  const root = h('div', { class: 'remote' }, bar, secureBar, stage);
  main.append(root);
  document.addEventListener('click', closeMenus);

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

  // ---------------- Bild & Status
  function setStatus() {
    const live = img.naturalWidth > 0;
    dot.className = 'dot ' + (live && (wsOk || !admin) ? 'ok' : 'warn');
    dot.title = live ? (admin ? (wsOk ? 'Verbunden' : 'Eingabe getrennt – verbinde neu') : 'Verbunden (nur ansehen)') : 'Warte auf Bild';
    secureBar.classList.toggle('hidden', !secure);
  }
  const statTimer = setInterval(setStatus, 800);
  function startStream() {
    const q = QUALITY[cfg.quality] || QUALITY.hoch;
    img.src = '/api/remote/stream?fps=' + cfg.fps + '&scale=' + q[0] + '&q=' + q[1] + '&r=' + Math.random();
  }
  img.addEventListener('load', () => done(2));
  img.addEventListener('error', () => { if (alive) setTimeout(() => alive && startStream(), 2000); });

  function wsSend(o) { if (ws && ws.readyState === 1) ws.send(JSON.stringify(o)); }
  function special(keys) { wsSend({ t: 'sk', s: keys }); img.focus(); }
  function connectWs() {
    ws = new WebSocket(wsUrl('/api/remote/input' + (admin ? '' : '?view=1')));
    ws.onopen = () => { wsOk = true; done(1); };
    ws.onmessage = (e) => {
      let m; try { m = JSON.parse(e.data); } catch (_) { return; }
      if (m.t === 'hi' && m.screens) screens = m.screens;
      if (m.t === 'secure') { if (m.on && !secure) wsSend({ t: 'rel' }); secure = !!m.on; setStatus(); }
      if (m.t === 'err') toast(m.s, true);
    };
    ws.onclose = () => { wsOk = false; if (alive) setTimeout(() => alive && connectWs(), 1500); };
  }

  // ---------------- Lupe
  const lens = h('canvas', { class: 'lens hidden', width: '240', height: '240' });
  document.body.append(lens);
  const lctx = lens.getContext('2d');
  let lensPos = null, lensRaf = 0;
  function setLens(n) {
    cfg.lens = n; saveCfg(cfg);
    lensBtn.classList.toggle('on', !!n);
    lensLvl.classList.toggle('hidden', !n);
    if (n) lensLvl.value = String(n);
    stage.classList.toggle('lens-on', !!n);
    if (!n) lens.classList.add('hidden');
  }
  function drawLens() {
    lensRaf = 0;
    if (!cfg.lens || !lensPos || !img.naturalWidth) { lens.classList.add('hidden'); return; }
    const r = img.getBoundingClientRect();
    const size = 240, z = cfg.lens;
    // Bildpunkt unter dem Mauszeiger (in Pixeln des Originalbildes)
    const sx = (lensPos.x - r.left) * img.naturalWidth / r.width;
    const sy = (lensPos.y - r.top) * img.naturalHeight / r.height;
    const src = size / z * (img.naturalWidth / r.width); // Ausschnittsgröße im Originalbild
    lctx.imageSmoothingEnabled = z < 3;
    lctx.fillStyle = '#000';
    lctx.fillRect(0, 0, size, size);
    lctx.drawImage(img, sx - src / 2, sy - src / 2, src, src, 0, 0, size, size);
    lctx.strokeStyle = 'rgba(0,160,245,.9)'; // Fadenkreuz in der Mitte
    lctx.lineWidth = 1;
    lctx.beginPath(); lctx.moveTo(size / 2 - 8, size / 2); lctx.lineTo(size / 2 + 8, size / 2);
    lctx.moveTo(size / 2, size / 2 - 8); lctx.lineTo(size / 2, size / 2 + 8); lctx.stroke();
    lens.style.left = (lensPos.x - size / 2) + 'px';
    lens.style.top = (lensPos.y - size / 2) + 'px';
    lens.classList.remove('hidden');
    if (cfg.lens) lensRaf = requestAnimationFrame(drawLens); // weiterzeichnen, solange sich das Bild ändert
  }
  img.addEventListener('pointermove', (e) => { lensPos = { x: e.clientX, y: e.clientY }; if (cfg.lens && !lensRaf) lensRaf = requestAnimationFrame(drawLens); });
  img.addEventListener('pointerleave', () => { lensPos = null; lens.classList.add('hidden'); });
  window.addEventListener('keydown', onKeyShortcut);
  function onKeyShortcut(e) { // L schaltet die Lupe nur, wenn die Eingabe nicht an den entfernten Rechner geht
    if (e.key === 'l' && document.activeElement !== img && !(e.target instanceof HTMLInputElement)) setLens(cfg.lens ? 0 : 2);
  }
  setLens(cfg.lens);

  // ---------------- Eingabe (nur Admin)
  const active = () => admin && wsOk && !secure;
  function pos(e) {
    const r = img.getBoundingClientRect();
    if (!r.width || !screens.w) return null;
    const x = Math.floor((e.clientX - r.left) * screens.w / r.width);
    const y = Math.floor((e.clientY - r.top) * screens.h / r.height);
    return { t: 'm', x: Math.max(0, Math.min(screens.w - 1, x)), y: Math.max(0, Math.min(screens.h - 1, y)), iw: screens.w, ih: screens.h };
  }
  let pending = null, raf = 0;
  const flush = () => { if (raf) { cancelAnimationFrame(raf); raf = 0; } if (pending) { wsSend(pending); pending = null; } };
  img.addEventListener('pointermove', (e) => { if (!active()) return; pending = pos(e); if (!raf) raf = requestAnimationFrame(() => { raf = 0; flush(); }); });
  img.addEventListener('pointerdown', (e) => {
    closeMenus();
    if (!active()) return;
    e.preventDefault(); img.focus();
    try { img.setPointerCapture(e.pointerId); } catch (_) { /* egal */ }
    pending = pos(e); flush();
    if (e.button <= 2) wsSend({ t: 'd', b: e.button });
  });
  img.addEventListener('pointerup', (e) => {
    if (!active()) return;
    e.preventDefault(); pending = pos(e); flush();
    if (e.button <= 2) wsSend({ t: 'u', b: e.button });
  });
  img.addEventListener('contextmenu', (e) => e.preventDefault());
  img.addEventListener('dragstart', (e) => e.preventDefault());
  let accX = 0, accY = 0;
  img.addEventListener('wheel', (e) => {
    if (!active()) return;
    e.preventDefault();
    const mul = e.deltaMode === 1 ? 40 : e.deltaMode === 2 ? 800 : 1;
    accY += e.deltaY * mul; accX += e.deltaX * mul;
    const sy = Math.trunc(accY / 100), sx = Math.trunc(accX / 100);
    if (sy || sx) { accY -= sy * 100; accX -= sx * 100; wsSend({ t: 'w', dy: -sy * 120, dx: sx * 120 }); }
  }, { passive: false });
  img.addEventListener('keydown', (e) => { if (!active() || !e.code) return; e.preventDefault(); wsSend({ t: 'kd', c: e.code }); });
  img.addEventListener('keyup', (e) => { if (!active() || !e.code) return; e.preventDefault(); wsSend({ t: 'ku', c: e.code }); });
  img.addEventListener('blur', () => wsSend({ t: 'rel' }));

  startStream();
  connectWs();
  setStatus();
  return () => {
    alive = false;
    clearInterval(statTimer);
    cancelAnimationFrame(lensRaf);
    lens.remove();
    document.removeEventListener('click', closeMenus);
    window.removeEventListener('keydown', onKeyShortcut);
    wsSend({ t: 'rel' });
    if (ws) ws.close();
    img.removeAttribute('src'); // beendet den MJPEG-Strom
    if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
  };
}
