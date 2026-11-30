import { after, test } from 'node:test';
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { fixture, flushSync, h, historyResultExpand, makeRows, settle, shutdown, ToolCallRow, vite } from './fixtures/transcriptRowStateHarness.mjs';

after(shutdown);
const { stateFor } = await vite.ssrLoadModule('/src/state-vocab/index.ts');
const sha = (bytes) => createHash('sha256').update(bytes).digest('hex');
const objectURI = (hash) => `gormlin-objects://sha256/${hash.slice(0, 2)}/${hash.slice(2, 4)}/${hash}`;
const row = (id) => document.querySelector(`[data-transcript-row-id="${id}"]`);

function install(overrides) {
  const saved = {};
  for (const [key, value] of Object.entries(overrides)) { saved[key] = globalThis[key]; globalThis[key] = value; }
  return () => { for (const [key, value] of Object.entries(saved)) globalThis[key] = value; };
}

// ---- blocker 1: thinking disclosures are independent per segment id ----------------------------
const thinkingMessage = (id, ...segmentIds) => ({ id, role: 'assistant',
  segments: segmentIds.map((segmentId) => ({ kind: 'thinking', id: segmentId, text: `reasoning ${segmentId}` })) });
const expandedStates = (id) => [...row(id).querySelectorAll('button[aria-expanded]')].map((b) => b.getAttribute('aria-expanded'));

test('two Thinking segments with distinct ids in one message open and close independently', async () => {
  const f = fixture(100);
  try {
    const messages = makeRows(100);
    messages[0] = thinkingMessage('m0', 'think-a', 'think-b');
    f.show(messages);
    assert.deepEqual(expandedStates('m0'), ['true', 'true'], 'both start at the default (open)');
    flushSync(() => row('m0').querySelectorAll('button[aria-expanded]')[0].click());
    assert.deepEqual(expandedStates('m0'), ['false', 'true'], 'clicking the first leaves the second alone');
    f.scrollAway(); f.scrollToStart();
    assert.deepEqual(expandedStates('m0'), ['false', 'true'], 'each choice survives virtual unmount/remount under its own key');
  } finally { await f.close(); }
});

test('row-state keys cannot collide when ids contain the path separator', async () => {
  const f = fixture(100);
  try {
    const messages = makeRows(100);
    messages[0] = thinkingMessage('a', 'b/c');
    messages[1] = thinkingMessage('a/b', 'c');
    f.show(messages);
    flushSync(() => row('a').querySelector('button[aria-expanded]').click());
    assert.deepEqual([expandedStates('a'), expandedStates('a/b')], [['false'], ['true']]);
  } finally { await f.close(); }
});

// ---- blocker 2: cached tool output belongs to the result it was loaded for -------------------
const toolMessage = (id, toolCall) => ({ id, role: 'assistant', segments: [{ kind: 'tool-call', id: `tool-${id}`, toolCall: {
  kind: 'live-tool-call', toolCallId: 'tc-2', name: 'shell', status: 'done', ...toolCall } }] });
const renderToolCall = (segment, context) => {
  const call = segment.toolCall;
  return h(ToolCallRow, { status: stateFor('completed'), name: call.name, summary: 'Completed', detail: call.result ?? '', toolCallId: call.toolCallId,
    blocks: call.blocks, resultMetadata: call.resultMetadata, originalResult: call.originalResult, historyRef: call.historyRef, rowStateKey: context.rowStateKey });
};
const withTool = (f, toolCall) => { const messages = makeRows(100); messages[2] = toolMessage('m2', toolCall); flushSync(() => f.ref.current.set(messages)); };

test('verified original JSON of replaced result is not shown next to the new result digest', async () => {
  const jsonA = Buffer.from('{"answer":"AAAA-original"}'); const jsonB = Buffer.from('{"answer":"BBBB-original"}');
  const artifact = (bytes) => ({ uri: objectURI(sha(bytes)), sha256: sha(bytes), size: bytes.length, media_type: 'application/json' });
  const fetched = [];
  const restore = install({ fetch: async (url) => { const hit = [jsonA, jsonB].find((bytes) => String(url).includes(sha(bytes)));
    fetched.push(sha(hit ?? Buffer.alloc(0)).slice(0, 6)); return new Response(hit); } });
  const f = fixture(100, renderToolCall);
  try {
    withTool(f, { originalResult: artifact(jsonA) });
    flushSync(() => row('m2').querySelector('.toolCallRow__toggle').click());
    flushSync(() => row('m2').querySelector('.toolCallRow__resultDetails summary').click());
    await settle();
    assert.match(row('m2').querySelector('.toolCallRow__exactOriginal').textContent, /AAAA-original/, 'artifact A verified and shown');
    f.scrollAway();
    withTool(f, { originalResult: artifact(jsonB) }); // withLiveToolCallOutcome replaced the result while the row was unmounted
    f.scrollToStart();
    const identity = row('m2').querySelector('.toolCallRow__resultDetailsBody').textContent;
    assert.ok(identity.includes(sha(jsonB)), 'row shows B\'s SHA-256');
    assert.doesNotMatch(row('m2').querySelector('.toolCallRow__exactOriginal').textContent, /AAAA-original/, "A's verified JSON is never shown for B");
    await settle();
    assert.match(row('m2').querySelector('.toolCallRow__exactOriginal').textContent, /BBBB-original/, 'B is verified on its own and shown');
    assert.deepEqual(fetched, [sha(jsonA).slice(0, 6), sha(jsonB).slice(0, 6)], 'one host fetch per artifact');
  } finally { restore(); await f.close(); }
});

