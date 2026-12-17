import { h, wsUrl, toast } from './util.js';

const QUALITY = { hoch: [100, 80], mittel: [100, 60], niedrig: [75, 50], minimal: [50, 40] };
const STORE = 'oxygen.remote';

function loadCfg() {
  try { return Object.assign({ fps: 15, quality: 'hoch', fit: true }, JSON.parse(localStorage.getItem(STORE) || '{}')); }
  catch (_) { return { fps: 15, quality: 'hoch', fit: true }; }
}
function saveCfg(c) { try { localStorage.setItem(STORE, JSON.stringify(c)); } catch (_) { /* egal */ } }

export function remoteView(main, me) {
  const cfg = loadCfg();
  const admin = me.role === 'admin';
  let screens = me.features.screens || { w: 0, h: 0 };
  let ws = null;
  let alive = true;
  let wsOk = false;
  let secure = false;

  const dot = h('span', { class: 'dot' });
  const stat = h('span', { class: 'muted' }, 'verbinde…');
  const img = h('img', { class: 'screen', alt: 'Bildschirm', tabindex: '0', draggable: 'false' });
  const stage = h('div', { class: 'stage' + (cfg.fit ? '' : ' native') }, img);
  const secureNote = h('span', { class: 'notice hidden' }, 'Sperrbildschirm oder UAC-Dialog aktiv – Eingaben erst ab Phase 2 (Dienst) möglich');
  const qSel = h('select', { title: 'Bildqualität', onchange: () => { cfg.quality = qSel.value; saveCfg(cfg); startStream(); } },
    ...Object.keys(QUALITY).map((k) => h('option', { value: k, selected: k === cfg.quality }, k)));
  const fpsSel = h('select', { title: 'Bilder pro Sekunde', onchange: () => { cfg.fps = Number(fpsSel.value); saveCfg(cfg); startStream(); } },
    ...[5, 10, 15, 30].map((n) => h('option', { value: n, selected: n === cfg.fps }, n + ' FPS')));
  const fitBtn = h('button', { onclick: () => { cfg.fit = !cfg.fit; saveCfg(cfg); stage.classList.toggle('native', !cfg.fit); fitBtn.textContent = cfg.fit ? 'Originalgröße' : 'Einpassen'; } },
    cfg.fit ? 'Originalgröße' : 'Einpassen');
  const special = (label, keys) => h('button', { disabled: !admin, onclick: () => { send({ t: 'sk', s: keys }); img.focus(); } }, label);
  const text = h('input', { placeholder: 'Text senden…', size: '18', disabled: !admin });
  const sendText = () => { if (text.value) { send({ t: 'txt', s: text.value }); text.value = ''; img.focus(); } };
  text.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); sendText(); } });
  const root = h('div', { class: 'remote' },
    h('div', { class: 'bar' }, dot, stat, h('span', { class: 'grow' }), secureNote,
      qSel, fpsSel, fitBtn,
      special('Strg+Alt+Entf', '{CAD}'), special('Alt+Tab', '%{TAB}'), special('Start', '^{ESC}'),
      text, h('button', { disabled: !admin, onclick: sendText }, 'Senden'),
      h('button', { onclick: () => {
        if (document.fullscreenElement) document.exitFullscreen();
        else root.requestFullscreen().then(() => { if (admin && navigator.keyboard && navigator.keyboard.lock) navigator.keyboard.lock().catch(() => {}); }).catch(() => {});
      } }, 'Vollbild')),
    stage);
  main.append(root);

  function setStatus() {
    const live = img.naturalWidth > 0;
    dot.className = 'dot ' + (live && (wsOk || !admin) ? 'ok' : 'warn');
    stat.textContent = (live ? 'Live' : 'warte auf Bild…') + (admin ? ' · Eingabe ' + (wsOk ? 'verbunden' : 'getrennt') : ' · nur ansehen') +
      (screens.w ? ' · ' + screens.w + '×' + screens.h : '');
    secureNote.classList.toggle('hidden', !secure);
  }
  const statTimer = setInterval(setStatus, 700);

  function startStream() {
    const q = QUALITY[cfg.quality] || QUALITY.hoch;
    img.src = '/api/remote/stream?fps=' + cfg.fps + '&scale=' + q[0] + '&q=' + q[1] + '&r=' + Math.random();
  }
  img.addEventListener('error', () => { if (alive) setTimeout(() => alive && startStream(), 2000); });

  function send(o) { if (ws && ws.readyState === 1) ws.send(JSON.stringify(o)); }
  function connect() {
    ws = new WebSocket(wsUrl('/api/remote/input'));
    ws.onopen = () => { wsOk = true; };
    ws.onmessage = (e) => {
      let m; try { m = JSON.parse(e.data); } catch (_) { return; }
      if (m.t === 'hi' && m.screens) screens = m.screens;
      if (m.t === 'secure') { if (m.on && !secure) send({ t: 'rel' }); secure = !!m.on; }
      if (m.t === 'err') toast(m.s, true);
    };
    ws.onclose = () => { wsOk = false; if (alive) setTimeout(() => alive && connect(), 1500); };
  }

  // ---- Eingabe (nur Admin)
  const active = () => admin && wsOk && !secure;
  function pos(e) {
    const r = img.getBoundingClientRect();
    if (!r.width || !screens.w) return null;
    const x = Math.floor((e.clientX - r.left) * screens.w / r.width);
    const y = Math.floor((e.clientY - r.top) * screens.h / r.height);
    return { t: 'm', x: Math.max(0, Math.min(screens.w - 1, x)), y: Math.max(0, Math.min(screens.h - 1, y)), iw: screens.w, ih: screens.h };
  }
  let pending = null, raf = 0;
  const flush = () => { if (raf) { cancelAnimationFrame(raf); raf = 0; } if (pending) { send(pending); pending = null; } };
  img.addEventListener('pointermove', (e) => { if (!active()) return; pending = pos(e); if (!raf) raf = requestAnimationFrame(() => { raf = 0; flush(); }); });
  img.addEventListener('pointerdown', (e) => {
    if (!active()) return;
    e.preventDefault(); img.focus();
    try { img.setPointerCapture(e.pointerId); } catch (_) { /* egal */ }
    pending = pos(e); flush();
    if (e.button <= 2) send({ t: 'd', b: e.button });
  });
  img.addEventListener('pointerup', (e) => {
    if (!active()) return;
    e.preventDefault(); pending = pos(e); flush();
    if (e.button <= 2) send({ t: 'u', b: e.button });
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
    if (sy || sx) { accY -= sy * 100; accX -= sx * 100; send({ t: 'w', dy: -sy * 120, dx: sx * 120 }); }
  }, { passive: false });
  img.addEventListener('keydown', (e) => { if (!active() || !e.code) return; e.preventDefault(); send({ t: 'kd', c: e.code }); });
  img.addEventListener('keyup', (e) => { if (!active() || !e.code) return; e.preventDefault(); send({ t: 'ku', c: e.code }); });
  img.addEventListener('blur', () => send({ t: 'rel' }));

  startStream();
  connect();
  setStatus();
  img.focus();
  return () => {
    alive = false;
    clearInterval(statTimer);
    send({ t: 'rel' });
    if (ws) ws.close();
    img.removeAttribute('src'); // beendet den MJPEG-Strom
    if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
  };
}
