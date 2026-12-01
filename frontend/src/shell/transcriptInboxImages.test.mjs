import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { fileURLToPath } from 'node:url';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import React, { act } from 'react';
import { createRoot } from 'react-dom/client';
import reactPlugin from '@vitejs/plugin-react';
import { createServer } from 'vite';

const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jXioAAAAASUVORK5CYII=', 'base64');
const digest = createHash('sha256').update(png).digest('hex');
const uri = 'gormlin-objects://sha256/' + digest.slice(0, 2) + '/' + digest.slice(2, 4) + '/' + digest;
const server = await createServer({ root: fileURLToPath(new URL('../../', import.meta.url)), configFile: false, plugins: [reactPlugin()], server: { middlewareMode: true } });
const { inboxSegment } = await server.ssrLoadModule('/src/shell/transcriptInbox.ts');
const { responseRows, contentRows } = await server.ssrLoadModule('/src/shell/transcriptCanonical.ts');
const { imageURIHash } = await server.ssrLoadModule('/src/shell/imagePresentationReceipt.ts');
const { ChildResultCard } = await server.ssrLoadModule('/src/shell/ChildResultInput.tsx');
const { GeneratedImageView } = await server.ssrLoadModule('/src/shell/GeneratedImageView.tsx');
const { TranscriptRowStateProvider } = await server.ssrLoadModule('/src/shell/TranscriptRowState.tsx');

test('the real child-result inbox envelope renders its nested response image without expanding the card', async () => {
  const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'http://localhost' });
  for (const [key, value] of Object.entries({ window: dom.window, document: dom.window.document, navigator: dom.window.navigator,
    HTMLElement: dom.window.HTMLElement, IS_REACT_ACT_ENVIRONMENT: true })) Object.defineProperty(globalThis, key, { configurable: true, value });
  const originalFetch = globalThis.fetch;
  globalThis.fetch = async () => new Response(png, { status: 200, headers: { 'content-length': String(png.length) } });
  try {
    const responseBlock = { type: 'image', media_type: 'image/jpeg', uri, filename: 'generated-70f79fc4ae27.jpg', size: png.length,
      generated: { tool: 'gemini.inline_data', source_operation_id: '3d99a841992599f516201b5227564027',
        route_type_id: 'RT-GEMINI-API-GENERATE-CONTENT', account_id: '9800f2d6-30dc-4a7c-ac02-630c061a6967',
        model: 'gemini-3.1-flash-image', width: 1408, height: 768 } };
    const envelope = { schema_version: 'gormlin.work.child-result-input.v1', observation: {
      schema_version: 'gormlin.work.child-result.v1', result_id: '920cf199e1c36a60c6360f68ad30b313',
      receipt_id: '6f485cc31eca4ab4cb6103f17f229ad5', result_sequence: 1627, child_work_origin_id: 'a2a3fe69c43478074abfcad6490376e7',
      producer: { kind: 'message.dispatch', resource_id: '07039cf72773f55164cf36944d021f2e',
        principal_id: '8e69feb9209bb0142fbe9fdb002fe57a', standing_agent_id: 'agent:assistant:main',
        conversation_id: 'f97af8e6c260a4026c86d15bd1933899' },
      child: { conversation_id: '3f4bacb3fc4442612fc7aeb9ff6f2fde', standing_agent_id: 'agent:assistant:main',
        head_id: '158ca939512626fac28e2f95bd8725ec', generation: 0 },
      parent: { conversation_id: 'f97af8e6c260a4026c86d15bd1933899', standing_agent_id: 'agent:assistant:main',
        head_id: 'fa12d9b4-f146-4f6c-bc6d-72a8051fd40f', generation: 158 },
      source: { kind: 'provider_result', operation_id: '3d99a841992599f516201b5227564027',
        receipt_id: '015a2b53d5cee3b2a49360096e63f86f' },
      invocation_id: 'ccc3a74512234b112a999db3e1548af2', original_operation_id: '3d99a841992599f516201b5227564027',
      outcome: 'completed', response: { blocks: [responseBlock] }, source_observed_at: '2026-11-30T21:03:17.7383127Z',
      source_digest: '', created_at: '2026-11-30T21:03:18.0582211Z',
      transcript: { delivery: 'final_text_only.v1', elided: true, transcript_bytes: 2418112, transcript_blocks: 2,
        tool_calls: 0, tool_results: 0, reasoning_blocks: 1, text_blocks: 0, other_blocks: 1, delivered_blocks: 1,
        delivered_text_bytes: 0, final_text: 'absent',
        final_text_note: 'The child went idle with all of its subagents and jobs finished, and its last turn had no final text. This is not a successful answer; open the child conversation for its work.',
        full_transcript: { result_id: '920cf199e1c36a60c6360f68ad30b313',
          child_conversation_id: '3f4bacb3fc4442612fc7aeb9ff6f2fde',
          host_query_schema: 'gormlin.conversation.child-result-observation.v1',
          note: 'Full transcript not included; kept unchanged under this result_id and child conversation (operator: Open child conversation; host: query the schema above with include_run).' } },
    } };
    const item = { item_id: 'ddf74f4a725cec4ec2a33d2cca3c8223', origin: 'agent', child_result: {
      kind: 'child_result.v1', result_id: '920cf199e1c36a60c6360f68ad30b313' },
      content: { blocks: [{ type: 'text', text: JSON.stringify(envelope) }] } };
    const segment = inboxSegment(item);
    assert.equal(segment.images.length, 0, 'the bridge projection keeps this nested image inside the JSON text envelope');
    const container = document.getElementById('root');
    const root = createRoot(container);
    await act(async () => root.render(React.createElement(TranscriptRowStateProvider, null,
      React.createElement(ChildResultCard, { declaration: segment.childResult, itemID: segment.itemIDs[0], content: segment.text,
        rowStateKey: 'real-child-result', parentConversationId: 'f97af8e6c260a4026c86d15bd1933899',
        parentMessageId: '181cdad9ca1ce6f8daf27fef1a5fb445' }))));
    await act(async () => new Promise((resolve) => setTimeout(resolve, 0)));
    const image = container.querySelector('img');
    assert.ok(image, 'the child-result image renders without expanding the result card');
    assert.equal(image.getAttribute('alt'), 'Generated image');
    assert.ok(container.querySelector('[data-row-kind="worker"] button[aria-expanded="false"]'), 'the result row remains collapsed');
    await act(async () => root.unmount());

    const tooLarge = { ...responseBlock, size: 33_554_433 };
    const failureItem = { ...item, content: { blocks: [{ type: 'text', text: JSON.stringify({ ...envelope,
      observation: { ...envelope.observation, response: { blocks: [tooLarge] } } }) }] } };
    const failureSegment = inboxSegment(failureItem);
    const failureContainer = document.createElement('div');
    document.body.append(failureContainer);
    const failureRoot = createRoot(failureContainer);
    await act(async () => failureRoot.render(React.createElement(TranscriptRowStateProvider, null,
      React.createElement(ChildResultCard, { declaration: failureSegment.childResult, itemID: failureSegment.itemIDs[0], content: failureSegment.text,
        rowStateKey: 'too-large-child-result', parentConversationId: 'f97af8e6c260a4026c86d15bd1933899',
        parentMessageId: '181cdad9ca1ce6f8daf27fef1a5fb445' }))));
    await act(async () => new Promise((resolve) => setTimeout(resolve, 0)));
    assert.match(failureContainer.querySelector('[role="alert"]')?.textContent ?? '', /Image was not shown to the operator/);
    await act(async () => failureRoot.unmount());
  } finally {
    globalThis.fetch = originalFetch;
    dom.window.close();
    await server.close();
  }
});