test('loaded full output of one history item is not reused for a different item in the same slot', async () => {
  const pageFor = (text) => ({ items: [{ entries: [{ Response: { blocks: [
    { type: 'tool_use', tool_call: { id: 'tc-2', name: 'shell', arguments: {} } },
    { type: 'tool_result', tool_result: { tool_call_id: 'tc-2', content: { blocks: [{ type: 'text', text }] } } }] } }] }] });
  const reads = [];
  const uninstall = historyResultExpand.installHistoryItemReader(async (ref) => { reads.push(ref.entryId); return pageFor(`FULL-OUTPUT-${ref.entryId}`); });
  const f = fixture(100, renderToolCall);
  const truncated = (entryId, detail) => ({ result: detail, resultMetadata: { history_truncated: true }, historyRef: { conversationId: 'c1', entryId } });
  try {
    withTool(f, truncated('A', 'short A'));
    flushSync(() => row('m2').querySelector('.toolCallRow__toggle').click());
    flushSync(() => [...row('m2').querySelectorAll('button')].find((b) => b.textContent === 'Show full output').click());
    await settle();
    assert.match(row('m2').textContent, /FULL-OUTPUT-A/);
    f.scrollAway();
    withTool(f, truncated('B', 'short B'));
    f.scrollToStart();
    assert.doesNotMatch(row('m2').textContent, /FULL-OUTPUT-A/, "A's loaded output is not shown for B");
    const load = [...row('m2').querySelectorAll('button')].find((b) => b.textContent === 'Show full output');
    assert.ok(load, 'the load-B control is present');
    flushSync(() => load.click()); await settle();
    assert.match(row('m2').textContent, /FULL-OUTPUT-B/);
    assert.deepEqual(reads, ['A', 'B']);
  } finally { uninstall(); await f.close(); }
});

// ---- blocker 3: verified image blobs follow the image's URI + declared metadata ----------------
function imageFixture() {
  const created = []; const revoked = []; const fetched = []; const bytesByHash = new Map();
  const image = (text) => { const bytes = Buffer.from(text); const hash = sha(bytes); bytesByHash.set(hash, bytes);
    return { uri: objectURI(hash), size: bytes.length }; };
  const restoreFetch = install({ fetch: async (url) => { const hash = [...bytesByHash.keys()].find((key) => String(url).includes(key));
    fetched.push(hash.slice(0, 6)); return new Response(bytesByHash.get(hash)); } });
  const savedCreate = URL.createObjectURL; const savedRevoke = URL.revokeObjectURL;
  URL.createObjectURL = () => { const url = `blob:test/${created.length + 1}`; created.push(url); return url; };
  URL.revokeObjectURL = (url) => { revoked.push(url); };
  const imageMessage = (declared) => ({ id: 'm0', role: 'assistant', segments: [{ kind: 'image', id: 'img-0',
    block: { kind: 'image', uri: declared.uri, mediaType: 'image/png', filename: 'a.png', size: declared.size } }] });
  const show = (f, declared) => { const messages = makeRows(100); messages[0] = imageMessage(declared); f.show(messages); };
  const shown = () => [...row('m0').querySelectorAll('img')].map((img) => img.getAttribute('src'));
  return { image, show, shown, created, revoked, fetched, restore() { restoreFetch(); URL.createObjectURL = savedCreate; URL.revokeObjectURL = savedRevoke; } };
}

test('changing the declared byte count for the same URI re-verifies and revokes the old blob', async () => {
  const x = imageFixture(); const f = fixture(100);
  try {
    const a = x.image('image-A-bytes');
    x.show(f, a); await settle();
    assert.deepEqual(x.shown(), ['blob:test/1']);
    x.show(f, { ...a, size: a.size + 1 }); await settle();
    assert.ok(!x.shown().includes('blob:test/1'), 'the metadata-mismatched verification is not reused');
    assert.deepEqual(x.fetched, [sha(Buffer.from('image-A-bytes')).slice(0, 6), sha(Buffer.from('image-A-bytes')).slice(0, 6)], 'verified again against the new declaration');
    assert.deepEqual(x.revoked, ['blob:test/1'], 'old object URL revoked at the replacement');
    assert.match(row('m0').textContent, /Image was truncated|did not match|exceeded/, 'the contradicting declaration fails verification visibly');
  } finally { x.restore(); await f.close(); }
});

