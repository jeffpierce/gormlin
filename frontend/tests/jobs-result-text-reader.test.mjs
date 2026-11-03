import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/control-plane/childResultTextReader.ts', import.meta.url)), formats: ['es'], fileName: 'result-text' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { ChildResultTextReader, childResultTextKey, firstReadableResultLine, firstResultLinePreview } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const target = (id, generation = 0) => ({ result: { result_id: id, receipt_id: `${id}-receipt`, outcome: 'completed',
  source: { kind: 'provider_result', operation_id: `${id}-operation`, receipt_id: `${id}-source-receipt` } },
  child: { conversation_id: `${id}-child`, standing_agent_id: 'worker', head_id: `${id}-head`, generation } });
const observation = (value) => ({ ...value.result, child: value.child, final_assistant_report: { kind: 'working_turn', working_turn_sequence: 8 },
  final_assistant_content: { blocks: [{ type: 'text', text: 'JOBS_RESULT actual saved first line\nFull retained second line' }] },
  response: { blocks: [{ type: 'reasoning', text: 'private reasoning' }, { type: 'tool_result', text: 'raw tool payload' },
    { type: 'text', text: '\nJOBS_RESULT actual saved first line\nFull retained second line' }] } });
const tick = () => new Promise((resolve) => setImmediate(resolve));

test('visible result reads coalesce, stay bounded, keep exact identities and share scoped retry with saved prose', async () => {
  const pending = new Map(), calls = [];
  let active = 0, maximum = 0;
  const reader = new ChildResultTextReader((id) => {
    calls.push(id); maximum = Math.max(maximum, ++active);
    return new Promise((resolve, reject) => pending.set(id, { resolve: (value) => { active--; resolve(value); }, reject: (cause) => { active--; reject(cause); } }));
  });
  const a = target('a'), b = target('b'), c = target('c');
  const table = reader.entry(a), prose = reader.entry(structuredClone(a));
  assert.strictEqual(table, prose);
  const releases = [table.retain(), prose.retain(), reader.entry(b).retain(), reader.entry(c).retain()];
  await tick(); assert.deepEqual(calls, ['a', 'b']); assert.equal(maximum, 2);
  pending.get('a').resolve(observation(a)); await tick();
  assert.deepEqual(calls, ['a', 'b', 'c']); assert.equal(maximum, 2);
  assert.equal(table.snapshot().phase, 'ready'); assert.strictEqual(table.snapshot(), prose.snapshot());
  assert.deepEqual(table.snapshot().texts, ['\nJOBS_RESULT actual saved first line\nFull retained second line']);
  assert.equal(firstReadableResultLine(table.snapshot().texts), 'JOBS_RESULT actual saved first line');
  const oldState = table.snapshot();
  pending.get('b').reject(new Error('exact b read failed')); pending.get('c').resolve(observation(c)); await tick();
  const failed = reader.entry(b); assert.equal(failed.snapshot().phase, 'error');
  reader.entry(a).retain()(); reader.entry(b).retain()(); await tick();
  assert.deepEqual(calls, ['a', 'b', 'c'], 'refresh/remount neither rereads success nor silently retries failure');
  failed.retry(); await tick(); assert.deepEqual(calls, ['a', 'b', 'c', 'b']);
  pending.get('b').resolve(observation(b)); await tick();
  assert.equal(failed.snapshot().phase, 'ready'); assert.strictEqual(table.snapshot(), oldState);
  const successor = target('a', 1);
  assert.notEqual(childResultTextKey(successor), childResultTextKey(a));
  const changed = reader.entry(successor); const releaseChanged = changed.retain(); await tick();
  pending.get('a').resolve(observation(a)); await tick();
  assert.equal(changed.snapshot().phase, 'error', 'late old-child reply cannot populate a new exact target');
  assert.equal(changed.snapshot().texts, undefined); assert.strictEqual(table.snapshot(), oldState);
  const sourceMismatch = target('different-source');
  const mismatched = reader.entry(sourceMismatch); const releaseMismatch = mismatched.retain(); await tick();
  pending.get('different-source').resolve({ ...observation(sourceMismatch), source: { ...sourceMismatch.result.source, receipt_id: 'wrong' } }); await tick();
  assert.equal(mismatched.snapshot().phase, 'error');
  assert.equal(firstReadableResultLine(['{"tool_call_id":"technical","source":"provider_result"}']), undefined);
  assert.equal(firstReadableResultLine(['```json\n{"payload":"hidden"}\n```\nActual assistant statement']), 'Actual assistant statement');
  const fencedStdout = '```text\nJOBS92_STDOUT actual command output\nDONE actual retained second line\n```';
  for (const language of ['text', 'plain', 'console']) {
    assert.equal(firstReadableResultLine([fencedStdout.replace('```text', '```' + language)]), 'JOBS92_STDOUT actual command output');
  }
  assert.equal(firstReadableResultLine(['```text\n{\n  "tool_call_id": "raw-object"\n}\n```']), undefined);
  const fencedReader = new ChildResultTextReader(async () => ({ ...observation(a), response: { blocks: [{ type: 'text', text: fencedStdout }] }, final_assistant_content: { blocks: [{ type: 'text', text: fencedStdout }] } }));
  const fencedEntry = fencedReader.entry(a), releaseFenced = fencedEntry.retain(); await tick();
  assert.deepEqual(fencedEntry.snapshot().texts, [fencedStdout], 'full saved response keeps its original fence and every output line');
  assert.equal(firstReadableResultLine(fencedEntry.snapshot().previewTexts), 'JOBS92_STDOUT actual command output');
  releaseFenced();
  releases.forEach((release) => release()); releaseChanged(); releaseMismatch();
});


