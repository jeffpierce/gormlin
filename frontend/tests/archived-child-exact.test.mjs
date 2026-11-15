import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', resolve: { conditions: ['node'] }, esbuild: { jsx: 'automatic' },
  build: { write: false, minify: false, rollupOptions: { external: (id) => id.startsWith('node:') },
    lib: { entry: fileURLToPath(new URL('./fixtures/archivedChildExact.tsx', import.meta.url)), formats: ['es'], fileName: 'archived-child-exact' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { renderExactChildReview } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

test('older child review has a labeled lookup, status and parent action', () => {
  const html = renderExactChildReview();
  assert.match(html, /<label for="archived-child-review-id">Review an archived child by job ID<\/label>/);
  assert.match(html, /<input[^>]+id="archived-child-review-id"/);
  assert.match(html, /Review child delivery/);
  assert.match(html, /role="status">Child result delivery is unconfirmed/);
  assert.match(html, /Open parent conversation/);
  assert.match(html, /older-child/);
});
