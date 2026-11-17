import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', resolve: { conditions: ['node'] }, esbuild: { jsx: 'automatic' },
  build: { write: false, minify: false, rollupOptions: { external: (id) => id.startsWith('node:') },
    lib: { entry: fileURLToPath(new URL('./fixtures/archivedPageReview.tsx', import.meta.url)), formats: ['es'], fileName: 'archived-page-review' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { renderArchivedPageReview } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

test('partial archive keeps verified jobs and shows no count or bookkeeping notice', () => {
  const html = renderArchivedPageReview();
  assert.doesNotMatch(html, /could not be attributed|verified archived jobs/);
  assert.doesNotMatch(html, /boardWork__count/);
  assert.match(html, /Verified child/);
  assert.match(html, /aria-label="Job files without envelopes"/);
  assert.match(html, /orphan-files/);
});

test('archive pagination keeps its control and a failed read is not drawn while results are preserved', () => {
  const html = renderArchivedPageReview();
  assert.match(html, /<button type="button">Load more archived jobs<\/button>/);
  assert.doesNotMatch(html, /could not be read|Refresh archive/);
  assert.match(html, /Verified child/);
  assert.match(renderArchivedPageReview(true), /<button type="button" disabled="">Loading…<\/button>/);
});

test('exact child lookup and parent action remain available on a partial page', () => {
  const html = renderArchivedPageReview();
  assert.match(html, /<label for="archived-child-review-id">Review an archived child by job ID<\/label>/);
  assert.match(html, /<input[^>]+id="archived-child-review-id"/);
  assert.match(html, /Review child delivery/);
  assert.match(html, /aria-label="Archived child review result"/);
  assert.match(html, /older-child/);
  assert.match(html, /role="status">Child result delivery is unconfirmed\.<\/p>/);
  assert.match(html, /Open parent conversation/);
});

test('archived setup exposes the specific unconfirmed result and separate cleanup warning', () => {
  const html = renderArchivedPageReview(false, true);
  assert.match(html, /result of the earlier pull action for example on localhost is unknown/);
  assert.match(html, /aria-label="Acknowledge unknown setup result for example on localhost"/);
  assert.match(html, /Acknowledging the outcome does not confirm cleanup/);
});
