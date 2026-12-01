import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { after, test } from 'node:test';
import { fixture, flushSync, h, makeRows, settle, shutdown, ToolCallRow, vite } from './fixtures/transcriptRowStateHarness.mjs';

const { resultBlocks } = await vite.ssrLoadModule('/src/shell/transcriptModel.ts');
const { createUIEventReporter } = await vite.ssrLoadModule('/src/diagnostic/uiEvent.ts');
const { stateFor } = await vite.ssrLoadModule('/src/state-vocab/index.ts');
after(shutdown);

test('projected tool image is an accessible collapsed thumbnail and reports presentation once across renders', async () => {
  const bytes = new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10]);
  const digest = createHash('sha256').update(bytes).digest('hex');
  const uri = `gormlin-objects://sha256/${digest.slice(0, 2)}/${digest.slice(2, 4)}/${digest}`;
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async () => new Response(bytes, { headers: { 'content-length': String(bytes.length) } });
  const events = [];
  const reporter = createUIEventReporter(async (event) => { events.push(event); return {}; });
  const wireResult = { content: { blocks: [{ type: 'image', uri, media_type: 'image/png', filename: 'capture.png', size: bytes.length }] } };
  const blocks = resultBlocks(wireResult);
  const renderToolCall = (segment, context) => h(ToolCallRow, {
    status: stateFor('completed'), name: segment.toolCall.name, summary: 'Completed', detail: '',
    blocks: segment.toolCall.blocks, rowStateKey: context.rowStateKey, conversationId: context.conversationId,
  });
  const f = fixture(1, renderToolCall);
  try {
    const messages = makeRows(1);
    messages[0].segments = [{ kind: 'tool-call', id: 'call-1', toolCall: { kind: 'live-tool-call', toolCallId: 'call-1', name: 'browser', status: 'done', blocks } }];
    f.show(messages);
    await settle();
    let thumb = document.querySelector('button[aria-label="View full size: browser image 1 of 1: capture.png"]');
    assert.ok(thumb, 'collapsed tool row exposes a named thumbnail button');
    assert.equal(document.querySelector('.toolResultThumbnails').getAttribute('role'), 'group');
    assert.equal(document.querySelector('.toolCallRow__toggle').getAttribute('aria-expanded'), 'false');
    assert.equal(document.querySelector('.toolResultThumbnails img').getAttribute('loading'), 'lazy');
    flushSync(() => thumb.click());
    await settle();
    assert.ok(document.querySelector('[role="dialog"]'), 'thumbnail opens the existing focus-trapped full-size dialog');
    flushSync(() => document.querySelector('.gormlin-modal-close').click());
    assert.equal(document.activeElement, thumb, 'closing returns focus to the thumbnail');
    const image = document.querySelector('.toolResultThumbnails img');
    flushSync(() => image.dispatchEvent(new Event('load')));
    f.show(messages);
    flushSync(() => document.querySelector('.toolResultThumbnails img').dispatchEvent(new Event('load')));
    await settle();
    assert.equal(events.filter((event) => event.event === 'chat.image.presented').length, 1);
    assert.equal(events.find((event) => event.event === 'chat.image.presented')?.fields.source, 'tool');
  } finally {
    reporter.dispose(); globalThis.fetch = originalFetch;
    await f.close();
  }
});

test('generated thumbnail failures retain their full readable message in the collapsed row', async () => {
  const failure = 'The provider rejected image creation because its image quota is exhausted.';
  const block = { kind: 'image', uri: '', mediaType: '', filename: '', size: null,
    generated: { tool: 'image', model: 'model-x', failure: { code: 'quota', message: failure } } };
  const renderToolCall = (segment, context) => h(ToolCallRow, {
    status: stateFor('completed'), name: segment.toolCall.name, summary: 'Completed', detail: '',
    blocks: segment.toolCall.blocks, rowStateKey: context.rowStateKey, conversationId: context.conversationId,
  });
  const events = [];
  const reporter = createUIEventReporter(async (event) => { events.push(event); return {}; });
  const f = fixture(1, renderToolCall);
  try {
    const messages = makeRows(1);
    messages[0].segments = [{ kind: 'tool-call', id: 'call-1', toolCall: { kind: 'live-tool-call', toolCallId: 'call-1', name: 'image', status: 'done', blocks: [block] } }];
    f.show(messages);
    await settle();
    const failureRow = document.querySelector('.toolResultThumbnails .generatedImage__failure');
    assert.ok(failureRow, 'failure is present in the collapsed thumbnail area');
    assert.equal(failureRow.getAttribute('role'), 'alert');
    assert.ok(failureRow.textContent.includes(failure), 'complete failure text remains reachable');
    assert.ok(failureRow.textContent.includes('Image generation failed'), 'a generation failure is named as one');
    await settle();
    // A generation failure is not a display failure: the agent already got the
    // failed tool result, so no 'operator did not see' report is sent
    // (gormlin_bugs:487, imgnotice 330933cba).
    assert.equal(events.filter((event) => event.event === 'chat.image.not_presented').length, 0);
    flushSync(() => document.querySelector('.toolCallRow__toggle').click());
    await settle();
    assert.equal(events.filter((event) => event.event === 'chat.image.not_presented').length, 0,
      'expanding the tool row does not report it either');
  } finally { reporter.dispose(); await f.close(); }
});

