// #63 (Dot pass 3): (a) a PDF renderer startup that failed is reported once by the host's startup owner, so its own code
// (ERR-PREVIEW-PDF-STARTUP-FAILED) never enters the frontend failure streak, while a PDF engine failure after startup
// still raises its WARN once. (b) The chat card offers the same Try again as the preview pane, so a first PDF that was
// still starting when its card asked isn't left on "Try again in a moment" with no way to ask.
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
const { ArtifactInline } = await vite.ssrLoadModule('/src/artifacts/ArtifactInline.tsx');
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
const STARTUP_FAILED = { code: 'ERR-PREVIEW-PDF-STARTUP-FAILED', message: "The PDF viewer couldn't start. Open or download the file, or restart Gormlin to try again.", cause: 'wasm compile: bad module' };
const ENGINE = { code: 'ERR-PREVIEW-PDF-ENGINE', message: 'The PDF renderer failed. You can still open or download the file.', cause: 'instance' };
const failed = (failure) => ({ ok: false, failure, receipt, kind: 'pdf', pages: [] });
const PAGE = { ok: true, receipt, kind: 'pdf', first_page: 1, page_count: 1, pages: [`gormlin-objects://sha256/ee/ee/${digest}`] };

function client(replies) {
  const fail = () => { throw new Error('not used'); };
  let asked = 0;
  const c = bridgeArtifactClient({ listArtifacts: fail, readArtifact: fail, openArtifactExternal: fail, revealArtifact: fail,
    previewArtifact: async () => replies[Math.min(asked++, replies.length - 1)], downloadHref: () => null });
  return { client: c, asked: () => asked };
}
const retryButton = (host) => [...host.querySelectorAll('button')].find((b) => b.textContent === 'Try again');
const click = (el) => el.dispatchEvent(new dom.window.MouseEvent('click', { bubbles: true }));

test('the chat card offers Try again after a failed preview and shows the preview once it is ready', async () => {
  gate.resetRenderFailureGate();
  const host = document.getElementById('root');
  const root = createRoot(host);
  const c = client([failed(STARTING), PAGE]);
  await act(async () => root.render(React.createElement(ArtifactInline, { receipt, client: c.client, onOpen: () => {} })));
  await act(async () => {});
  assert.equal(host.querySelector('[role="alert"]')?.textContent, STARTING.message);
  const button = retryButton(host);
  assert.ok(button, 'the card offers Try again');
  await act(async () => click(button));
  await act(async () => {});
  assert.equal(c.asked(), 2);
  assert.equal(host.querySelector('[role="alert"]'), null);
  assert.equal(retryButton(host), undefined);
  assert.ok(host.querySelector('.gormlinArtifact__preview'), 'the preview is shown');
  assert.equal(host.querySelector('[role="status"]'), null, 'no longer loading');
  await act(async () => root.unmount());
  gate.resetRenderFailureGate();
});

async function askMany(component, failure, times) {
  const host = document.getElementById('root');
  const root = createRoot(host);
  const c = client([failed(failure)]);
  await act(async () => root.render(React.createElement(component, { receipt, client: c.client, onOpen: () => {} })));
  await act(async () => {});
  for (let i = 1; i < times; i++) {
    await act(async () => click(retryButton(host)));
    await act(async () => {});
  }
  assert.equal(c.asked(), times);
  await act(async () => root.unmount());
}

for (const [name, component] of [['chat card', ArtifactInline], ['preview pane', ArtifactViewer]]) {
  test(`a failed renderer startup, shown again and again in the ${name}, raises nothing of its own`, async () => {
    gate.resetRenderFailureGate();
    const before = diagnostics.readDiagnosticMetadata().length;
    await askMany(component, STARTUP_FAILED, 5);
    const rows = diagnostics.readDiagnosticMetadata().slice(before);
    assert.deepEqual(rows.filter((row) => row.level === 'warn' || row.level === 'error'), [], 'the host already reported it at ERROR');
    assert.equal(rows.filter((row) => row.kind === 'artifact.render_failed' && row.level === 'debug').length, 5);
    gate.resetRenderFailureGate();
  });
}

test('a PDF engine failure after startup still raises its WARN once', async () => {
  gate.resetRenderFailureGate();
  const before = diagnostics.readDiagnosticMetadata().length;
  await askMany(ArtifactInline, ENGINE, 4);
  const warns = diagnostics.readDiagnosticMetadata().slice(before).filter((row) => row.level === 'warn' && row.kind === 'artifact.render_failed');
  assert.equal(warns.length, 1);
  gate.resetRenderFailureGate();
});
