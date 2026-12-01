import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { test } from 'node:test';
import { fixture, flushSync, h, makeRows, settle, shutdown, ToolCallRow, vite } from './fixtures/transcriptRowStateHarness.mjs';

const { resultBlocks } = await vite.ssrLoadModule('/src/shell/transcriptModel.ts');
const { createUIEventReporter } = await vite.ssrLoadModule('/src/diagnostic/uiEvent.ts');
const { stateFor } = await vite.ssrLoadModule('/src/state-vocab/index.ts');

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
    let thumb = document.querySelector('button[aria-label="View full size: browser capture.png"]');
    assert.ok(thumb, 'collapsed tool row exposes a named thumbnail button');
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
    await f.close(); await shutdown();
  }
});
