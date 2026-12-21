// Chat mit dem Benutzer am Rechner (wie der Chat von RA). Eine Verbindung je Browserfenster liefert neue
// Nachrichten und Lesebestätigungen sofort; Seite „Dialog“ und Seitenleiste der Fernsteuerung zeigen
// denselben Verlauf.
import { api, h, state, toast, wsUrl } from './util.js';
import { icon } from './icons.js';

const MAX = 2000;
const SEEN_KEY = 'oxygen.chat.seen';

const store = {
  msgs: [], readLocal: 0, localUser: '', window: false, last: 0,
  seen: Number(sessionStorage.getItem(SEEN_KEY) || 0), // bis hierhin hat dieses Fenster Antworten gesehen
  ws: null, alive: false, listeners: new Set(), visible: 0,
};

const unread = () => store.msgs.filter((m) => m.side === 'local' && m.id > store.seen).length;
function emit() { for (const f of store.listeners) f(); badge(); }

// Zähler am Menüpunkt „Dialog“ und im Fenstertitel
const baseTitle = document.title;
function badge() {
  const n = unread();
  document.title = n ? '(' + n + ') ' + baseTitle : baseTitle;
  const a = document.querySelector('#nav [data-view="dialog"]');
  if (!a) return;
  let b = a.querySelector('.nbadge');
  if (!n) { if (b) b.remove(); return; }
  if (!b) { b = h('span', { class: 'nbadge', 'aria-label': 'ungelesene Antworten' }); a.append(b); }
  b.textContent = n > 99 ? '99+' : String(n);
}

function merge(st) {
  const known = new Set(store.msgs.map((m) => m.id));
  const fresh = (st.msgs || []).filter((m) => !known.has(m.id));
  store.msgs.push(...fresh);
  if (store.msgs.length > 500) store.msgs.splice(0, store.msgs.length - 500);
  store.readLocal = st.readLocal || 0;
  store.localUser = st.localUser || '';
  store.window = !!st.window;
  if (store.msgs.length) store.last = store.msgs[store.msgs.length - 1].id;
  // Hinweis, wenn eine Antwort kommt und gerade kein Chat sichtbar ist
  const replies = fresh.filter((m) => m.side === 'local' && m.id > store.seen);
  if (replies.length && store.visible) markSeen();
  else if (replies.length && store.started) {
    const m = replies[replies.length - 1];
    toast('Antwort von ' + (m.from || 'Benutzer am Rechner') + ': ' + (m.text.length > 80 ? m.text.slice(0, 80) + ' …' : m.text));
  }
  store.started = true;
  emit();
}

function markSeen() {
  if (store.last > store.seen) {
    store.seen = store.last;
    try { sessionStorage.setItem(SEEN_KEY, String(store.seen)); } catch (_) { /* egal */ }
    emit(); // Zähler an allen Knöpfen aktualisieren (erneuter Aufruf ändert nichts mehr)
  }
}

// startChat: nach der Anmeldung einmal aufrufen; hält die Verbindung und verbindet neu.
export function startChat() {
  if (store.alive) return;
  store.alive = true;
  const connect = () => {
    if (!store.alive) return;
    const ws = new WebSocket(wsUrl('/api/chat/ws?since=' + store.last));
    store.ws = ws;
    ws.onmessage = (e) => {
      let m; try { m = JSON.parse(e.data); } catch (_) { return; }
      if (m.t === 'chat' && m.state) merge(m.state);
    };
    ws.onclose = () => { if (store.ws === ws) store.ws = null; setTimeout(connect, 3000); };
  };
  connect();
}

export function stopChat() {
  store.alive = false;
  if (store.ws) { const w = store.ws; store.ws = null; w.onclose = null; w.close(); }
  store.msgs = []; store.last = 0; store.started = false;
  badge();
}

async function send(text) {
  const m = await api('/api/chat', { method: 'POST', json: { text } });
  merge({ msgs: [m], readLocal: store.readLocal, localUser: store.localUser, window: store.window });
  return m;
}

// watchUnread: meldet die Zahl ungelesener Antworten (für Knöpfe mit Zähler).
export function watchUnread(fn) {
  const f = () => fn(unread());
  store.listeners.add(f);
  f();
  return () => store.listeners.delete(f);
}

// ------------------------------------------------------------------ Darstellung

const time = (t) => new Date(t).toLocaleTimeString('de-DE', { hour: '2-digit', minute: '2-digit' });
function dayLabel(t) {
  const d = new Date(t), today = new Date();
  const y = new Date(today); y.setDate(today.getDate() - 1);
  if (d.toDateString() === today.toDateString()) return 'Heute';
  if (d.toDateString() === y.toDateString()) return 'Gestern';
  return d.toLocaleDateString('de-DE', { weekday: 'long', day: 'numeric', month: 'long' });
}