test('thumbnail and expanded image share one verified fetch across collapse, expansion, and virtual remount', async () => {
  const bytes = new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10]);
  const digest = createHash('sha256').update(bytes).digest('hex');
  const uri = `gormlin-objects://sha256/${digest.slice(0, 2)}/${digest.slice(2, 4)}/${digest}`;
  const originalFetch = globalThis.fetch;
  let fetches = 0;
  globalThis.fetch = async () => { fetches += 1; return new Response(bytes); };
  const renderToolCall = (segment, context) => h(ToolCallRow, {
    status: stateFor('completed'), name: segment.toolCall.name, summary: 'Completed', detail: '',
    blocks: segment.toolCall.blocks, rowStateKey: context.rowStateKey,
  });
  const f = fixture(100, renderToolCall);
  try {
    const messages = makeRows(100);
    messages[0].segments = [{ kind: 'tool-call', id: 'call-1', toolCall: { kind: 'live-tool-call', toolCallId: 'call-1', name: 'browser', status: 'done',
      blocks: [{ kind: 'image', uri, mediaType: 'image/png', filename: 'capture.png', size: bytes.length }] } }];
    f.show(messages);
    await settle();
    assert.equal(fetches, 1, 'collapsed thumbnail verifies the object once');
    flushSync(() => document.querySelector('.toolCallRow__toggle').click());
    await settle();
    assert.equal(fetches, 1, 'expanded BlockView reuses the thumbnail verification');
    f.scrollAway(); f.scrollToStart();
    await settle();
    assert.equal(fetches, 1, 'virtual-row remount reuses the verified object');
  } finally { globalThis.fetch = originalFetch; await f.close(); }
});

test('several thumbnails have unique labels and show an image overflow count', async () => {
  const bytes = new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10]);
  const digest = createHash('sha256').update(bytes).digest('hex');
  const uri = `gormlin-objects://sha256/${digest.slice(0, 2)}/${digest.slice(2, 4)}/${digest}`;
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async () => new Response(bytes);
  const renderToolCall = (segment, context) => h(ToolCallRow, {
    status: stateFor('completed'), name: segment.toolCall.name, summary: 'Completed', detail: '',
    blocks: segment.toolCall.blocks, rowStateKey: context.rowStateKey,
  });
  const f = fixture(1, renderToolCall);
  try {
    const messages = makeRows(1);
    const blocks = Array.from({ length: 5 }, (_, index) => ({ kind: 'image', uri,
      mediaType: 'image/png', filename: `capture-${index + 1}.png`, size: bytes.length }));
    messages[0].segments = [{ kind: 'tool-call', id: 'call-1', toolCall: { kind: 'live-tool-call', toolCallId: 'call-1', name: 'browser', status: 'done', blocks } }];
    f.show(messages);
    await settle();
    const group = document.querySelector('.toolResultThumbnails');
    assert.equal(group.getAttribute('role'), 'group');
    assert.equal(group.getAttribute('aria-label'), 'browser images');
    const labels = [...group.querySelectorAll('button')].map((button) => button.getAttribute('aria-label'));
    assert.deepEqual(labels, [
      'View full size: browser image 1 of 5: capture-1.png',
      'View full size: browser image 2 of 5: capture-2.png',
      'View full size: browser image 3 of 5: capture-3.png',
    ]);
    assert.equal(new Set(labels).size, 3, 'each visible image has a unique accessible label');
    assert.equal(group.querySelector('.toolResultThumbnails__more')?.textContent, '+2');
  } finally { globalThis.fetch = originalFetch; await f.close(); }
});

// Review of thumbs2 (59a13bcef), F4: generated images ignored the unique label,
// so two generated thumbnails with no revised prompt both read
// 'View full size: Generated image'.
test('several generated thumbnails have unique labels too', async () => {
  const bytes = new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10]);
  const digest = createHash('sha256').update(bytes).digest('hex');
  const uri = `gormlin-objects://sha256/${digest.slice(0, 2)}/${digest.slice(2, 4)}/${digest}`;
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async () => new Response(bytes);
  const renderToolCall = (segment, context) => h(ToolCallRow, {
    status: stateFor('completed'), name: segment.toolCall.name, summary: 'Completed', detail: '',
    blocks: segment.toolCall.blocks, rowStateKey: context.rowStateKey,
  });
  const f = fixture(1, renderToolCall);
  try {
    const messages = makeRows(1);
    const blocks = Array.from({ length: 2 }, () => ({ kind: 'image', uri, mediaType: 'image/png', filename: '', size: bytes.length,
      generated: { tool: 'image', model: 'model-x' } }));
    messages[0].segments = [{ kind: 'tool-call', id: 'call-1', toolCall: { kind: 'live-tool-call', toolCallId: 'call-1', name: 'image', status: 'done', blocks } }];
    f.show(messages);
    await settle();
    const labels = [...document.querySelectorAll('.toolResultThumbnails button')].map((button) => button.getAttribute('aria-label'));
    assert.equal(labels.length, 2, `two generated thumbnail buttons, got ${JSON.stringify(labels)}`);
    assert.equal(new Set(labels).size, 2, `generated thumbnails need unique labels, got ${JSON.stringify(labels)}`);
    assert.ok(labels[0].includes('image 1 of 2') && labels[1].includes('image 2 of 2'), `labels carry the position: ${JSON.stringify(labels)}`);
  } finally { globalThis.fetch = originalFetch; await f.close(); }
});