test('generation failures keep generation wording and malformed image blocks get a placeholder', async () => {
  const rows = responseRows({ blocks: [{ type: 'image', media_type: 'image/png', uri: '' }] });
  assert.match(rows[0]?.segments.map((segment) => segment.text ?? '').join(' '), /image block missing its name or address/);

  const dom = new JSDOM('<!doctype html><div id="root"></div>');
  for (const [key, value] of Object.entries({ window: dom.window, document: dom.window.document, navigator: dom.window.navigator,
    HTMLElement: dom.window.HTMLElement, IS_REACT_ACT_ENVIRONMENT: true })) Object.defineProperty(globalThis, key, { configurable: true, value });
  const root = createRoot(document.getElementById('root'));
  await act(async () => root.render(React.createElement(GeneratedImageView, { block: { kind: 'image', uri: '', mediaType: 'image/png', filename: '', size: null },
    info: { failure: { code: 'provider_failed', message: 'provider stopped' } }, presentation: { conversationId: 'conv', source: 'generated' } })));
  assert.match(document.querySelector('[role="alert"]')?.textContent ?? '', /Image generation failed: provider stopped/);
  assert.doesNotMatch(document.querySelector('[role="alert"]')?.textContent ?? '', /not shown to the operator/);
  await act(async () => root.unmount());
  dom.window.close();
});

test('an image with a valid address and an empty filename remains an image', () => {
  const rows = responseRows({ blocks: [{ type: 'image', media_type: 'image/png', uri, filename: '', size: png.length }] });
  assert.equal(rows[0]?.segments[0]?.kind, 'image');
  assert.equal(rows[0]?.segments[0]?.block.filename, '');
  const inputRows = contentRows({ blocks: [{ type: 'image', media_type: 'image/png', uri, filename: '', size: png.length }] });
  assert.equal(inputRows[0]?.segments[0]?.kind, 'image');
});

test('non-object image references are reported by hash without exposing their URI', async () => {
  const legacyURI = 'https://example.test/private-image?token=secret';
  const hash = await imageURIHash(legacyURI);
  assert.equal(hash, createHash('sha256').update(legacyURI).digest('hex'));
  assert.doesNotMatch(hash, /secret|private-image/);
});
