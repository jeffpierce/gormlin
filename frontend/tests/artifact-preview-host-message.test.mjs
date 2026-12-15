// #63 (Dot pass 1): a typed preview failure from the host shows the host's own plain sentence in the preview
// pane, such as the PDF viewer still starting, and keeps the code and cause in diagnostics.
import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true, url: 'http://localhost/' });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'MouseEvent', 'navigator', 'MutationObserver']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true;
const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
const React = await import('react');
const { act } = React;
const { createRoot } = await import('react-dom/client');
const { ArtifactViewer } = await vite.ssrLoadModule('/src/artifacts/ArtifactViewer.tsx');
const { bridgeArtifactClient } = await vite.ssrLoadModule('/src/artifacts/bridgeArtifactClient.ts');
const diagnostics = await vite.ssrLoadModule('/src/diagnostic/metadataRing.ts');
const gate = await vite.ssrLoadModule('/src/artifacts/artifactFailureGate.ts');
test.after(() => vite.close());

const digest = 'c'.repeat(64);
const receipt = { schema: 'gormlin.artifact.receipt.v1', id: 'd'.repeat(32), version: 1, title: 'Spec', family: 'pdf', media_type: 'application/pdf',
  filename: 'spec.pdf', language: '', digest, size: 574, uri: `gormlin-objects://sha256/cc/cc/${digest}`, conversation: 'c', author_agent: 'a',
  operation_id: 'op', created_at: '2026-12-08T00:00:00Z' };

const STARTING = { code: 'ERR-PREVIEW-PDF-STARTING', message: 'The PDF viewer is still starting. Try again in a moment, or open or download the file.',
  cause: 'PDF renderer still starting after 20.01s (this request waited 20s; startup limit 3m0s)' };

function client(previewReply) {
  const fail = () => { throw new Error('not used'); };
  return bridgeArtifactClient({ listArtifacts: fail, readArtifact: fail, openArtifactExternal: fail, revealArtifact: fail,
    previewArtifact: async () => previewReply });
}

async function paneText(reply) {
  const host = document.getElementById('root');
  const root = createRoot(host);
  await act(async () => root.render(React.createElement(ArtifactViewer, { receipt, client: client(reply) })));
  await act(async () => {});
  const alert = host.querySelector('[role="alert"]')?.textContent ?? '';
  await act(async () => root.unmount());
  return alert;
}

test('the preview pane shows the host\'s plain sentence for a typed failure, and diagnostics keep its code and cause', async () => {
  gate.resetRenderFailureGate();
  const before = diagnostics.readDiagnosticMetadata().length;
  const alert = await paneText({ ok: false, failure: STARTING, receipt, kind: 'pdf', pages: [] });
  assert.equal(alert, STARTING.message);
  // Still starting is not a failure of its own: one DEBUG line with the code and cause, never an outage row.
  const rows = diagnostics.readDiagnosticMetadata().slice(before).filter((row) => row.kind === 'artifact.preview_pending');
  assert.equal(rows.length, 1);
  assert.equal(rows[0].level, 'debug');
  const row = JSON.stringify(rows[0]);
  assert.ok(row.includes('ERR-PREVIEW-PDF-STARTING'), row);
  assert.ok(row.includes('still starting after 20.01s'), row);
  gate.resetRenderFailureGate();
});

test('a host sentence that does not mention download keeps the download line; an untyped failure keeps the generic line', async () => {
  gate.resetRenderFailureGate();
  assert.equal(await paneText({ ok: false, failure: { code: 'ERR-PREVIEW-DEADLINE', message: 'The preview took too long and was abandoned.', cause: 'pdf exceeded 25s' }, receipt, kind: 'pdf', pages: [] }),
    'The preview took too long and was abandoned. You can still download the file.');
  assert.equal(await paneText({ ok: false, receipt, kind: 'pdf', pages: [] }), 'The preview failed. You can still download the file.');
  gate.resetRenderFailureGate();
});
