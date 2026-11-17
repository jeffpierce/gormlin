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

test('saved completed phase and interrupted overall setup remain distinct', () => {
  const { html, row, calls } = boardSetup();
  assert.match(html, /saved pull phase returned successfully/);
  assert.match(html, /overall setup result for embed on localhost is unknown/);
  assert.match(html, /aria-label="Acknowledge review of interrupted setup for embed on localhost"/);
  assert.match(html, /I reviewed this interrupted setup/);
  assert.doesNotMatch(html, /earlier install action.*is unknown/);
  assert.match(row.task, /Saved pull phase returned successfully; overall setup result is unknown/);
  assert.equal(row.state.kind, 'interrupted');
  assert.equal(calls, 0);
});

test('unconfirmed phase, acknowledgement and independent cleanup remain truthful', () => {
  const unknown = boardSetup({ effect_state: 'unconfirmed', cleanup_unconfirmed: true }).html;
  assert.match(unknown, /result of the earlier install action for embed on localhost is unknown/);
  assert.match(unknown, /Acknowledging the outcome does not confirm cleanup/);
  const reviewed = boardSetup({ effect_acknowledged: true }).html;
  assert.match(reviewed, /saved pull phase returned successfully/);
  assert.doesNotMatch(reviewed, /<button/);
});

test('archive, stale, live and pending-save guards explain disabled review', () => {
  for (const [job, flags, reason] of [
    [{ archived: true }, {}, /Unarchive this job/],
    [{ job_state: 'running', effect_state: 'intent' }, {}, /setup owner is still active/],
    [{ persistence_in_flight: true }, {}, /Saving the setup status is in progress/],
  ]) {
    const { html, calls } = boardSetup(job, flags);
    assert.match(html, /<button[^>]+disabled=""[^>]+aria-describedby=/);
    assert.match(html, /role="status"/);
    assert.match(html, reason);
    assert.equal(calls, 0);
  }
  // A row whose last read failed is disabled until the next push reads it again, with no staleness notice.
  const stale = boardSetup({}, { stale: true }).html;
  assert.match(stale, /<button[^>]+disabled=""/);
  assert.doesNotMatch(stale, /has not been refreshed|Check again/);
  const busy = boardSetup({}, { busy: true }).html;
  assert.match(busy, /<button[^>]+disabled=""/);
  assert.match(busy, /role="status">Saving setup acknowledgment/);
  const combined = boardSetup({ archived: true, persistence_in_flight: true }).html;
  assert.match(combined, /Saving the setup status is in progress/);
  assert.match(combined, /Unarchive this job/);
  assert.match(combined, /earlier observation shows the pull phase returned successfully/);
  assert.doesNotMatch(combined, /saved pull phase returned successfully/);
  assert.match(boardSetup({ persistence_in_flight: true }).row.task, /Earlier observation: pull phase returned successfully/);
  assert.match(boardSetup({}, { stale: true }).html, /earlier observation shows the pull phase returned successfully/);
  assert.match(boardSetup({}, { error: 'Could not save' }).html, /role="alert">Could not save/);
});

test('archived interrupted setup shows update time and blocks acknowledgment', () => {
  const html = archivedSetup();
  assert.match(html, /Last updated <time/);
  assert.doesNotMatch(html, /Finished <time/);
  assert.match(html, /saved pull phase returned successfully/);
  assert.match(html, /Unarchive this job/);
  assert.match(html, /<button[^>]+disabled=""[^>]+aria-describedby=/);
});