// chatPanel: Verlauf und Eingabe. compact = Seitenleiste in der Fernsteuerung.
export function chatPanel(parent, { compact = false } = {}) {
  const list = h('ol', { class: 'cl', role: 'log', 'aria-live': 'polite', 'aria-label': 'Chatverlauf' });
  const empty = h('div', { class: 'cl-empty' }, icon('chat'), h('b', {}, 'Noch keine Nachrichten'),
    h('span', {}, 'Ihre Nachricht öffnet am Rechner ein Chatfenster. Der Benutzer kann dort direkt antworten.'));
  const ta = h('textarea', { rows: '1', maxlength: String(MAX), placeholder: 'Nachricht an den Benutzer am Rechner', 'aria-label': 'Nachricht' });
  const count = h('span', { class: 'cl-count hidden' });
  const btn = h('button', { class: 'primary', disabled: true, title: 'Senden (Eingabe)' }, icon('send'), compact ? null : 'Senden');
  const hint = h('div', { class: 'cl-hint' });
  const form = h('div', { class: 'cl-compose' }, ta, btn);
  const root = h('div', { class: 'chatbox' + (compact ? ' compact' : '') }, list, empty, h('div', { class: 'cl-foot' }, form, h('div', { class: 'cl-meta' }, hint, count)));
  parent.append(root);

  const grow = () => {
    ta.style.height = 'auto';
    ta.style.height = Math.min(ta.scrollHeight, 6 * 21 + 14) + 'px';
    const n = ta.value.length;
    count.textContent = n + ' / ' + MAX;
    count.classList.toggle('hidden', n < MAX - 200);
    btn.disabled = !ta.value.trim();
  };
  ta.addEventListener('input', grow);
  ta.addEventListener('keydown', (e) => {
    if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); submit(); }
  });
  btn.addEventListener('click', submit);
  async function submit() {
    const text = ta.value.trim();
    if (!text || btn.disabled) return;
    btn.disabled = true;
    try {
      await send(text);
      ta.value = '';
      grow();
    } catch (e) { toast(e.message || 'Nachricht nicht gesendet', true); btn.disabled = false; }
    ta.focus();
  }

  let firstUnread = 0;
  function render() {
    const atBottom = list.scrollHeight - list.scrollTop - list.clientHeight < 40;
    empty.classList.toggle('hidden', store.msgs.length > 0);
    const rows = [];
    let day = '', prev = null;
    const lastMine = [...store.msgs].reverse().find((m) => m.side === 'remote' && state.me && (m.peer ? m.peer === state.me.chatPeer : m.from === state.me.name));
    for (const m of store.msgs) {
      const d = dayLabel(m.time);
      if (d !== day) { rows.push(h('li', { class: 'cl-day' }, h('span', {}, d))); day = d; prev = null; }
      if (m.id === firstUnread) rows.push(h('li', { class: 'cl-new' }, h('span', {}, 'Neue Nachrichten')));
      if (m.side === 'system') { rows.push(h('li', { class: 'cl-sys' }, m.text + ' · ' + time(m.time))); prev = null; continue; }
      const mine = m.side === 'remote' && state.me && (m.peer ? m.peer === state.me.chatPeer : m.from === state.me.name);
      // Aufeinanderfolgende Nachrichten desselben Absenders innerhalb von 5 Minuten zusammenfassen
      const grouped = prev && prev.side === m.side && prev.peer === m.peer && prev.from === m.from && new Date(m.time) - new Date(prev.time) < 5 * 60000;
      const who = mine ? 'Sie' : m.side === 'local' ? (m.from || 'Benutzer am Rechner') + ' (am Rechner)' : m.from;
      const li = h('li', { class: 'cl-msg ' + (mine ? 'mine' : m.side === 'local' ? 'local' : 'other') + (grouped ? ' grouped' : '') },
        grouped ? null : h('div', { class: 'cl-who' }, h('b', {}, who), h('time', { datetime: m.time }, time(m.time))),
        h('div', { class: 'cl-text' }, m.text));
      if (m === lastMine) {
        const read = store.readLocal >= m.id;
        li.append(h('div', { class: 'cl-state' + (read ? ' read' : '') }, read ? 'Gelesen' : store.window ? 'Zugestellt' : 'Als Hinweis angezeigt'));
      }
      rows.push(li);
      prev = m;
    }
    list.replaceChildren(...rows);
    if (atBottom || !render.done) list.scrollTop = list.scrollHeight;
    render.done = true;
    hint.textContent = store.window
      ? (store.localUser ? 'Am Rechner angemeldet: ' + store.localUser : 'Chatfenster am Rechner bereit')
      : 'Am Rechner erscheint die Nachricht als Hinweis; Antworten sind dort nicht möglich.';
  }
  const onChange = () => { render(); if (root.isConnected && !document.hidden) markSeen(); };
  firstUnread = (store.msgs.find((m) => m.side === 'local' && m.id > store.seen) || {}).id || 0;
  store.listeners.add(onChange);
  store.visible++;
  render();
  markSeen();
  grow();
  if (!compact) ta.focus();
  return () => { store.listeners.delete(onChange); store.visible--; root.remove(); };
}
