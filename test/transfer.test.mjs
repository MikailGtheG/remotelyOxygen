import test from 'node:test';
import assert from 'node:assert/strict';
import { Transfer, planCopy, planSync } from '../web/js/fm/transfer.js';
import { equalBytes } from '../web/js/fm/integrity.js';
import { RemoteFS } from '../web/js/fm/remote-fs.js';

globalThis.location = { host: 'test' };
globalThis.Node = class {
  style = {};
  append() {}
  addEventListener() {}
  close() {}
  remove() {}
  showModal() {}
};
globalThis.document = { body: new Node(), createElement: () => new Node(), createTextNode: String };
const file = (rel, size) => ({ name: rel, path: rel, rel, dir: false, size, mtime: 1 });
function fixture(old, choice) {
  const removed = [];
  const join = (dir, name) => dir + '/' + name;
  const src = {
    kind: 'remote', join,
    tree: async () => [file('x', 5)],
    read: async (_, offset) => ({ stream: new Blob(['ABCDE'.slice(offset)]).stream() }),
    stat: async () => ({ entry: file('x', 5) }),
    remove: async (e, opts) => removed.push([e.path, opts.recursive]),
  };
  const dst = {
    kind: 'local', join, data: old,
    mkdir: async () => false,
    list: async () => ({ entries: [file('x', old.length)] }),
    stat: async () => ({ entry: file('x', dst.data.length) }),
    read: async () => ({ blob: new Blob([dst.data]) }),
    write: async (_, name, stream, opts) => {
      dst.data = dst.data.slice(0, opts.offset) + await new Response(stream).text();
    },
  };
  const tr = new Transfer('test');
  tr.choice = choice;
  const move = async () => tr.run(await planCopy(src, [{ name: 'd', path: 'd', dir: true }], dst, 'local'), { move: { fs: src } });
  return { src, dst, removed, tr, move };
}
test('skipAll inside existing directory leaves both sides alone', async () => {
  const f = fixture('XX', 'skipAll');
  assert.equal((await f.move()).skipped, 1);
  assert.equal(f.dst.data, 'XX');
  assert.deepEqual(f.removed, []);
});
test('wrong prefix cannot be resumed', async () => {
  const f = fixture('XX', 'resumeAll');
  assert.match((await f.move()).failed[0], /Fortsetzen/);
  assert.equal(f.dst.data, 'XX');
  assert.deepEqual(f.removed, []);
});
test('valid resume verifies contents and never removes recursively', async () => {
  const f = fixture('AB', 'resumeAll');
  assert.deepEqual((await f.move()).failed, []);
  assert.equal(f.dst.data, 'ABCDE');
  assert.deepEqual(f.removed, [['d/x', false], ['d', false]]);
});
test('corrupt write keeps source', async () => {
  const f = fixture('ABCDE', 'overwriteAll');
  f.dst.write = async () => { f.dst.data = 'ABCDX'; };
  assert.match((await f.move()).failed[0], /Integrität/);
  assert.deepEqual(f.removed, []);
});
test('changed source is retained', async () => {
  const f = fixture('AB', 'resumeAll');
  f.src.stat = async () => ({ entry: file('x', 6) });
  assert.match((await f.move()).failed[0], /geändert/);
  assert.deepEqual(f.removed, []);
});
test('list errors never imply an empty destination', async () => {
  const f = fixture('XX', 'overwriteAll');
  f.dst.list = async () => { throw new Error('denied'); };
  assert.match((await f.move()).failed[0], /denied/);
  assert.equal(f.dst.data, 'XX');
});
test('replication preserves excess files after a failed transfer', async () => {
  const f = fixture('XX', 'overwriteAll');
  f.dst.tree = async () => [file('other', 2)];
  f.dst.write = async () => { throw new Error('full'); };
  f.dst.remove = async () => f.removed.push('other');
  const { tasks } = await planSync('replicate', f.src, 'a', f.dst, 'b');
  assert.deepEqual(tasks.map(t => t.t), ['file', 'delete']);
  assert.match((await f.tr.run(tasks)).failed[0], /full/);
  assert.deepEqual(f.removed, []);
});
test('equal metadata with divergent content blocks automatic merge', async () => {
  const f = fixture('wrong');
  f.dst.tree = f.src.tree;
  await assert.rejects(planSync('merge', f.src, 'a', f.dst, 'b'), /Inhalte/);
  assert.equal((await planSync('replicate', f.src, 'a', f.dst, 'b')).summary.syncTo, 1);
});
test('incomplete trees block planning', async () => {
  const saved = globalThis.fetch;
  try {
    globalThis.fetch = async () => Response.json({ entries: [], skipped: 1 });
    await assert.rejects(new RemoteFS().tree({ path: '/' }), /Unvollständige/);
  } finally { globalThis.fetch = saved; }
});
test('different stream boundaries, extra bytes and early EOF', async () => {
  const fs = (...chunks) => ({ read: async () => ({ stream: new ReadableStream({
    start(c) { for (const chunk of chunks) c.enqueue(new TextEncoder().encode(chunk)); c.close(); },
  }) }) });
  for (const size of [0, 3, 4, 5]) {
    assert.equal(await equalBytes(fs('A', 'BCD'), '', fs('AB', 'CD'), '', size), size === 4);
  }
});