test('replacing the image URI revokes the old blob at once and keeps the new one live', async () => {
  const x = imageFixture(); const f = fixture(100);
  try {
    x.show(f, x.image('image-A-bytes')); await settle();
    x.show(f, x.image('image-B-bytes')); await settle();
    assert.deepEqual(x.shown(), ['blob:test/2']);
    assert.deepEqual(x.revoked, ['blob:test/1'], 'A revoked before the transcript is disposed');
    f.scrollAway(); f.scrollToStart();
    assert.deepEqual(x.shown(), ['blob:test/2'], 'a remounted row gets the live URL');
    assert.equal(x.created.length, 2, 'no refetch and no second blob for the unchanged image');
    assert.equal(x.fetched.length, 2);
    assert.deepEqual(x.revoked, ['blob:test/1'], 'the live URL stays unrevoked across remount');
    await f.close();
    assert.deepEqual(x.revoked, ['blob:test/1', 'blob:test/2'], 'disposal still revokes what is left');
  } finally { x.restore(); }
});

test('an unchanged image remounts with its live URL and is not fetched again', async () => {
  const x = imageFixture(); const f = fixture(100);
  try {
    x.show(f, x.image('image-A-bytes')); await settle();
    f.scrollAway(); f.scrollToStart();
    assert.deepEqual(x.shown(), ['blob:test/1']);
    assert.deepEqual([x.fetched.length, x.revoked.length], [1, 0]);
  } finally { x.restore(); await f.close(); }
});

test('an image fetch still in flight for the replaced URI is released when it lands, never shown', async () => {
  const x = imageFixture(); const f = fixture(100);
  try {
    const a = x.image('image-A-bytes'); const b = x.image('image-B-bytes');
    let open; const gate = new Promise((resolve) => { open = resolve; });
    const fastFetch = globalThis.fetch;
    globalThis.fetch = async (url, init) => { if (String(url).includes(a.uri.slice(-64))) await gate; return fastFetch(url, init); };
    x.show(f, a); await settle(4);
    assert.deepEqual(x.created, [], 'A has not landed yet');
    x.show(f, b); await settle();
    assert.deepEqual(x.shown(), ['blob:test/1'], 'B is shown');
    open(); await settle();
    assert.deepEqual(x.shown(), ['blob:test/1'], 'A landing late does not replace B');
    assert.deepEqual(x.revoked, ['blob:test/2'], "A's late blob is revoked, B's is live");
  } finally { x.restore(); await f.close(); }
});

test('a full-output read still pending for replaced result A cannot take the slot from B when both replies land together', async () => {
  const pageFor = (text) => ({ items: [{ entries: [{ Response: { blocks: [
    { type: 'tool_use', tool_call: { id: 'tc-2', name: 'shell', arguments: {} } },
    { type: 'tool_result', tool_result: { tool_call_id: 'tc-2', content: { blocks: [{ type: 'text', text }] } } }] } }] }] });
  const requested = []; const gates = new Map();
  const uninstall = historyResultExpand.installHistoryItemReader((ref) => { requested.push(ref.entryId);
    return new Promise((resolve) => gates.set(ref.entryId, () => resolve(pageFor(`FULL-OUTPUT-${ref.entryId}`)))); });
  const f = fixture(100, renderToolCall);
  const truncated = (entryId, detail) => ({ result: detail, resultMetadata: { history_truncated: true }, historyRef: { conversationId: 'c1', entryId } });
  const loadButton = () => [...row('m2').querySelectorAll('button')].find((b) => b.textContent === 'Show full output');
  try {
    withTool(f, truncated('A', 'short A'));
    flushSync(() => row('m2').querySelector('.toolCallRow__toggle').click());
    flushSync(() => loadButton().click());
    assert.deepEqual(requested, ['A'], "A's read is pending");
    f.scrollAway();
    withTool(f, truncated('B', 'short B')); // A replaced by B while the row was unmounted
    f.scrollToStart();
    flushSync(() => loadButton().click());
    assert.deepEqual(requested, ['A', 'B'], "B's read is pending next to A's");
    gates.get('A')(); gates.get('B')(); // both host replies settle in one turn
    await settle();
    assert.doesNotMatch(row('m2').textContent, /FULL-OUTPUT-A/, "A's output is never shown for B");
    assert.match(row('m2').textContent, /FULL-OUTPUT-B/, "B's own reply is kept");
    assert.equal(loadButton(), undefined, 'no load control is offered once B is loaded');
  } finally { uninstall(); await f.close(); }
});
