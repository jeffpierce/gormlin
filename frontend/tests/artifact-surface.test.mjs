import assert from 'node:assert/strict';
import test, { after } from 'node:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { createIsolatedVite } from './fixtures/isolatedVite.mjs';

const server = await createIsolatedVite();
after(() => server.close());
const types = await server.ssrLoadModule('/src/artifacts/artifactTypes.ts');
const sheet = await server.ssrLoadModule('/src/artifacts/ArtifactSpreadsheet.tsx');
const highlight = await server.ssrLoadModule('/src/artifacts/artifactHighlight.ts');
const bridge = await server.ssrLoadModule('/src/artifacts/bridgeArtifactClient.ts');
const legacy = await server.ssrLoadModule('/src/artifacts/legacyArtifactClient.ts');
const inline = await server.ssrLoadModule('/src/artifacts/ArtifactInline.tsx');
const surface = await server.ssrLoadModule('/src/artifacts/artifactSurface.ts');
const slot = await server.ssrLoadModule('/src/review/BoardReviewSlot.tsx');
const tabs = await server.ssrLoadModule('/src/shell/StageTabBar.tsx');

const digest = 'c'.repeat(64);
const receipt = (family, extra = {}) => ({
  id: 'a'.repeat(32), version: 1, title: `A ${family}`, family, media_type: 'application/octet-stream', filename: `file.${family}`, language: '',
  digest, size: 100, uri: `gormlin-objects://sha256/cc/cc/${digest}`, conversation: 'conv', author_agent: 'a', operation_id: 'op', created_at: '2026-12-01T00:00:00Z', ...extra,
});

test('C families preview in place, B families snippet, the rest are cards; text families open on their own', () => {
  for (const family of ['image', 'svg', 'html', 'mermaid', 'pdf', 'spreadsheet', 'presentation', 'audio', 'video']) assert.equal(types.artifactPresentation(family), 'preview', family);
  for (const family of ['markdown', 'code', 'text']) assert.equal(types.artifactPresentation(family), 'snippet', family);
  for (const family of ['document', 'archive', 'file']) assert.equal(types.artifactPresentation(family), 'card', family);
  for (const family of ['markdown', 'code', 'text', 'document']) assert.equal(types.opensAutomatically(family), true, family);
  for (const family of ['image', 'svg', 'html', 'pdf', 'spreadsheet', 'audio']) assert.equal(types.opensAutomatically(family), false, family);
});

test('spreadsheet columns are lettered A, B, ... Z, AA', () => {
  assert.deepEqual([0, 1, 25, 26, 27, 51, 52, 701, 702].map(sheet.columnLetters), ['A', 'B', 'Z', 'AA', 'AB', 'AZ', 'BA', 'ZZ', 'AAA']);
  const html = renderToStaticMarkup(createElement(sheet.ArtifactSpreadsheet, { compact: false, preview: { kind: 'spreadsheet', sheets: [{ name: 'S', total_rows: 1, total_cols: 3 }], sheet: 'S', row_offset: 0, rows: [['1', '2', '3']], col_count: 3, columns: ['A', 'B', 'C'], truncated: false } }));
  assert.match(html, /<th>A<\/th><th>B<\/th><th>C<\/th>/);
  assert.doesNotMatch(html, /<th>1<\/th><th>2<\/th>/);
});

test('the common code languages are registered, TOML through the ini grammar', () => {
  for (const name of ['bash', 'powershell', 'sql', 'yaml', 'rust', 'c', 'cpp', 'java', 'csharp', 'markdown', 'diff', 'toml', 'ini', 'dockerfile', 'go', 'typescript', 'python']) {
    assert.ok(highlight.hljs.getLanguage(name), name);
  }
  assert.match(highlight.hljs.highlight('[server]\nport = 8080', { language: 'toml' }).value, /hljs-/);
});

function requests(seen) {
  const empty = { pages: [], sheets: [], columns: [], rows: [], notes: [], slides: [], entries: [] };
  return {
    listArtifacts: async () => ({ ok: true, receipts: [], total: 0 }),
    readArtifact: async (id) => ({ ok: true, id, receipts: [receipt('pdf')] }),
    previewArtifact: async (query) => { seen.push(query); return { ok: true, kind: 'pdf', receipt: receipt('pdf'), cached: false, page_count: 9, first_page: query.page ?? 1, ...empty, pages: ['gormlin-objects://sha256/cc/cc/' + digest] }; },
    openArtifactExternal: async () => ({ ok: true, id: 'x', version: 1 }),
    revealArtifact: async () => ({ ok: true, id: 'x', version: 1 }),
  };
}

test('inline cards ask for inline, the viewer for full with PDF paging, and the page reaches the host', async () => {
  const seen = []; const client = bridge.bridgeArtifactClient(requests(seen));
  await client.preview(receipt('pdf'), { mode: 'inline' });
  await client.preview(receipt('pdf'));
  const paged = await client.preview(receipt('pdf'), { mode: 'full', page: 5 });
  assert.deepEqual(seen.map((query) => [query.mode, query.page]), [['inline', undefined], ['full', undefined], ['full', 5]]);
  assert.equal(paged.first_page, 5);
  assert.equal(paged.page_count, 9);
});

