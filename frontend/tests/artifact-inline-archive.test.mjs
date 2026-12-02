// An archive's chat card lists its first entries (the host's inline preview), keys duplicate entry names apart, and a result
// that names one artifact twice draws one card.
import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true, url: 'http://localhost/' });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator', 'MutationObserver']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true;
const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
const React = await import('react');
const { act } = React;
const { createRoot } = await import('react-dom/client');
const { renderToStaticMarkup } = await import('react-dom/server');
const { ArtifactInline } = await vite.ssrLoadModule('/src/artifacts/ArtifactInline.tsx');
const { ToolResultContent } = await vite.ssrLoadModule('/src/shell/ToolResultContent.tsx');
const { ArtifactSurfaceContext } = await vite.ssrLoadModule('/src/artifacts/artifactSurface.ts');
test.after(() => vite.close());

const digest = 'c'.repeat(64);
const receipt = {
  schema: 'gormlin.artifact.receipt.v1', id: 'd'.repeat(32), version: 1, title: 'Big zip', family: 'archive', media_type: 'application/zip',
  filename: 'big.zip', language: '', digest, size: 10, uri: `gormlin-objects://sha256/cc/cc/${digest}`,
  conversation: 'c', author_agent: 'agent', operation_id: 'op', created_at: '2026-12-01T00:00:00Z',
};
const settle = () => new Promise((resolve) => setTimeout(resolve, 20));

test('an archive card asks the host for the inline listing and says how much of it it shows', async () => {
  const asked = [];
  const entries = Array.from({ length: 20 }, (_, i) => ({ name: `dir/file-${i}.txt`, size: i }));
  const client = { preview: async (r, options) => { asked.push(options.mode); return { kind: 'archive', entries, total_entries: 3000, truncated: true }; }, downloadHref: () => null, openExternal: async () => undefined };
  const host = document.getElementById('root');
  const root = createRoot(host);
  await act(async () => { root.render(React.createElement(ArtifactInline, { receipt, client, onOpen() {} })); await settle(); });
  assert.deepEqual(asked, ['inline']);
  assert.match(host.textContent, /Showing 20 of 3,000 entries\./);
  assert.equal(host.querySelectorAll('.gormlinArtifact__archive li').length, 20);
  await act(async () => { root.unmount(); });
});

test('two archive entries with the same name are both listed, without a duplicate-key warning', async () => {
  const entries = [{ name: 'a/readme.txt', size: 1 }, { name: 'a/readme.txt', size: 2 }, { name: 'b.txt', size: 3 }];
  const client = { preview: async () => ({ kind: 'archive', entries, total_entries: 3, truncated: false }), downloadHref: () => null, openExternal: async () => undefined };
  const errors = [];
  const original = console.error;
  console.error = (...args) => { errors.push(args.map(String).join(' ')); };
  const host = document.getElementById('root');
  const root = createRoot(host);
  try {
    await act(async () => { root.render(React.createElement(ArtifactInline, { receipt, client, onOpen() {} })); await settle(); });
    assert.equal(host.querySelectorAll('.gormlinArtifact__archive li').length, 3);
    await act(async () => { root.unmount(); });
  } finally { console.error = original; }
  assert.deepEqual(errors.filter((line) => /same key|unique "key"/.test(line)), []);
});

test('an expanded tool result that carries the artifact in two blocks draws one card', () => {
  const text = JSON.stringify({ ...receipt, family: 'html' });
  let cards = 0;
  const surface = { client: {}, conversationId: 'c', revision: 0, boardSlotVisible: false, selection: null, select() {}, openInTab() {}, registerSlot: () => () => {}, renderCard: () => { cards += 1; return React.createElement('i', { 'data-card': true }); } };
  const html = renderToStaticMarkup(React.createElement(ArtifactSurfaceContext.Provider, { value: surface },
    React.createElement(ToolResultContent, { toolName: 'artifact', blocks: [{ kind: 'json', text }, { kind: 'text', text }] })));
  assert.equal((html.match(/data-card/g) ?? []).length, 1);
  assert.equal(cards, 1);
});
