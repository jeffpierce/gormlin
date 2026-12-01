import assert from 'node:assert/strict';
import test, { after } from 'node:test';
import { createIsolatedVite } from './fixtures/isolatedVite.mjs';

const server = await createIsolatedVite();
after(() => server.close());
const client = await server.ssrLoadModule('/src/artifacts/bridgeArtifactClient.ts');

const digest = 'b'.repeat(64);
const receipt = {
  schema: 'gormlin.artifact.receipt.v1', id: 'a'.repeat(32), version: 2, title: 'Plan', family: 'pdf', media_type: 'application/pdf',
  filename: 'Q3 report (final).pdf', language: '', digest, size: 10, uri: `gormlin-objects://sha256/bb/bb/${digest}`,
  conversation: 'c', author_agent: 'agent', operation_id: 'op', created_at: '2026-12-01T00:00:00Z',
};
const empty = { pages: [], sheets: [], columns: [], rows: [], notes: [], slides: [], entries: [] };

function requests(overrides) {
  return {
    listArtifacts: async () => ({ ok: true, receipts: [receipt], total: 1 }),
    readArtifact: async () => ({ ok: true, id: receipt.id, receipts: [{ ...receipt, version: 1 }, receipt] }),
    previewArtifact: async () => ({ ok: true, kind: 'file', receipt, cached: false, ...empty }),
    openArtifactExternal: async () => ({ ok: true, id: receipt.id, version: 2 }),
    revealArtifact: async () => ({ ok: true, id: receipt.id, version: 2 }),
    ...overrides,
  };
}

test('download names satisfy the object route and the host keeps real names out of paths', () => {
  assert.equal(client.downloadFileName('Q3 report (final).pdf'), 'Q3 report _final_.pdf');
  assert.equal(client.downloadFileName('..'), 'artifact');
  assert.equal(client.downloadFileName('CON.txt'), '_CON.txt');
  assert.equal(client.downloadFileName('x'.repeat(300)).length, 120);
  assert.equal(client.downloadFileName('trailing. '), 'trailing');
});

test('download href carries the sanitized name on the object route', () => {
  const href = client.bridgeArtifactClient(requests()).downloadHref(receipt);
  const url = new URL(href);
  assert.equal(url.searchParams.get('download'), '1');
  assert.equal(url.searchParams.get('filename'), 'Q3 report _final_.pdf');
  assert.ok(url.pathname.endsWith(`/sha256/bb/bb/${digest}`));
});

test('read picks the requested version and preview maps each wire kind', async () => {
  const api = client.bridgeArtifactClient(requests({
    previewArtifact: async () => ({ ok: true, kind: 'document', receipt, cached: false, ...empty, html: '<p>x</p>', fidelity: 'approximate', notes: ['a'] }),
  }));
  assert.equal((await api.read(receipt.id, 1)).version, 1);
  assert.equal((await api.read(receipt.id)).version, 2);
  const preview = await api.preview(receipt);
  assert.deepEqual(preview, { kind: 'document', html: '<p>x</p>', images: [], fidelity: 'approximate', notes: ['a'] });
});

test('a failed preview throws the host failure with its typed code and cause', async () => {
  const api = client.bridgeArtifactClient(requests({
    previewArtifact: async () => ({ ok: false, kind: 'pdf', receipt, cached: false, ...empty, failure: { code: 'ERR-PREVIEW-PDF-INVALID', message: 'Unreadable.', cause: 'bad xref' } }),
    openArtifactExternal: async () => ({ ok: false, id: receipt.id, version: 2, failure: { code: 'ERR-ARTIFACT-OPEN-BLOCKED', message: 'Blocked.' } }),
  }));
  await assert.rejects(api.preview(receipt), (e) => e.code === 'ERR-PREVIEW-PDF-INVALID' && e.cause_text === 'bad xref' && e.message === 'Unreadable.');
  await assert.rejects(api.openExternal(receipt), (e) => e.code === 'ERR-ARTIFACT-OPEN-BLOCKED');
});
