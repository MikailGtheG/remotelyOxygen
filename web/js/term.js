import { h, wsUrl, pageHead, btn } from './util.js';
import { Terminal } from '/vendor/xterm/xterm.mjs';
import { FitAddon } from '/vendor/xterm/addon-fit.mjs';

const css = h('link', { rel: 'stylesheet', href: '/vendor/xterm/xterm.css' });

export function termView(main, me) {
  if (!css.isConnected) document.head.append(css);
  const shells = me.features.shells || [];
  const sel = h('select', {}, ...shells.map((s) => h('option', { value: s.id }, s.name)));
  const status = h('span', { class: 'muted' });
  const wrap = h('div', { class: 'termwrap' });
  const page = h('div', { class: 'page termpage' },
    pageHead('terminal', 'Eingabeaufforderung', status, sel, btn('refresh', 'Neue Sitzung', { class: 'primary', onclick: () => connect() })),
    wrap);
  main.append(page);

  const term = new Terminal({ cursorBlink: true, fontSize: 14, scrollback: 5000, lineHeight: 1.15,
    fontFamily: 'ui-monospace, "Cascadia Mono", Consolas, "DejaVu Sans Mono", monospace',
    theme: { background: '#0c0c0c', foreground: '#e6e6e6', cursor: '#00a0f5', selectionBackground: '#0b3a55' } });
  const fit = new FitAddon();
  term.loadAddon(fit);
  term.open(wrap);
  const ro = new ResizeObserver(() => { try { fit.fit(); } catch (_) { /* unsichtbar */ } });
  ro.observe(wrap);

  let ws = null;
  const send = (o) => { if (ws && ws.readyState === 1) ws.send(JSON.stringify(o)); };
  term.onData((d) => send({ t: 'i', d }));
  term.onResize(({ cols, rows }) => send({ t: 'r', c: cols, r: rows }));

  function connect() {
    if (ws) { ws.onclose = null; ws.close(); }
    term.reset();
    fit.fit();
    status.textContent = 'verbinde…';
    ws = new WebSocket(wsUrl('/api/term?shell=' + encodeURIComponent(sel.value) + '&c=' + term.cols + '&r=' + term.rows));
    ws.binaryType = 'arraybuffer';
    ws.onopen = () => { status.textContent = 'verbunden'; term.focus(); };
    ws.onmessage = (e) => {
      if (typeof e.data === 'string') {
        let m; try { m = JSON.parse(e.data); } catch (_) { return; }
        if (m.t === 'exit') status.textContent = 'Shell beendet';
        if (m.t === 'error') term.write('\r\n\x1b[31m' + m.s + '\x1b[0m\r\n');
        return;
      }
      term.write(new Uint8Array(e.data));
    };
    ws.onclose = () => { if (status.textContent === 'verbunden') status.textContent = 'getrennt'; };
  }
  if (shells.length) connect();

  return () => { ro.disconnect(); if (ws) { ws.onclose = null; ws.close(); } term.dispose(); };
}