test('downloads use the owned-object download URL in the app and the LAN view', () => {
  const client = bridge.bridgeArtifactClient(requests([]));
  const file = receipt('pdf', { filename: 'Q3 report.pdf' });
  assert.equal(client.downloadHref(file), `https://gormlin-objects/sha256/cc/cc/${digest}?download=1&filename=Q3+report.pdf`);
  globalThis.location = new URL('http://192.168.1.5:7777/');
  try { assert.equal(client.downloadHref(file), `http://192.168.1.5:7777/lan/objects/sha256/cc/cc/${digest}?download=1&filename=Q3+report.pdf`); }
  finally { delete globalThis.location; }
});

test('a legacy result draws from its own content when the host cannot preview it', async () => {
  const failing = { ...bridge.bridgeArtifactClient(requests([])), preview: async () => { throw new Error('ERR-PREVIEW-OBJECT-GONE'); } };
  const wrapped = legacy.withLegacyContent(failing, receipt('html'), '<p>hi</p>');
  assert.deepEqual({ ...(await wrapped.preview(receipt('html'))) }, { kind: 'object', uri: receipt('html').uri, source: '<p>hi</p>' });
  const md = legacy.withLegacyContent(failing, receipt('markdown'), '# hi');
  assert.equal((await md.preview(receipt('markdown'))).text, '# hi');
  await assert.rejects(wrapped.preview(receipt('html', { id: 'b'.repeat(32) })));
});

test('a document is a title card with its actions and no preview to load; a snippet family waits for its preview', () => {
  const client = bridge.bridgeArtifactClient(requests([]));
  const card = renderToStaticMarkup(createElement(inline.ArtifactInline, { receipt: receipt('document'), client, onOpen() {} }));
  assert.match(card, /A document/); assert.match(card, />Open</); assert.match(card, />Download</); assert.doesNotMatch(card, /Loading preview/);
  const snippet = renderToStaticMarkup(createElement(inline.ArtifactInline, { receipt: receipt('markdown'), client, onOpen() {} }));
  assert.match(snippet, /Loading preview/);
});

test('the Artifacts tab sits beside Board, Browser and Jobs and carries the new-artifact badge', () => {
  const html = renderToStaticMarkup(createElement(tabs.StageTabBar, { stageTab: 'board', onSelect() {}, artifactsBadge: 2 }));
  const order = ['Board', 'Browser', 'Jobs', 'Artifacts'].map((label) => html.indexOf(`title="${label}"`));
  assert.ok(order.every((at) => at >= 0), 'every tab is present');
  assert.deepEqual([...order].sort((a, b) => a - b), order, 'Artifacts follows Jobs');
  assert.match(html, /stage-tab__badge[^>]*>2</);
  assert.doesNotMatch(renderToStaticMarkup(createElement(tabs.StageTabBar, { stageTab: 'board', onSelect() {} })), /stage-tab__badge/);
});

const model = (proposal) => ({ proposal, proposals: [], diffs: new Map(), loading: false, leftNotice: null, actionError: '', actions: [], selected: '', readError: '', olderProposalsError: '', stale: false,
  journal: { storageError: '', entries: [] }, requestedFile: null, canApprove: false, canOpenEditor: false, approving: false, openingEditor: false, refresh() {}, select() {} });
const pendingChange = { proposal_id: 'p1', run_id: 'r1', state: 'proposed', intent: 'Rename the widget', created_at: '2026-12-01T00:00:00Z', revision: 1, digest: 'd', repository: 'repo', files: [] };
const shellValue = (selection) => ({ client: bridge.bridgeArtifactClient(requests([])), conversationId: 'conv', selection, revision: 0, boardSlotVisible: true, select() {}, openInTab() {}, registerSlot: () => () => {} });
const selected = { conversationId: 'conv', receipt: receipt('markdown'), cause: 'auto_open_board_slot', nonce: 1 };
const inSlot = (value, proposal) => renderToStaticMarkup(createElement(surface.ArtifactSurfaceContext.Provider, { value }, createElement(slot.BoardReviewSlot, { model: model(proposal) })));

test('with no change pending the Board slot shows the selected artifact instead of "No change to review."', () => {
  const html = inSlot(shellValue(selected), null);
  assert.match(html, /aria-label="Artifact viewer"/);
  assert.doesNotMatch(html, /No change to review/);
});

test('with nothing to show the Board slot keeps its empty line', () => {
  assert.match(inSlot(shellValue(null), null), /No change to review\./);
});

test('a pending change keeps the slot: Change | Artifact tabs, Change selected, its state visible, the artifact not shown', () => {
  const html = inSlot(shellValue(selected), pendingChange);
  assert.match(html, /role="tab" aria-selected="true">Change/);
  assert.match(html, /role="tab" aria-selected="false">Artifact/);
  assert.match(html, /proposed/);
  assert.match(html, /aria-label="Changeset review"/);
  assert.doesNotMatch(html, /aria-label="Artifact viewer"/);
});
