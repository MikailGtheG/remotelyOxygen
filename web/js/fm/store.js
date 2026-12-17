// Kleiner Schlüssel-Wert-Speicher in IndexedDB (lokale Ordner-Freigaben, Abgleichstand).
let dbp = null;
function db() {
  if (!dbp) {
    dbp = new Promise((resolve, reject) => {
      const r = indexedDB.open('oxygen', 1);
      r.onupgradeneeded = () => r.result.createObjectStore('kv');
      r.onsuccess = () => resolve(r.result);
      r.onerror = () => reject(r.error);
    });
  }
  return dbp;
}
async function tx(mode, fn) {
  const d = await db();
  return new Promise((resolve, reject) => {
    const t = d.transaction('kv', mode);
    const req = fn(t.objectStore('kv'));
    t.oncomplete = () => resolve(req ? req.result : undefined);
    t.onerror = () => reject(t.error);
  });
}
export const kvGet = (k) => tx('readonly', (s) => s.get(k)).catch(() => undefined);
export const kvSet = (k, v) => tx('readwrite', (s) => s.put(v, k)).catch(() => undefined);
export const kvDel = (k) => tx('readwrite', (s) => s.delete(k)).catch(() => undefined);
