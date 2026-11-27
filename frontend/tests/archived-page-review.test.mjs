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
  // b37e188a8 keeps the standalone Refresh control as the read-it-again affordance (src/control-plane/BoardArchived.tsx:98).
  assert.match(html, /<button type="button" aria-label="Refresh archived jobs">Refresh<\/button>/);
  // ea03785d8 stopped drawing a failed background archive read; the fixture's error text must not appear.
  assert.doesNotMatch(html, /could not be read|temporary failure/);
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

// The project lead's rulings: no unconfirmed/uncertain/unknown stamps, and an option that cannot be used is not shown.
// An archived setup cannot be marked as reviewed until it is unarchived, so its row offers what it can do now.
test('archived setup is one row with Unarchive and Delete, and no unconfirmed or unknown stamp', () => {
  const html = renderArchivedPageReview(false, true);
  const row = html.match(/<li class="boardWork__archivedRow" aria-label="Ollama setup, Ollama setup, interrupted"[\s\S]*?<\/li>/)?.[0] ?? '';
  assert.ok(row, html);
  assert.match(row, /<strong>Ollama setup<\/strong>/);
  assert.match(row, /Last updated <time/);
  assert.match(row, /<button type="button" aria-label="Unarchive Ollama setup">Unarchive<\/button>/);
  assert.match(row, /<button type="button" aria-label="Delete Ollama setup">Delete<\/button>/);
  assert.doesNotMatch(row, /unknown|unconfirmed|uncertain|[Aa]cknowledg|reviewed/);
  assert.doesNotMatch(row, /disabled=""/);
});
