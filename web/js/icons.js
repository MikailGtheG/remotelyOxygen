// Eigene, schlichte Linien-Icons (24×24) im Stil von Windows 11. Keine fremden Icon-Sätze.
const P = {
  dashboard: 'M4 13a8 8 0 1 1 16 0M12 13l4-4M7 17h10',
  remote: 'M3 5h18v11H3zM8 20h8M12 16v4',
  files: 'M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z',
  share: 'M3 5h18v11H3zM9 20h6M12 8v5M9.5 10.5 12 8l2.5 2.5',
  chat: 'M4 5h16v10H9l-5 4z',
  manage: 'M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8zM12 2v3M12 19v3M2 12h3M19 12h3M5 5l2 2M17 17l2 2M5 19l2-2M17 7l2-2',
  settings: 'M4 7h10M18 7h2M4 17h4M12 17h8M14 5v4M8 15v4',
  server: 'M4 4h16v6H4zM4 14h16v6H4zM8 7h.01M8 17h.01',
  tasks: 'M8 4h8M5 6h14v14H5zM9 11l2 2 4-4M9 17h6',
  perf: 'M3 20h18M6 16l4-5 3 3 5-7',
  security: 'M12 3l8 3v6c0 5-3.5 8-8 9-4.5-1-8-4-8-9V6z',
  prefs: 'M12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6zM19 12a7 7 0 0 0-.1-1.2l2-1.6-2-3.4-2.4 1a7 7 0 0 0-2-1.2L14 3h-4l-.5 2.6a7 7 0 0 0-2 1.2l-2.4-1-2 3.4 2 1.6A7 7 0 0 0 5 12c0 .4 0 .8.1 1.2l-2 1.6 2 3.4 2.4-1a7 7 0 0 0 2 1.2L10 21h4l.5-2.6a7 7 0 0 0 2-1.2l2.4 1 2-3.4-2-1.6c.1-.4.1-.8.1-1.2z',
  info: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM12 11v6M12 7.5v.01',
  logout: 'M15 4h4v16h-4M10 8l-4 4 4 4M6 12h10',
  chevron: 'M9 6l6 6-6 6',
  down: 'M6 9l6 6 6-6',
  terminal: 'M3 5h18v14H3zM7 10l3 2-3 2M12 15h5',
  procs: 'M4 6h16M4 12h16M4 18h10',
  journal: 'M6 3h10l3 3v15H6zM9 9h7M9 13h7M9 17h4',
  lens: 'M10.5 4a6.5 6.5 0 1 0 0 13 6.5 6.5 0 0 0 0-13zM15.5 15.5 21 21M10.5 7.5v6M7.5 10.5h6',
  fit: 'M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5',
  full: 'M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5',
  keys: 'M3 7h18v10H3zM7 11h.01M11 11h.01M15 11h.01M8 14h8',
  cad: 'M12 3l8 3v6c0 5-3.5 8-8 9-4.5-1-8-4-8-9V6zM9 12l2 2 4-4',
  options: 'M5 12h.01M12 12h.01M19 12h.01',
  close: 'M6 6l12 12M18 6 6 18',
  upload: 'M12 16V4M7 9l5-5 5 5M4 20h16',
  folderPlus: 'M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2zM12 10v6M9 13h6',
  refresh: 'M20 12a8 8 0 1 1-2.3-5.7M20 4v5h-5',
  folder: 'M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z',
  file: 'M6 3h8l4 4v14H6zM14 3v4h4',
  drive: 'M4 6h16v12H4zM4 14h16M16 16.5h.01',
  up: 'M12 19V5M6 11l6-6 6 6',
  download: 'M12 4v12M7 11l5 5 5-5M4 20h16',
  text: 'M5 6h14M12 6v13M9 19h6',
  computer: 'M4 5h16v10H4zM9 19h6M12 15v4',
  check: 'M5 12.5l4.5 4.5L19 7.5',
  desktop: 'M3 5h18v11H3zM8 20h8M12 16v4M7 9h4',
  docs: 'M7 3h7l4 4v14H7zM14 3v4h4M10 12h5M10 16h5',
  home: 'M4 11l8-7 8 7M6 9.5V20h12V9.5M10 20v-5h4v5',
  folderLink: 'M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2zM10 15l4-4M11 11h3v3',
  filePlus: 'M6 3h8l4 4v14H6zM14 3v4h4M12 11v6M9 14h6',
  search: 'M10.5 4a6.5 6.5 0 1 0 0 13 6.5 6.5 0 0 0 0-13zM15.5 15.5 21 21',
  goto: 'M4 12h12M12 7l5 5-5 5M20 5v14',
  rename: 'M4 7h9M4 12h6M4 17h5M14 19l7-7-3-3-7 7v3z',
  edit: 'M4 20h4L19 9l-4-4L4 16zM13.5 6.5l4 4',
  trash: 'M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 11v6M14 11v6',
  delete: 'M6 6l12 12M18 6 6 18',
  props: 'M5 4h14v16H5zM9 9h6M9 13h6M9 17h3',
  copy: 'M8 8h11v12H8zM5 16H4V4h12v1',
  move: 'M4 12h14M13 7l5 5-5 5M4 6v12',
  replicate: 'M4 7h12M12 3l4 4-4 4M20 17H8M12 13l-4 4 4 4M20 13v8',
  sync: 'M4 9h14l-4-4M20 15H6l4 4',
  selAll: 'M4 4h16v16H4zM8 12l3 3 5-6',
  selNone: 'M4 4h16v16H4zM9 9l6 6M15 9l-6 6',
  selInvert: 'M4 4h16v16H4zM4 20 20 4M12 4v16',
  selPlus: 'M4 4h16v16H4zM12 8v8M8 12h8',
  selMinus: 'M4 4h16v16H4zM8 12h8',
  save: 'M5 4h11l3 3v13H5zM8 4v5h7V4M8 20v-6h8v6',
};

export function icon(name, cls = '') {
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('class', 'i ' + cls);
  svg.setAttribute('aria-hidden', 'true');
  const p = document.createElementNS('http://www.w3.org/2000/svg', 'path');
  p.setAttribute('d', P[name] || P.info);
  svg.append(p);
  return svg;
}
