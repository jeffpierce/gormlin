import assert from 'node:assert/strict';
import test, { after } from 'node:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { createIsolatedVite } from './fixtures/isolatedVite.mjs';

const server = await createIsolatedVite();
after(() => server.close());
const client = await server.ssrLoadModule('/src/artifacts/bridgeArtifactClient.ts');
const content = await server.ssrLoadModule('/src/artifacts/ArtifactContent.tsx');

const digest = 'c'.repeat(64);
const receipt = {
  schema: 'gormlin.artifact.receipt.v1', id: 'd'.repeat(32), version: 1, title: 'Big zip', family: 'archive', media_type: 'application/zip',
  filename: 'big.zip', language: '', digest, size: 10, uri: `gormlin-objects://sha256/cc/cc/${digest}`,
  conversation: 'c', author_agent: 'agent', operation_id: 'op', created_at: '2026-12-01T00:00:00Z',
};
const empty = { pages: [], sheets: [], columns: [], rows: [], notes: [], slides: [] };
const names = (n) => Array.from({ length: n }, (_, i) => ({ name: `dir/file-${i}.txt`, size: i }));

function api(entries, total) {
  return client.bridgeArtifactClient({
    previewArtifact: async () => ({ ok: true, kind: 'archive', receipt, cached: false, ...empty, entries, ...(total === undefined ? {} : { total_entries: total }) }),
  });
}

// The host cuts a listing at 500 (viewer) or 20 (inline) and puts the real count in total_entries.
test('a 3,000-entry zip listed at 500 says it shows 500 of 3,000, not "500 entries"', async () => {
  const preview = await api(names(500), 3000).preview(receipt, { mode: 'full' });
  assert.equal(preview.total_entries, 3000);
  assert.equal(preview.truncated, true);
  const html = renderToStaticMarkup(createElement(content.ArtifactContent, { receipt, preview }));
  assert.match(html, /Showing 500 of 3,000 entries\./);
  assert.doesNotMatch(html, />500 entries</);
});

test('the inline card says 20 of 3,000 entries and lists the 20 it has', async () => {
  const preview = await api(names(20), 3000).preview(receipt, { mode: 'inline' });
  const html = renderToStaticMarkup(createElement(content.ArtifactContent, { receipt, preview, compact: true }));
  assert.match(html, /Showing 20 of 3,000 entries\./);
  assert.equal((html.match(/<li>/g) ?? []).length, 20);
});

test('a complete listing keeps the plain count, and a missing total falls back to what arrived', async () => {
  const whole = await api(names(3), 3).preview(receipt, { mode: 'full' });
  assert.equal(whole.truncated, false);
  assert.match(renderToStaticMarkup(createElement(content.ArtifactContent, { receipt, preview: whole })), /3 entries/);
  const noTotal = await api(names(2)).preview(receipt, { mode: 'full' });
  assert.equal(noTotal.total_entries, 2);
  assert.equal(noTotal.truncated, false);
});
