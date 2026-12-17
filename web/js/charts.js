// Diagramme als SVG (über DOM-APIs erzeugt – kein HTML, kein Inline-Style, CSP-konform).
const NS = 'http://www.w3.org/2000/svg';
const el = (tag, attrs = {}) => {
  const e = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, String(v));
  return e;
};

function path(values, w, h, max, n, close) {
  if (!values.length) return '';
  const step = w / Math.max(1, n - 1);
  const off = (n - values.length) * step; // rechtsbündig: neueste Werte rechts
  let d = '';
  values.forEach((v, i) => {
    const x = off + i * step;
    const y = h - (Math.min(v, max) / max) * (h - 2) - 1;
    d += (i ? 'L' : 'M') + x.toFixed(1) + ' ' + y.toFixed(1);
  });
  if (close) d += 'L' + w + ' ' + h + 'L' + off.toFixed(1) + ' ' + h + 'Z';
  return d;
}

// Mini-Graph in der Navigation: CPU (blau) und Speicher (gelb), 0–100 %.
export function sparkline(svg, samples, n = 120) {
  const w = 120, h = 34;
  svg.replaceChildren(
    el('path', { d: path(samples.map((s) => s.mem), w, h, 100, n, true), fill: 'rgba(255,200,61,.18)', stroke: '#e0a800', 'stroke-width': 1 }),
    el('path', { d: path(samples.map((s) => s.cpu), w, h, 100, n, true), fill: 'rgba(0,160,245,.14)', stroke: '#00a0f5', 'stroke-width': 1.2 }),
  );
}

// Flächendiagramm mit Raster und Achsenbeschriftung.
// series: [{values, cls}], unit: Formatfunktion für die y-Achse, fixedMax: z. B. 100 für Prozent.
export function areaChart(svg, series, { n = 120, fixedMax = 0, unit = (v) => String(v) } = {}) {
  const w = Math.max(320, Math.round(svg.clientWidth || svg.getBoundingClientRect().width || 600)), h = 150, left = 46, top = 6, bottom = 16;
  const ph = h - top - bottom, pw = w - left - 4;
  svg.setAttribute('viewBox', `0 0 ${w} ${h}`);
  svg.setAttribute('preserveAspectRatio', 'none');
  let max = fixedMax;
  if (!max) {
    // runde Schrittweite (1-2-5-Raster) für 4 Abschnitte, z. B. 0/10/20/30/40
    const raw = Math.max(1, ...series.flatMap((s) => s.values)) / 4;
    const p = 10 ** Math.floor(Math.log10(raw));
    max = [1, 2, 5, 10].map((f) => f * p).find((st) => st >= raw) * 4;
  }
  const kids = [];
  for (let i = 0; i <= 4; i++) {
    const y = top + (ph * i) / 4;
    kids.push(el('line', { x1: left, x2: w, y1: y, y2: y, class: 'grid' }));
    const t = el('text', { x: left - 6, y: y + 3, 'text-anchor': 'end' });
    t.textContent = unit(max * (1 - i / 4));
    kids.push(t);
  }
  const g = el('g', { transform: `translate(${left},${top})` });
  for (const s of series) g.append(el('path', { d: path(s.values, pw, ph, max, n, true), class: s.cls }));
  kids.push(g);
  const tl = el('text', { x: left, y: h - 3 }); tl.textContent = '−4 min';
  const tr = el('text', { x: w - 4, y: h - 3, 'text-anchor': 'end' }); tr.textContent = 'jetzt';
  kids.push(tl, tr);
  svg.replaceChildren(...kids);
  return max;
}

export function newSvg(cls) {
  return el('svg', { class: cls });
}
