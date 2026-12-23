// Bildschirm als Canvas: Der Agent schickt nur geänderte Ausschnitte (Format siehe internal/remote/tiles.go).
// Nach außen verhält sich die Canvas wie ein Bild (naturalWidth, „load“, „error“).
export function tileScreen(label) {
  const c = document.createElement('canvas');
  c.className = 'screen';
  c.tabIndex = 0;
  c.width = c.height = 0;
  c.setAttribute('role', 'img');
  c.setAttribute('aria-label', label);
  const g = c.getContext('2d', { alpha: false });
  let seen = false, abort = null, announced = false;
  Object.defineProperty(c, 'naturalWidth', { get: () => (seen ? c.width : 0) });
  Object.defineProperty(c, 'naturalHeight', { get: () => (seen ? c.height : 0) });

  async function frame(data, signal) {
    const v = new DataView(data.buffer, data.byteOffset, data.byteLength);
    const w = v.getUint16(0), hh = v.getUint16(2), n = v.getUint16(4);
    const parts = [];
    for (let i = 0, at = 6; i < n; i++) {
      const x = v.getUint16(at), y = v.getUint16(at + 2), len = v.getUint32(at + 4);
      parts.push({ x, y, jpeg: new Blob([data.subarray(at + 8, at + 8 + len)], { type: 'image/jpeg' }) });
      at += 8 + len;
    }
    // erst alles dekodieren, dann in einem Zug zeichnen: kein halb aktualisiertes Bild
    const bitmaps = await Promise.all(parts.map((p) => createImageBitmap(p.jpeg)));
    if (signal.aborted) return;
    if (n && (c.width !== w || c.height !== hh)) { c.width = w; c.height = hh; }
    bitmaps.forEach((b, i) => { g.drawImage(b, parts[i].x, parts[i].y); b.close(); });
    if (n) seen = true;
    // „load“ wie bei einem Bild nur einmal je Verbindung, sonst verschwände das stehende Bild bei der Übergabe
    if (seen && !announced) { announced = true; c.dispatchEvent(new Event('load')); }
  }

  async function run(url, signal) {
    const res = await fetch(url, { signal, cache: 'no-store' });
    if (!res.ok) throw new Error('HTTP ' + res.status);
    const reader = res.body.getReader();
    let buf = new Uint8Array(1 << 16), used = 0;
    for (;;) {
      const { done, value } = await reader.read();
      if (done) throw new Error('Bildstrom beendet');
      if (used + value.length > buf.length) {
        const bigger = new Uint8Array(Math.max(buf.length * 2, used + value.length));
        bigger.set(buf.subarray(0, used));
        buf = bigger;
      }
      buf.set(value, used);
      used += value.length;
      let at = 0;
      while (used - at >= 4) {
        const len = new DataView(buf.buffer, at).getUint32(0);
        if (used - at - 4 < len) break;
        await frame(buf.subarray(at + 4, at + 4 + len), signal);
        at += 4 + len;
      }
      if (at) { buf.copyWithin(0, at, used); used -= at; }
    }
  }

  c.open = (url) => {
    c.close();
    const a = (abort = new AbortController());
    c.dataset.src = url;
    announced = false;
    run(url, a.signal).catch(() => { if (!a.signal.aborted) c.dispatchEvent(new Event('error')); });
  };
  c.close = () => { if (abort) abort.abort(); abort = null; };
  return c;
}
