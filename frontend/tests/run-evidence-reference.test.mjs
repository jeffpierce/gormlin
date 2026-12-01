import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

test('the artifact reader pages the exact original, and deletion clears content and offers no retry', async () => {
  const dom = new JSDOM('<!doctype html><div id="root"></div>', { pretendToBeVisual: true, url: 'http://localhost/' });
  for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator']) {
    Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : dom.window[key] });
  }
  globalThis.IS_REACT_ACT_ENVIRONMENT = true;
  const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
  const { act, createElement } = await import('react');
  const { createRoot } = await import('react-dom/client');
  const { RunArtifactPreview } = await vite.ssrLoadModule('/src/control-plane/RunArtifactPreview.tsx');
  const { projectRunArtifacts } = await vite.ssrLoadModule('/src/control-plane/runArtifactPresentation.ts');
  const parent = document.getElementById('root');
  const root = createRoot(parent);
  const command = { command_id: 'original', run_id: 'run', snapshot_id: 'snapshot', artifact_id: 'artifact', source_id: 'source', action: 'open' };
  const preview = { command, receipt: { state: 'loaded', transcript_page: { text: 'first page', next_offset: 10, has_more: true } } };
  const requests = [];
  const client = { openRunArtifact: async (request) => {
    requests.push(request);
    return { state: 'deleted' };
  } };
  try {
    await act(async () => { root.render(createElement(RunArtifactPreview, { preview, client, onClose() {} })); });
    assert.equal(parent.querySelector('pre').textContent, 'first page');
    await act(async () => { [...parent.querySelectorAll('button')].find((button) => button.textContent === 'Next evidence page').click(); });
    assert.equal(requests.length, 1);
    assert.equal(requests[0].transcript_offset, 10);
    assert.equal(requests[0].source_id, 'source');
    assert.match(parent.querySelector('[role=status]').textContent, /deleted/);
    assert.equal(parent.querySelector('pre'), null);
    assert.deepEqual([...parent.querySelectorAll('button')].map((button) => button.textContent), ['Close evidence']);

    const file = { artifact_id: 'artifact', group: 'evidence', kind: 'log', location_id: 'loc', path: 'original.jsonl', state: 'deleted', sources: [], action: { kind: 'open', source_id: 'source' } };
    const { model } = projectRunArtifacts({ run_id: 'run', files: [file], issues: [] });
    const row = model.groups.find((group) => group.kind === 'evidence').rows[0];
    assert.equal(row.state.kind, 'deleted');
    assert.equal(row.action, undefined);
  } finally {
    await act(async () => { root.unmount(); });
    await vite.close();
    dom.window.close();
  }
});
