import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';
import { readFile } from 'node:fs/promises';
import ts from 'typescript';

const root = new URL('../src/bridge/reviewRequests.ts', import.meta.url);
const built = await build({ configFile: false, logLevel: 'silent', resolve: { conditions: ['node'] },
  build: { write: false, minify: false, rollupOptions: { external: (id) => id.startsWith('node:') },
    lib: { entry: fileURLToPath(root), formats: ['es'], fileName: 'review-requests' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { reviewRequests } = await import(`data:text/javascript;base64,${Buffer.from(chunk.code).toString('base64')}`);
const journalSource = await readFile(new URL('../src/review/reviewJournalCodec.ts', import.meta.url), 'utf8');
const journalCode = ts.transpileModule(journalSource, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 } }).outputText;
const resultsSource = await readFile(new URL('../src/bridge/reviewRepositoryResults.ts', import.meta.url), 'utf8');
const resultsCode = ts.transpileModule(resultsSource, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 } }).outputText;
const resultsURL = `data:text/javascript;base64,${Buffer.from(resultsCode).toString('base64')}`;
const journalURL = `data:text/javascript;base64,${Buffer.from(journalCode.replaceAll("'../bridge/reviewRepositoryResults'", `'${resultsURL}'`)).toString('base64')}`;
const { REVIEW_JOURNAL_SCHEMA, decodeEntry } = await import(journalURL);

const feedback = (enrollment, wake = 1) => ({ work_origin_id: 'origin', operation_id: 'operation', receipt_id: 'receipt', wake_sequence: wake, enrollment_sequence: enrollment });
const command = { command_id: 'command', proposal_id: 'proposal', revision: 1, digest: 'digest', action: 'request_changes', feedback: 'Please revise.' };
const action = (receipt) => ({ task_id: 'task', command_id: command.command_id, proposal_id: command.proposal_id, action: command.action, state: 'queued', feedback: receipt });
const client = (receipt) => reviewRequests(async (kind) => kind === 'command' ? action(receipt) : { has_more: false, actions: [action(receipt)] });
const entryRaw = (receipt) => JSON.stringify({ schema_version: REVIEW_JOURNAL_SCHEMA, principal_id: 'operator', run_id: 'run', proposal_id: 'proposal', revision: 1, digest: 'digest', action: 'request_changes', command, receipt: action(receipt) });

test('authoritative-inbox feedback with absent legacy enrollment parses in command, query and retained journal receipts', async () => {
  const absentLegacyEnrollment = feedback(0);
  const parsed = await client(absentLegacyEnrollment).reviewCommand(command);
  assert.deepEqual(parsed.feedback, absentLegacyEnrollment);
  const queried = await client(absentLegacyEnrollment).reviewQuery({ action: 'list' });
  assert.deepEqual(queried.actions[0].feedback, absentLegacyEnrollment);
  assert.ok(decodeEntry(entryRaw(absentLegacyEnrollment), 'operator'));
  const historical = feedback(23);
  assert.deepEqual((await client(historical).reviewCommand(command)).feedback, historical);
  assert.deepEqual((await client(historical).reviewQuery({ action: 'list' })).actions[0].feedback, historical);
  assert.ok(decodeEntry(entryRaw(historical), 'operator'));
});

test('invalid enrollment values and nonpositive wake sequences remain rejected by wire and journal decoders', async () => {
  for (const invalid of [-1, 1.5, Number.MAX_SAFE_INTEGER + 1, undefined]) {
    await assert.rejects(client(feedback(invalid)).reviewCommand(command));
    await assert.rejects(client(feedback(invalid)).reviewQuery({ action: 'list' }));
    assert.equal(decodeEntry(entryRaw(feedback(invalid)), 'operator'), null);
  }
  await assert.rejects(client(feedback(0, 0)).reviewCommand(command));
  assert.equal(decodeEntry(entryRaw(feedback(0, 0)), 'operator'), null);
});