test('canonical final assistant report previews DONE instead of intermediate narration and retains full saved text', async () => {
  const actual = target('goal91'), final = 'GOAL91_CHILD_DONE 2026-10-18T13:00:28.5775492Z';
  const commentary = "I'll confirm with child status as the task requires.";
  const canonical = { ...observation(actual), response: { blocks: [
    { type: 'tool_use' }, { type: 'tool_result' }, { type: 'tool_use' }, { type: 'tool_result' },
    { type: 'text', text: commentary }, { type: 'tool_use' }, { type: 'tool_result' }, { type: 'text', text: final },
  ] }, final_assistant_report: { kind: 'working_turn', working_turn_sequence: 8 },
    final_assistant_content: { blocks: [{ type: 'text', text: final }] } };
  const reader = new ChildResultTextReader(async () => canonical), entry = reader.entry(actual), release = entry.retain();
  await tick();
  assert.equal(firstReadableResultLine(entry.snapshot().previewTexts), final);
  assert.deepEqual(entry.snapshot().texts, [commentary, final], 'complete retained assistant text stays available in detail');
  assert.equal(canonical.response.blocks[4].text, commentary);
  assert.equal(canonical.response.blocks[7].text, final);
  const native = { ...canonical, final_assistant_report: { kind: 'provider_items', provider_item_ids: ['final-item'] } };
  const nativeReader = new ChildResultTextReader(async () => native), nativeEntry = nativeReader.entry(actual), releaseNative = nativeEntry.retain();
  await tick(); assert.equal(firstReadableResultLine(nativeEntry.snapshot().previewTexts), final); releaseNative();
  release();
  for (const absent of [
    { ...canonical, final_assistant_report: undefined, final_assistant_content: undefined },
    { ...canonical, final_assistant_content: undefined },
    { ...canonical, final_assistant_report: { kind: 'working_turn', working_turn_sequence: -1 } },
    { ...canonical, final_assistant_report: { kind: 'working_turn', working_turn_sequence: 8, provider_item_ids: ['conflicting'] } },
    { ...canonical, final_assistant_report: { kind: 'provider_items', provider_item_ids: ['duplicated', 'duplicated'] } },
    { ...canonical, final_assistant_report: { kind: 'unavailable' } },
  ]) {
    const missingReader = new ChildResultTextReader(async () => absent), missing = missingReader.entry(actual), stop = missing.retain();
    await tick();
    assert.equal(firstReadableResultLine(missing.snapshot().previewTexts), undefined, 'missing/broken report cannot fall back to narration');
    assert.deepEqual(missing.snapshot().texts, [commentary, final]); stop();
  }
});

test('the one-line Result cell reads Markdown as plain text and keeps the source line for copy', () => {
  const report = '---\n**Done.** Both tasks landed in `src/a\\*b.ts`; see [the notes](https://example.com/notes) and \\*not emphasis\\*.\n\nSecond paragraph';
  assert.deepEqual(firstResultLinePreview([report]), { markdown: '**Done.** Both tasks landed in `src/a\\*b.ts`; see [the notes](https://example.com/notes) and \\*not emphasis\\*.',
    text: 'Done. Both tasks landed in src/a\\*b.ts; see the notes and *not emphasis*.' });
  assert.equal(firstResultLinePreview(['## Summary\n- [x] **Fixed** it']).text, 'Summary');
  assert.equal(firstResultLinePreview(['- [x] **Fixed** the _flaky_ GOAL91_CHILD_DONE test']).text, 'Fixed the flaky GOAL91_CHILD_DONE test');
  assert.deepEqual(firstResultLinePreview(['```text\n**literal** stdout\n```']), { markdown: '**literal** stdout', text: '**literal** stdout' }, 'plain-text fence content is output, not Markdown');
});
