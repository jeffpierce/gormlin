import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { pathToFileURL } from 'node:url';
import test from 'node:test';
import ts from 'typescript';

async function moduleURL(path, imports = {}) {
  const source = await readFile(new URL(path, import.meta.url), 'utf8');
  let code = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 } }).outputText;
  for (const [name, url] of Object.entries(imports)) code = code.replaceAll(`'${name}'`, `'${url}'`).replaceAll(`"${name}"`, `"${url}"`);
  return `data:text/javascript;base64,${Buffer.from(code).toString('base64')}`;
}
const resultsURL = await moduleURL('../src/bridge/reviewRepositoryResults.ts');
const codecURL = await moduleURL('../src/review/reviewJournalCodec.ts', { '../bridge/reviewRepositoryResults': resultsURL });
const { REVIEW_JOURNAL_SCHEMA, MAX_JOURNAL_ENTRIES, encodeEntry } = await import(codecURL);
const { createReviewPageHistory, transmitReviewCommand } = await import(await moduleURL('../src/review/reviewCommandTransmission.ts', { './reviewJournalCodec': codecURL }));
const { saveReviewRequest, saveReviewReceipt, reviewJournalKey, loadReviewJournal } = await import(await moduleURL('../src/review/reviewJournalStore.ts', { './reviewJournalCodec': codecURL }));
const require = createRequire(import.meta.url);
const { createReviewControlFlight } = await import(await moduleURL('../src/review/useReviewControlFlight.ts', { react: pathToFileURL(require.resolve('react')).href }));
class Storage {
  records = new Map();
  get length() { return this.records.size; }
  key(index) { return [...this.records.keys()][index] ?? null; }
  getItem(key) { return this.records.get(key) ?? null; }
  setItem(key, value) { this.records.set(key, value); }
  removeItem(key) { this.records.delete(key); }
}
const command = (id, feedback = 'Current human feedback') => ({ command_id: id, proposal_id: 'proposal', revision: 1, digest: 'digest', action: 'request_changes', feedback });
const entry = (cmd) => ({ schema_version: REVIEW_JOURNAL_SCHEMA, principal_id: 'operator', run_id: 'run', proposal_id: cmd.proposal_id, revision: cmd.revision, digest: cmd.digest, action: cmd.action, command: cmd });
const receipt = (cmd) => ({ task_id: `task-${cmd.command_id}`, command_id: cmd.command_id, proposal_id: cmd.proposal_id, action: cmd.action, state: 'queued' });
function history(page, errors) {
  return { remember: (record) => { page.remember(record); saveReviewRequest(record); if (record.receipt) saveReviewReceipt(record.principal_id, record.command.command_id, record.receipt); },
    failed: (cause) => errors.push(cause.message), note: () => {} };
}
const scope = { principal: 'operator', endpointKey: 'endpoint:1:operator' };

test('unavailable/full/corrupt optional storage does not refuse a current host command or its exact in-page record', async () => {
  const previousWindow = globalThis.window;
  try {
    const full = new Storage();
    for (let index = 0; index < MAX_JOURNAL_ENTRIES; index++) { const value = entry(command(`old-${index}`)); full.setItem(reviewJournalKey('operator', value.command.command_id), encodeEntry(value)); }
    const corrupt = new Storage(), valid = entry(command('valid-old'));
    corrupt.setItem(reviewJournalKey('operator', 'broken'), '{broken'); corrupt.setItem(reviewJournalKey('operator', 'valid-old'), encodeEntry(valid));
    for (const storage of ['unavailable', full, corrupt]) {
      globalThis.window = storage === 'unavailable' ? { get localStorage() { throw new Error('Storage disabled'); } } : { localStorage: storage };
      const page = createReviewPageHistory(), errors = [], calls = [], current = command('new-command');
      const result = await transmitReviewCommand({ reviewCommand: async (value) => { calls.push(value); return receipt(value); } }, current, 'run', scope, history(page, errors));
      assert.deepEqual(calls, [current]); assert.equal(result.command_id, current.command_id);
      assert.equal(page.entries('operator')[0].receipt.command_id, current.command_id);
      assert.equal(page.entries('other-operator').length, 0); assert.ok(errors.length > 0);
    }
    assert.deepEqual(loadReviewJournal('operator').entries.map((item) => item.command.command_id), ['valid-old']);
    assert.ok(loadReviewJournal('operator').issues.length > 0);
  } finally { if (previousWindow === undefined) delete globalThis.window; else globalThis.window = previousWindow; }
});

test('new feedback uses current text and a distinct command; explicit Retry replays the original exact payload', async () => {
  const page = createReviewPageHistory(), calls = [], errors = [], original = command('original', 'Old feedback'), edited = command('new-human-action', 'Edited human feedback');
  const remember = { remember: (record) => { page.remember(record); throw new Error('Optional persistence unavailable'); }, failed: (cause) => errors.push(cause.message), note: () => {} };
  await assert.rejects(transmitReviewCommand({ reviewCommand: async (value) => { calls.push(value); throw new Error('Reply lost'); } }, original, 'run', scope, remember), /Reply lost/);
  const client = { reviewCommand: async (value) => { calls.push(value); return receipt(value); } };
  await transmitReviewCommand(client, edited, 'run', scope, remember);
  await transmitReviewCommand(client, page.entries('operator').find((item) => item.command.command_id === 'original').command, 'run', scope, remember);
  assert.deepEqual(calls, [original, edited, original]);
  assert.equal(page.entries('operator').length, 2);
  assert.equal(page.entries('operator').find((item) => item.command.command_id === 'original').command.feedback, 'Old feedback');
  assert.throws(() => page.remember(entry({ ...original, feedback: 'Changed under old identity' })));
});

test('same-control duplicate clicks are suppressed without a whole-window lock or storage admission', async () => {
  const controls = createReviewControlFlight(() => {});
  assert.equal(controls.begin('approve:left'), true); assert.equal(controls.begin('approve:left'), false);
  assert.equal(controls.begin('editor:right'), true);
  assert.equal(createReviewControlFlight(() => {}).begin('approve:left'), true);
  controls.end('approve:left'); assert.equal(controls.begin('approve:left'), true);
  const calls = [], releases = [], page = createReviewPageHistory();
  const client = { reviewCommand: (value) => { calls.push(value); return new Promise((resolve) => releases.push(() => resolve(receipt(value)))); } };
  const history = { remember: page.remember, failed: () => {}, note: () => {} };
  const first = transmitReviewCommand(client, command('one'), 'run', scope, history);
  const second = transmitReviewCommand(client, command('two'), 'run', scope, history);
  assert.equal(calls.length, 2); releases.forEach((release) => release()); await Promise.all([first, second]);
  await assert.rejects(transmitReviewCommand(client, command('missing-endpoint'), 'run', { principal: 'operator', endpointKey: '' }, history), /endpoint is unavailable/);
  assert.equal(calls.length, 2);
});
