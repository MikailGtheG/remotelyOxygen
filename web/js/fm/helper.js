// Oxygen-Helfer auf diesem PC (ersetzt das ActiveX-Steuerelement von RA): alle Laufwerke dieses PCs als
// linke Seite des Dateitransfers. Der Schlüssel gilt nur für diese Weboberfläche (localStorage je Origin).
import { api } from '../util.js';
import { RemoteFS } from './remote-fs.js';

export const HELPER = 'http://127.0.0.1:16501';
const KEY = 'oxygen.helper.token';

export function helperToken() { try { return localStorage.getItem(KEY) || ''; } catch (_) { return ''; } }
function setToken(t) { try { if (t) localStorage.setItem(KEY, t); else localStorage.removeItem(KEY); } catch (_) { /* egal */ } }

// helperStatus: {present, paired, computer, user, version}; kurze Wartezeit, damit nichts hängt
export async function helperStatus(timeout = 900) {
  const ctrl = new AbortController();
  const timer = setTimeout(() => ctrl.abort(), timeout);
  const token = helperToken();
  try {
    const r = await fetch(HELPER + '/v1/hello', { credentials: 'omit', signal: ctrl.signal, headers: token ? { Authorization: 'Bearer ' + token } : {} });
    if (!r.ok) return { present: false };
    const j = await r.json();
    if (token && !j.paired) setToken(''); // Kopplung am PC aufgehoben
    return { present: true, ...j };
  } catch (_) {
    return { present: false };
  } finally { clearTimeout(timer); }
}

// pairHelper: Der Helfer fragt den Benutzer an diesem PC; erst nach „Ja“ gibt es den Schlüssel.
export async function pairHelper() {
  let r;
  try { r = await fetch(HELPER + '/v1/pair', { method: 'POST', credentials: 'omit' }); }
  catch (_) { throw new Error('Der Oxygen-Helfer auf diesem PC antwortet nicht'); }
  if (!r.ok) throw new Error((await r.text()).trim() || 'Kopplung fehlgeschlagen');
  const j = await r.json();
  setToken(j.token);
  return { present: true, paired: true, computer: j.computer, user: j.user };
}

export function helperFS(st) {
  return new RemoteFS({ base: HELPER, token: helperToken(), kind: 'local', title: 'Lokal – ' + (st.computer || 'Dieser PC') });
}

// reportClient: Rechnername und Windows-Benutzer dieses PCs für die Teilnehmer-Legende des Agenten
export function reportClient(st) {
  if (!st || !st.paired) return Promise.resolve();
  return api('/api/remote/client', { method: 'POST', json: { computer: st.computer || '', user: st.user || '' } }).catch(() => {});
}
