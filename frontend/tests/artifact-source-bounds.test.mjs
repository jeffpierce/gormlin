import assert from 'node:assert/strict';
import test, { after } from 'node:test';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { createIsolatedVite } from './fixtures/isolatedVite.mjs';

const server = await createIsolatedVite();
after(() => server.close());
const sourceText = await server.ssrLoadModule('/src/artifacts/artifactSourceText.ts');
const clipboard = await server.ssrLoadModule('/src/artifacts/artifactClipboard.ts');
const sourceView = await server.ssrLoadModule('/src/artifacts/ArtifactSource.tsx');
const content = await server.ssrLoadModule('/src/artifacts/ArtifactContent.tsx');

const digest = 'e'.repeat(64);
const receipt = (family, size = 10) => ({
  schema: 'gormlin.artifact.receipt.v1', id: 'f'.repeat(32), version: 1, title: 'T', family, media_type: 'text/plain',
  filename: 'f.txt', language: '', digest, size, uri: `gormlin-objects://sha256/ee/ee/${digest}`,
  conversation: 'c', author_agent: 'agent', operation_id: 'op', created_at: '2026-12-01T00:00:00Z',
});

/** A fetch that answers 200 with `total` bytes in 64 KiB chunks, ignoring Range, and counts what it was asked to hand out. */
function bigBody(total) {
  const state = { pulled: 0, cancelled: false, headers: undefined };
  const chunk = 64 * 1024;
  const fetcher = async (_url, init) => {
    state.headers = init?.headers;
    let sent = 0;
    const body = new ReadableStream({
      pull(controller) {
        if (sent >= total) { controller.close(); return; }
        const n = Math.min(chunk, total - sent);
        controller.enqueue(new Uint8Array(n).fill(97));
        sent += n; state.pulled += n;
      },
      cancel() { state.cancelled = true; },
    });
    return new Response(body, { status: 200 });
  };
  return { fetcher, state };
}

test('source text never reads a 128 MiB object whole: it asks for a Range and stops at 1 MiB', async () => {
  const { fetcher, state } = bigBody(128 << 20);
  const got = await sourceText.fetchSourceText('gormlin-objects://x', { size: 128 << 20, fetcher });
  assert.equal(got.text.length, 1 << 20);
  assert.equal(got.truncated, true);
  assert.equal(state.headers.Range, `bytes=0-${(1 << 20) - 1}`);
  assert.equal(state.cancelled, true);
  assert.ok(state.pulled < 4 << 20, `pulled ${state.pulled} bytes`);
});

test('a small source is read whole and is not truncated', async () => {
  const { fetcher } = bigBody(5000);
  const got = await sourceText.fetchSourceText('gormlin-objects://x', { size: 5000, fetcher });
  assert.deepEqual({ length: got.text.length, truncated: got.truncated }, { length: 5000, truncated: false });
});

test('a host that honours Range with 206 is truncated by the receipt size', async () => {
  const fetcher = async () => new Response(new Uint8Array(1 << 20).fill(98), { status: 206 });
  const got = await sourceText.fetchSourceText('gormlin-objects://x', { size: 5 << 20, fetcher });
  assert.equal(got.truncated, true);
  assert.equal(got.text.length, 1 << 20);
});

test('Copy and Copy source say the same thing for a partial copy, and Copied only when whole', () => {
  assert.match(clipboard.textCopied(true), /only the shown start/);
  assert.equal(clipboard.textCopied(true, 'source'), clipboard.textCopied(true));
  assert.equal(clipboard.textCopied(false), 'Copied text.');
  assert.equal(clipboard.textCopied(false, 'source'), 'Copied source.');
});

test('a truncated markdown source says it shows only the start', () => {
  const preview = { kind: 'text', text: '# top', truncated: true, language: '' };
  const html = renderToStaticMarkup(createElement(sourceView.ArtifactSource, { receipt: receipt('markdown', 5 << 20), preview, surface: 'artifacts_tab' }));
  assert.match(html, /Showing only the start of this 5\.0 MB source/);
  const whole = renderToStaticMarkup(createElement(sourceView.ArtifactSource, { receipt: receipt('markdown'), preview: { ...preview, truncated: false }, surface: 'artifacts_tab' }));
  assert.doesNotMatch(whole, /Showing only the start/);
});

test('an inline text card that stops at 12 lines, or at what the host sent, shows a more marker', () => {
  const lines = (n) => Array.from({ length: n }, (_, i) => `line ${i}`).join('\n');
  const render = (family, text, truncated = false) => renderToStaticMarkup(createElement(content.ArtifactContent, {
    receipt: receipt(family), preview: { kind: 'text', text, truncated, language: '' }, compact: true,
  }));
  assert.match(render('code', lines(30)), /gormlinArtifact__more/);
  assert.match(render('text', lines(30)), /gormlinArtifact__more/);
  assert.match(render('text', lines(3), true), /gormlinArtifact__more/);
  assert.doesNotMatch(render('text', lines(12)), /gormlinArtifact__more/);
  assert.doesNotMatch(render('code', lines(3)), /gormlinArtifact__more/);
});
