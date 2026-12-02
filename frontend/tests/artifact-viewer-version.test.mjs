import assert from 'node:assert/strict';
import test, { after } from 'node:test';
import { JSDOM } from 'jsdom';
import { createIsolatedVite } from './fixtures/isolatedVite.mjs';

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'http://localhost/' });
for (const key of ['window', 'document', 'navigator']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : dom.window[key] });
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true;

const server = await createIsolatedVite();
after(async () => { try { await server.close(); } finally { dom.window.close(); } });
const { act, createElement } = await import('react');
const { createRoot } = await import('react-dom/client');
const { ArtifactViewer } = await server.ssrLoadModule('/src/artifacts/ArtifactViewer.tsx');
const diagnostics = await server.ssrLoadModule('/src/diagnostic/metadataRing.ts');

test('failed version switches each name the requested version and leave the current artifact visible', async () => {
  const digest = 'a'.repeat(64);
  const receipt = {
    id: 'b'.repeat(32), version: 4, title: 'Current artifact', family: 'text', media_type: 'text/plain',
    filename: 'file.txt', language: '', digest, size: 12, uri: `gormlin-objects://sha256/aa/aa/${digest}`,
    conversation: 'c', author_agent: 'a', operation_id: 'op', created_at: '2026-12-01T00:00:00Z',
  };
  const reads = [];
  const client = {
    read: async (id, version) => { reads.push([id, version]); return null; },
    preview: async () => ({ kind: 'text', text: 'Current text', truncated: false, language: '' }),
    downloadHref: () => '#download',
  };
  const host = document.getElementById('root');
  const root = createRoot(host);
  try {
    await act(async () => { root.render(createElement(ArtifactViewer, { receipt, client })); });
    const picker = host.querySelector('select[aria-label="Artifact version"]');
    assert.equal(picker.value, '4');
    const before = diagnostics.readDiagnosticMetadata().length;
    for (const version of ['2', '3', '2']) {
      await act(async () => {
        picker.value = version;
        picker.dispatchEvent(new dom.window.Event('change', { bubbles: true }));
      });
      assert.equal(picker.value, '4');
      assert.match(host.querySelector('[role="alert"]').textContent, /can still download/);
      assert.match(host.textContent, /Current text/);
    }
    assert.deepEqual(reads, [2, 3, 2].map((version) => [receipt.id, version]));
    const events = diagnostics.readDiagnosticMetadata().slice(before).filter((row) => row.kind === 'artifact.render_failed');
    assert.deepEqual(events.map((row) => [row.level, row.fields.cause, row.fields.version]), [
      ['error', 'receipt_invalid', 2], ['error', 'receipt_invalid', 3],
    ]);
  } finally {
    await act(async () => { root.unmount(); });
  }
});
