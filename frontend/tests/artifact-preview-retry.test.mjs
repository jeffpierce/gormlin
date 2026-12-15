// #63 (Dot pass 2): the preview pane offers Try again after a failed preview request, and an ordinary "still starting"
// or "still being made" answer never counts toward the failure streak that raises a WARN.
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

const digest = 'e'.repeat(64);
const receipt = { schema: 'gormlin.artifact.receipt.v1', id: 'f'.repeat(32), version: 1, title: 'Spec', family: 'pdf', media_type: 'application/pdf',
  filename: 'spec.pdf', language: '', digest, size: 574, uri: `gormlin-objects://sha256/ee/ee/${digest}`, conversation: 'c', author_agent: 'a',
  operation_id: 'op', created_at: '2026-12-08T00:00:00Z' };
const STARTING = { code: 'ERR-PREVIEW-PDF-STARTING', message: 'The PDF viewer is still starting. Try again in a moment, or open or download the file.', cause: 'still starting' };
const WORKING = { code: 'ERR-PREVIEW-WORKING', message: 'This preview is still being made. Try again in a moment, or open or download the file.', cause: 'pdf preview still running' };
const failed = (failure) => ({ ok: false, failure, receipt, kind: 'pdf', pages: [] });
const PAGE = { ok: true, receipt, kind: 'pdf', first_page: 1, page_count: 1, pages: [`gormlin-objects://sha256/ee/ee/${digest}`] };

function client(replies) {
  const fail = () => { throw new Error('not used'); };
  let asked = 0;
  const c = bridgeArtifactClient({ listArtifacts: fail, readArtifact: fail, openArtifactExternal: fail, revealArtifact: fail,
    previewArtifact: async () => replies[Math.min(asked++, replies.length - 1)] });
  return { client: c, asked: () => asked };
}
const retryButton = (host) => [...host.querySelectorAll('button')].find((b) => b.textContent === 'Try again');

test('Try again asks the host again and shows the preview once it is ready', async () => {
  gate.resetRenderFailureGate();
  const host = document.getElementById('root');
  const root = createRoot(host);
  const c = client([failed(STARTING), PAGE]);
  await act(async () => root.render(React.createElement(ArtifactViewer, { receipt, client: c.client })));
  await act(async () => {});
  assert.equal(host.querySelector('[role="alert"]')?.textContent, STARTING.message);
  const button = retryButton(host);
  assert.ok(button, 'the pane offers Try again');
  await act(async () => button.dispatchEvent(new dom.window.MouseEvent('click', { bubbles: true })));
  await act(async () => {});
  assert.equal(c.asked(), 2);
  assert.equal(host.querySelector('[role="alert"]'), null);
  assert.equal(retryButton(host), undefined);
  assert.ok(host.querySelector('img[alt="PDF page 1"]'), 'the preview is shown');
  await act(async () => root.unmount());
  gate.resetRenderFailureGate();
});

async function showMany(failure, times) {
  const host = document.getElementById('root');
  const root = createRoot(host);
  const c = client([failed(failure)]);
  await act(async () => root.render(React.createElement(ArtifactViewer, { receipt, client: c.client })));
  await act(async () => {});
  for (let i = 1; i < times; i++) {
    await act(async () => retryButton(host).dispatchEvent(new dom.window.MouseEvent('click', { bubbles: true })));
    await act(async () => {});
  }
  assert.equal(c.asked(), times);
  await act(async () => root.unmount());
}

for (const [name, failure] of [['still starting', STARTING], ['still being made', WORKING]]) {
  test(`an ordinary ${name} answer, asked again and again, raises no WARN`, async () => {
    gate.resetRenderFailureGate();
    const before = diagnostics.readDiagnosticMetadata().length;
    await showMany(failure, 5);
    const rows = diagnostics.readDiagnosticMetadata().slice(before);
    assert.deepEqual(rows.filter((row) => row.level === 'warn' || row.level === 'error'), []);
    assert.equal(rows.filter((row) => row.kind === 'artifact.preview_pending' && row.level === 'debug').length, 5);
    gate.resetRenderFailureGate();
  });
}

test('a real preview failure, asked again, still raises its WARN once', async () => {
  gate.resetRenderFailureGate();
  const before = diagnostics.readDiagnosticMetadata().length;
  await showMany({ code: 'ERR-PREVIEW-PDF-RENDER', message: 'The PDF renderer failed. You can still open or download the file.', cause: 'render' }, 4);
  const warns = diagnostics.readDiagnosticMetadata().slice(before).filter((row) => row.level === 'warn' && row.kind === 'artifact.render_failed');
  assert.equal(warns.length, 1);
  gate.resetRenderFailureGate();
});
