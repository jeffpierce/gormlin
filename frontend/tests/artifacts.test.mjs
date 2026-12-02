import assert from 'node:assert/strict';
import test, { after } from 'node:test';
import { createIsolatedVite } from './fixtures/isolatedVite.mjs';

const server = await createIsolatedVite();
after(() => server.close());
const types = await server.ssrLoadModule('/src/artifacts/artifactTypes.ts');
const helpers = await server.ssrLoadModule('/src/artifacts/artifactHelpers.ts');
const diagnostics = await server.ssrLoadModule('/src/diagnostic/metadataRing.ts');
const gate = await server.ssrLoadModule('/src/artifacts/artifactFailureGate.ts');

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

test('failed previews are one outage per cause: a debug line each, one WARN with digest, family and size after the third', () => {
  gate.resetRenderFailureGate();
  const before = diagnostics.readDiagnosticMetadata().length;
  assert.match(helpers.artifactFailure(receipt, new Error('decode_failed')), /still download/);
  helpers.artifactFailure(receipt, new Error('decode_failed')); helpers.artifactFailure(receipt, new Error('decode_failed'));
  const events = diagnostics.readDiagnosticMetadata().slice(before).filter((row) => row.kind === 'artifact.render_failed');
  assert.deepEqual(events.map((row) => row.level), ['debug', 'debug', 'debug', 'warn']);
  assert.deepEqual(events[3].fields, { id: 'artifact-1', version: 2, digest, family: 'code', size: 12, surface: 'chat', outage_failures: 3, outage_artifacts: 1, outage_ms: events[3].fields.outage_ms, warned_after: 'failures', cause: 'decode_failed' });
  helpers.artifactFailure(receipt, new Error('decode_failed'));
  assert.equal(diagnostics.readDiagnosticMetadata().slice(before).filter((row) => row.kind === 'artifact.render_failed' && row.level === 'warn').length, 1);
  gate.reportRenderOk({ stage: 'draw', cause: 'decode_failed' });
  assert.equal(diagnostics.readDiagnosticMetadata().slice(before).filter((row) => row.kind === 'artifact.render_recovered').length, 1);
  gate.resetRenderFailureGate();
});

// A preview arriving proves the preview request works, not that its images load: an image outage must reach WARN while previews keep arriving.
test('a preview arriving does not clear an image-load outage, which still reaches WARN; the image loading clears it', () => {
  gate.resetRenderFailureGate();
  const before = diagnostics.readDiagnosticMetadata().length;
  const rows = () => diagnostics.readDiagnosticMetadata().slice(before).filter((row) => row.kind.startsWith('artifact.render_'));
  for (let i = 0; i < 3; i += 1) {
    helpers.artifactFailure(receipt, 'image_load_failed');
    helpers.artifactPreviewArrived(); // the next card's preview JSON arrives between the failures
  }
  assert.deepEqual(rows().map((row) => `${row.level}:${row.kind}`), ['debug:artifact.render_failed', 'debug:artifact.render_failed', 'debug:artifact.render_failed', 'warn:artifact.render_failed']);
  assert.equal(rows()[3].fields.cause, 'image_load_failed');
  helpers.artifactLoaded('slide_image_load_failed'); // another cause loading proves nothing about this one
  assert.equal(rows().filter((row) => row.kind === 'artifact.render_recovered').length, 0);
  helpers.artifactLoaded('image_load_failed');
  const recovered = rows().filter((row) => row.kind === 'artifact.render_recovered');
  assert.equal(recovered.length, 1);
  assert.equal(recovered[0].fields.cause, 'image_load_failed');
  gate.resetRenderFailureGate();
});

test('a preview-request outage is ended by a preview arriving and by nothing else; a list outage by a list', () => {
  gate.resetRenderFailureGate();
  const before = diagnostics.readDiagnosticMetadata().length;
  const recovered = () => diagnostics.readDiagnosticMetadata().slice(before).filter((row) => row.kind === 'artifact.render_recovered').map((row) => row.fields.cause);
  for (let i = 0; i < 3; i += 1) helpers.artifactFailure(receipt, new Error('preview_unavailable'), 'chat', 'preview');
  for (let i = 0; i < 3; i += 1) gate.reportRenderFailure('list_failed', 'shell', { digest: 'unavailable', family: 'all', size: 0 }, 'list');
  helpers.artifactLoaded('preview_unavailable');
  assert.deepEqual(recovered(), []);
  helpers.artifactPreviewArrived();
  assert.deepEqual(recovered(), ['preview_unavailable']);
  gate.reportRenderOk({ stage: 'list' });
  assert.deepEqual(recovered(), ['preview_unavailable', 'list_failed']);
  gate.resetRenderFailureGate();
});