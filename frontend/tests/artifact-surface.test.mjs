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
const content = await server.ssrLoadModule('/src/artifacts/ArtifactContent.tsx');
const frameModule = await server.ssrLoadModule('/src/artifacts/artifactFrame.ts');
const toolReceipt = await server.ssrLoadModule('/src/shell/useArtifactToolReceipt.ts');
const clipboard = await server.ssrLoadModule('/src/artifacts/artifactClipboard.ts');
const prefs = await server.ssrLoadModule('/src/artifacts/artifactPreferences.ts');
const toolbar = await server.ssrLoadModule('/src/artifacts/ArtifactToolbar.tsx');
const helpers = await server.ssrLoadModule('/src/artifacts/artifactHelpers.ts');

const digest = 'c'.repeat(64);
const receipt = (family, extra = {}) => ({
  id: 'a'.repeat(32), version: 1, title: `A ${family}`, family, media_type: 'application/octet-stream', filename: `file.${family}`, language: '',
  digest, size: 100, uri: `gormlin-objects://sha256/cc/cc/${digest}`, conversation: 'conv', author_agent: 'a', operation_id: 'op', created_at: '2026-12-01T00:00:00Z', ...extra,
});

test('C families (an archive among them) preview in place, B families snippet, the rest are cards; text families open on their own', () => {
  for (const family of ['image', 'svg', 'html', 'mermaid', 'pdf', 'spreadsheet', 'presentation', 'audio', 'video', 'archive']) assert.equal(types.artifactPresentation(family), 'preview', family);
  for (const family of ['markdown', 'code', 'text']) assert.equal(types.artifactPresentation(family), 'snippet', family);
  for (const family of ['document', 'file']) assert.equal(types.artifactPresentation(family), 'card', family);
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
  const archive = renderToStaticMarkup(createElement(inline.ArtifactInline, { receipt: receipt('archive'), client, onOpen() {} }));
  assert.match(archive, /Loading preview/, 'an archive card waits for its inline listing');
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


test('every artifact iframe carries its own name under the prefix the CEF shell arms its navigation block on', () => {
  assert.equal(frameModule.ARTIFACT_FRAME_PREFIX, 'gormlin-artifact-preview-');
  const names = [];
  for (let i = 0; i < 3; i += 1) {
    const frame = renderToStaticMarkup(createElement(content.Frame, { html: '<p>hi</p>', title: 'T', fail: () => '' }));
    const name = /<iframe[^>]* name="(gormlin-artifact-preview-[0-9a-f]{16})"/.exec(frame)?.[1];
    assert.ok(name, frame); names.push(name);
    assert.match(frame, /sandbox="allow-scripts"/);
  }
  assert.equal(new Set(names).size, 3, 'frames must not share a name, or one blocked navigation would be reported by all');
  const doc = renderToStaticMarkup(createElement(content.ArtifactContent, { receipt: receipt('document'), preview: { kind: 'document', html: '<p>d</p>', images: [], fidelity: 'faithful', notes: [] } }));
  assert.match(doc, /name="gormlin-artifact-preview-[0-9a-f]{16}"/);
});

test('a blocked-navigation event is for exactly the frame it names', () => {
  const mine = frameModule.newArtifactFrameName();
  const event = (detail) => new CustomEvent(frameModule.ARTIFACT_NAVIGATION_BLOCKED, { detail });
  assert.equal(frameModule.blockedForFrame(event({ frame: mine }), mine), true);
  assert.equal(frameModule.blockedForFrame(event({ frame: frameModule.newArtifactFrameName() }), mine), false);
  assert.equal(frameModule.blockedForFrame(event({ frame: '' }), mine), false);
  assert.equal(frameModule.blockedForFrame(event(null), mine), false);
  assert.equal(frameModule.blockedForFrame(new Event(frameModule.ARTIFACT_NAVIGATION_BLOCKED), mine), false);
});
test('an older result with no id is matched to the host record by digest and version, or reported missing', async () => {
  const mine = receipt('svg', { id: 'd'.repeat(32), version: 2 });
  const client = { list: async (query) => { assert.equal(query.conversation, 'conv'); return [receipt('svg'), mine]; } };
  assert.equal(await toolReceipt.findByDigest(client, 'conv', digest, 2), mine);
  await assert.rejects(toolReceipt.findByDigest(client, 'conv', digest, 9), /artifact_record_missing/);
});

test('a legacy result with no host record and no content draws the stored object from its address; one with content draws from it', async () => {
  const stand = receipt('svg', { id: `legacy-${digest.slice(0, 24)}` });
  const never = { ...bridge.bridgeArtifactClient(requests([])), preview: async () => { throw new Error('must not ask the host about a stand-in id'); } };
  const bare = legacy.withLegacyContent(never, stand, undefined);
  assert.deepEqual({ ...(await bare.preview(stand)) }, { kind: 'object', uri: stand.uri });
  const withContent = legacy.withLegacyContent(never, stand, '<svg/>');
  assert.deepEqual({ ...(await withContent.preview(stand)) }, { kind: 'object', uri: stand.uri, source: '<svg/>' });
});
test('the viewer toolbar offers Source for markup, zoom for pictures, page jump for PDFs, Copy table for sheets', () => {
  const client = bridge.bridgeArtifactClient(requests([]));
  const noop = () => undefined;
  const bar = (family, preview) => renderToStaticMarkup(createElement(toolbar.ArtifactToolbar, { receipt: receipt(family), preview, client, zoom: 1, onZoom: noop, page: 1, onPage: noop, source: false, onSource: noop, wrap: false, onWrap: noop, slide: 0, onSlide: noop, onFailure: noop }));
  const svg = bar('svg', { kind: 'object', uri: receipt('svg').uri });
  assert.match(svg, />Source</); assert.match(svg, /aria-label="Zoom in"/);
  assert.match(bar('image', { kind: 'object', uri: receipt('image').uri }), />Copy image</);
  assert.match(bar('pdf', { kind: 'pdf', page_count: 9, first_page: 1, pages: ['x'] }), /Go to page/);
  assert.match(bar('spreadsheet', { kind: 'spreadsheet', sheets: [], sheet: 'S', row_offset: 0, rows: [['a']], col_count: 1, columns: ['A'], truncated: false }), />Copy table</);
  assert.match(bar('markdown', { kind: 'text', text: '# t', truncated: false, language: '' }), />Copy<\/button>/);
  assert.doesNotMatch(bar('code', { kind: 'text', text: 'x', truncated: false, language: 'go' }), />Source</);
});

test('a sheet copies as tab-separated rows, provenance names who, when, which run and which bytes, and auto-open is a stored switch', () => {
  assert.equal(clipboard.sheetAsTSV({ kind: 'spreadsheet', sheets: [], sheet: 'S', row_offset: 0, rows: [['a', 'b\tc'], ['1', 'x\ny']], col_count: 2, columns: ['A', 'B'], truncated: false }), 'a\tb c\n1\tx y');
  const line = helpers.artifactProvenance(receipt('pdf', { author_agent: 'agent:prime:main', operation_id: '2b3c39767e5706037a79baf9922093b5' }));
  assert.match(line, /by prime:main/); assert.match(line, /run 2b3c3976/); assert.match(line, /sha256 cccccccc/);
  const store = new Map();
  globalThis.localStorage = { getItem: (key) => store.get(key) ?? null, setItem: (key, value) => { store.set(key, value); } };
  try {
    assert.equal(prefs.getAutoOpen(), true);
    prefs.setAutoOpen(false); assert.equal(prefs.getAutoOpen(), false);
    prefs.setAutoOpen(true); assert.equal(prefs.getAutoOpen(), true);
  } finally { delete globalThis.localStorage; }
});
test('Copy table says when it copied only the loaded rows of a longer sheet', () => {
  const sheet = (rows, total, truncated) => ({ kind: 'spreadsheet', sheets: [{ name: 'S', total_rows: total, total_cols: 1 }], sheet: 'S', row_offset: 0, rows: rows.map((r) => [r]), col_count: 1, columns: ['A'], truncated });
  assert.equal(clipboard.tableCopied(sheet(['a', 'b'], 2, false)), 'Copied table.');
  assert.match(clipboard.tableCopied(sheet(['a', 'b'], 5000, true)), /Copied only the 2 loaded rows of 5,?000/);
});