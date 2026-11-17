import assert from 'node:assert/strict';
import { test } from 'node:test';
import { Socket } from 'node:net';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

// In-memory render only: no host, account, provider, or network calls.
Socket.prototype.connect = function () { throw new Error('network denied by Board fixture'); };
globalThis.fetch = async () => { throw new Error('network denied by Board fixture'); };
const built = await build({ configFile: false, logLevel: 'silent', esbuild: { jsx: 'automatic' }, build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./fixtures/boardSetupReview.tsx', import.meta.url)), formats: ['es'], fileName: 'board-setup-review' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { boardSetup, archivedSetup } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

// The project lead's rulings: no unconfirmed/uncertain/unknown stamps, nothing the person cannot act on, and an option
// that cannot be used is not shown. An interrupted setup says what was interrupted and offers Mark as reviewed.
const STAMP = /unknown|unconfirmed|uncertain|observation|[Aa]cknowledg/;

test('a step that finished before the interruption says so in one line and offers Mark as reviewed', () => {
  const { html, row, calls } = boardSetup();
  assert.match(html, /<p>Pull step for embed on localhost finished; the setup was interrupted after it\.<\/p>/);
  assert.match(html, /<button type="button" aria-label="Mark the interrupted setup of embed on localhost as reviewed">Mark as reviewed<\/button>/);
  assert.doesNotMatch(html, STAMP);
  assert.equal(row.task, 'install · pull step finished before the interruption');
  assert.equal(row.state.kind, 'interrupted');
  assert.equal(calls, 0);
});

test('an interrupted action names what was interrupted; cleanup and outcome are not stamped', () => {
  const { html, row } = boardSetup({ effect_state: 'unconfirmed', cleanup_unconfirmed: true });
  assert.match(html, /<p>Install of embed on localhost was interrupted\.<\/p>/);
  assert.match(html, />Mark as reviewed<\/button>/);
  assert.doesNotMatch(html, STAMP);
  assert.doesNotMatch(html, /cleanup/i);
  assert.doesNotMatch(row.task, STAMP);
  // Once marked, nothing is left to do, so nothing is drawn.
  assert.equal(boardSetup({ effect_acknowledged: true }).html, '');
});

test('a setup that cannot be marked now offers no control and explains no bookkeeping', () => {
  for (const [job, flags] of [
    [{ archived: true }, {}],
    [{ job_state: 'running', effect_state: 'intent' }, {}],
    [{ persistence_in_flight: true }, {}],
    [{}, { stale: true }],
  ]) {
    const { html, calls } = boardSetup(job, flags);
    assert.equal(html, '', JSON.stringify([job, flags]));
    assert.equal(calls, 0);
  }
  assert.doesNotMatch(boardSetup({ persistence_in_flight: true }).row.task, STAMP);
  // The person's own Mark as reviewed: in flight it says so on the button; a failure is said once.
  const busy = boardSetup({}, { busy: true }).html;
  assert.match(busy, /<button type="button" disabled=""[^>]*>Saving…<\/button>/);
  assert.match(boardSetup({}, { error: 'Could not mark it as reviewed: no answer' }).html, /role="alert">Could not mark it as reviewed: no answer/);
});

test('an archived interrupted setup shows its update time and Unarchive, and nothing to mark', () => {
  const html = archivedSetup();
  assert.match(html, /Last updated <time/);
  assert.doesNotMatch(html, /Finished <time/);
  assert.match(html, />Unarchive<\/button>/);
  assert.doesNotMatch(html, /Mark as reviewed/);
  assert.doesNotMatch(html, STAMP);
});
