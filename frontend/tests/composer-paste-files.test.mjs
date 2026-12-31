import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/shell/composerInterface.ts', import.meta.url)), formats: ['es'], fileName: 'composer-interface' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { clipboardFiles } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

// A pasted file's identity is its name, type, size and lastModified; nothing here needs real bytes.
function file(name, type, size, lastModified = 1700000000000) { return { name, type, size, lastModified }; }

// Chromium reports one paste in both clipboardData.items and clipboardData.files, and item.getAsFile() hands
// back a fresh File object each call, so this fake copies too: only identity can tell the two lists apart.
function clipboard({ items = [], files = [] }) {
  return { items: items.map((entry) => ({ kind: 'file', type: entry.type,
    getAsFile: () => (entry === null ? null : { ...entry }) })),
    files: files.map((entry) => ({ ...entry })) };
}

test('a mixed paste of every file type arrives once per file, in clipboard order', () => {
  const png = file('image.png', 'image/png', 2048);
  const zip = file('bundle.zip', 'application/zip', 90000);
  const unnamed = file('scan.bin', '', 12); // an item whose MIME type is empty
  const files = clipboardFiles(clipboard({ items: [png, zip, unnamed], files: [png, zip, unnamed] }));
  assert.deepEqual(files.map((item) => item.name), ['image.png', 'bundle.zip', 'scan.bin']);
});

test('an empty MIME type is an ordinary file, not a reason to drop it', () => {
  assert.deepEqual(clipboardFiles(clipboard({ items: [file('notes', '', 7)], files: [] })).map((item) => item.name), ['notes']);
});

test('a text-only clipboard yields no files, so the field pastes its text', () => {
  const data = clipboard({ items: [], files: [] });
  data.items = [{ kind: 'string', type: 'text/plain', getAsFile: () => null }];
  assert.deepEqual(clipboardFiles(data), []);
});

test('a file only the items list still carries is kept once', () => {
  const png = file('image.png', 'image/png', 2048);
  const extra = file('report.pdf', 'application/pdf', 400);
  assert.deepEqual(clipboardFiles(clipboard({ items: [png], files: [png, extra] })).map((item) => item.name), ['image.png', 'report.pdf']);
  assert.deepEqual(clipboardFiles(clipboard({ items: [{ ...png, getAsFile: () => null }], files: [png] })).map((item) => item.name), ['image.png']);
});

test('two different files that share a name are both attached', () => {
  const shots = clipboardFiles(clipboard({ items: [file('image.png', 'image/png', 1), file('image.png', 'image/png', 2)],
    files: [file('image.png', 'image/png', 1), file('image.png', 'image/png', 2)] }));
  assert.equal(shots.length, 2);
});
