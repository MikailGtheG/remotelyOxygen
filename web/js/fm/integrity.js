// Exakter Vergleich mit begrenztem Speicher, auch bei verschiedenen Stream-Blockgrößen.
export async function equalBytes(a, ap, b, bp, size, signal, prefix = false) {
  if (!Number.isSafeInteger(size) || size < 0) throw new Error('Ungültige Dateigröße');
  const readers = [];
  try {
    for (const [fs, path] of [[a, ap], [b, bp]]) {
      const file = await fs.read(path, 0, signal);
      readers.push((file.blob ? file.blob.stream() : file.stream).getReader());
    }
    const chunks = [new Uint8Array(), new Uint8Array()];
    let remaining = size;
    while (remaining) {
      signal?.throwIfAborted();
      for (let i = 0; i < 2; i++) {
        while (!chunks[i].length) {
          const { value, done } = await readers[i].read();
          if (done) return false;
          chunks[i] = value;
        }
      }
      const n = Math.min(remaining, chunks[0].length, chunks[1].length);
      for (let i = 0; i < n; i++) if (chunks[0][i] !== chunks[1][i]) return false;
      chunks[0] = chunks[0].subarray(n);
      chunks[1] = chunks[1].subarray(n);
      remaining -= n;
    }
    // Nur die Quelle darf beim Fortsetzen länger sein.
    for (let i = prefix ? 1 : 0; i < 2; i++) {
      if (chunks[i].length || !(await readers[i].read()).done) return false;
    }
    return true;
  } finally {
    await Promise.allSettled(readers.map((r) => r.cancel()));
  }
}

export async function checkEntry(fs, path, expected) {
  const entry = (await fs.stat(path))?.entry;
  if (!entry || entry.dir !== expected.dir || (!entry.dir &&
      (entry.size !== expected.size || entry.mtime !== expected.mtime))) {
    throw new Error('Eintrag wurde zwischenzeitlich geändert: ' + path);
  }
}
