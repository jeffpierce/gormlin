import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

// Until a secure page is proven protected from screen capture, its dialog
// carries nothing the page wrote (the host sends none) and cannot be answered
// blind; once proven, the page's own words and answers come back.
async function load(path, name) {
  const built = await build({ configFile: false, logLevel: 'silent', esbuild: { jsx: 'automatic' },
    build: { write: false, minify: false, lib: { entry: fileURLToPath(new URL(path, import.meta.url)), formats: ['es'], fileName: name } } });
  const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((item) => item.type === 'chunk' && item.isEntry);
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
}
const { renderSecureDialog } = await load('./fixtures/browserSecureDialogPendingRender.tsx', 'browsersecuredialog');

const base = { id: '5', tab_id: 'tab-1', kind: 'prompt', popup: false, reload: false, truncated: false };

test('a secure dialog waiting on protection shows generic words and no answer box', () => {
  const html = renderSecureDialog({ ...base, origin: '', message: '', default_text: '', protection_pending: true });
  assert.ok(html.includes('message is shown once the page is protected from screen capture'), html);
  assert.ok(html.includes('A secure page is waiting for an answer'), html);
  assert.doesNotMatch(html, /<input/);
  assert.match(html, /<button[^>]*disabled=""[^>]*>OK<\/button>/);
});

test('a proven secure dialog shows the page words and can be answered', () => {
  const html = renderSecureDialog({ ...base, origin: 'https://claims.example', message: 'Policy number?', default_text: 'A-1' });
  assert.ok(html.includes('Policy number?'), html);
  assert.ok(html.includes('claims.example says'), html);
  assert.match(html, /<input[^>]*value="A-1"/);
  assert.doesNotMatch(html, /<button[^>]*disabled=""[^>]*>OK<\/button>/);
});

test('only a secure page\'s own dialog text is marked for the secure-text report', () => {
  const shown = renderSecureDialog({ ...base, origin: 'https://claims.example', message: 'Policy number?', default_text: 'A-1', secure: true });
  assert.match(shown, /data-secure-text=""/);
  const waiting = renderSecureDialog({ ...base, origin: '', message: '', default_text: '', protection_pending: true });
  assert.doesNotMatch(waiting, /data-secure-text/);
  const ordinary = renderSecureDialog({ ...base, origin: 'https://shop.example', message: 'Leave?', default_text: '' });
  assert.doesNotMatch(ordinary, /data-secure-text/);
});
