import assert from 'node:assert/strict';
import test, { after } from 'node:test';
import { createIsolatedVite } from './fixtures/isolatedVite.mjs';

const server = await createIsolatedVite();
after(() => server.close());
const types = await server.ssrLoadModule('/src/artifacts/artifactTypes.ts');
const helpers = await server.ssrLoadModule('/src/artifacts/artifactHelpers.ts');
const diagnostics = await server.ssrLoadModule('/src/diagnostic/metadataRing.ts');

const digest = 'a'.repeat(64);
const receipt = {
  id: 'artifact-1', version: 2, title: 'Plan', family: 'code', media_type: 'text/plain',
  filename: 'plan.ts', language: 'typescript', digest, size: 12,
  uri: `gormlin-objects://sha256/aa/aa/${digest}`, conversation: 'conversation-1',
  author_agent: 'agent', operation_id: 'operation-1', created_at: '2026-11-30T12:00:00Z',
};

test('family selects the expected preview renderer', () => {
  for (const family of ['image', 'svg', 'html', 'mermaid', 'audio', 'video']) assert.equal(types.artifactPreviewKind(family), 'object');
  for (const family of ['markdown', 'code', 'text']) assert.equal(types.artifactPreviewKind(family), 'text');
  for (const [family, kind] of [['pdf', 'pdf'], ['spreadsheet', 'spreadsheet'], ['document', 'document'], ['presentation', 'presentation'], ['archive', 'archive'], ['file', 'file']]) {
    assert.equal(types.artifactPreviewKind(family), kind);
  }
});

test('receipt parsing accepts the contract shape and rejects malformed input', () => {
  assert.equal(types.parseArtifactReceipt(receipt).digest, digest);
  for (const bad of [null, 4, [], '{not json', { ...receipt, digest: 'bad' }, { ...receipt, size: -1 }, { ...receipt, version: 0 }, { ...receipt, uri: 'file:///tmp/plan.ts' }]) {
    assert.equal(types.parseArtifactReceipt(bad), null);
  }
});

test('spreadsheet paging clamps offsets and bounds the requested window', () => {
  assert.deepEqual(types.spreadsheetPage(25, 10, 100), { offset: 25, limit: 10, end: 35 });
  assert.deepEqual(types.spreadsheetPage(-5, 0, 8), { offset: 0, limit: 1, end: 1 });
  assert.deepEqual(types.spreadsheetPage(99, 20, 8), { offset: 8, limit: 20, end: 8 });
});

test('failed preview records a warning with digest, family and size', () => {
  const before = diagnostics.readDiagnosticMetadata().length;
  assert.match(helpers.artifactFailure(receipt, new Error('decode_failed')), /still download/);
  const event = diagnostics.readDiagnosticMetadata().slice(before).find((row) => row.kind === 'artifact.render_failed');
  assert.ok(event);
  assert.equal(event.level, 'warn');
  assert.deepEqual(event.fields, { id: 'artifact-1', version: 2, digest, family: 'code', size: 12, cause: 'decode_failed', surface: 'chat' });
});
