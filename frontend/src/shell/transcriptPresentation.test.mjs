import assert from 'node:assert/strict';
import test from 'node:test';
import { readFile } from 'node:fs/promises';
import ts from 'typescript';

async function moduleURL(path, imports = {}) {
  const source = await readFile(new URL(path, import.meta.url), 'utf8');
  let code = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 } }).outputText;
  for (const [name, url] of Object.entries(imports)) code = code.replaceAll(`'${name}'`, `'${url}'`).replaceAll(`"${name}"`, `"${url}"`);
  return `data:text/javascript;base64,${Buffer.from(code).toString('base64')}`;
}
const { compactStoppedMessages, representedInboxIDs } = await import(await moduleURL('./transcriptPresentation.ts'));
const { inboxInputRows } = await import(await moduleURL('./transcriptInboxInput.ts', { './reviewFeedbackInput': await moduleURL('./reviewFeedbackInput.ts') }));

const note = '\n\nThis turn was stopped before it finished. The completed work above is kept.';
const message = (id, operationId, text) => ({ id, role: 'assistant', chronology: { operationId, source: 'baseline' }, segments: [{ kind: 'text', id: `${id}-text`, text }] });
const outcome = (id, operationId) => ({ id, role: 'assistant', chronology: { operationId, source: 'retained' }, segments: [{ kind: 'tool-call', id: `${id}-outcome`, toolCall: { kind: 'outcome', outcome: 'cancelled' } }] });

test('cancellation uses the existing assistant heading, keeping saved content unchanged', () => {
  const saved = [message('partial', 'stop-op', `Saved work.${note}`), outcome('terminal', 'stop-op'), message('later', 'later-op', 'Later reply.')];
  const shown = compactStoppedMessages(saved);
  assert.deepEqual(shown.messages.map((row) => row.id), ['partial', 'later']);
  assert.equal(shown.messages[0].segments[0].text, 'Saved work.');
  assert.deepEqual([...shown.stoppedMessageIDs], ['partial']);
  assert.equal(saved[0].segments[0].text, `Saved work.${note}`);
});

test('the same sentence in ordinary assistant content is retained verbatim', () => {
  const ordinary = message('quote', 'unrelated-op', `Quoted host sentence:${note}`);
  assert.deepEqual(compactStoppedMessages([ordinary, outcome('stopped', 'other-op')]).messages[0], ordinary);
});

test('a stop before output stays in its original chronology', () => {
  const shown = compactStoppedMessages([outcome('early', 'early-op'), message('later', 'later-op', 'Later reply.')]);
  assert.deepEqual(shown.messages.map((row) => row.id), ['early', 'later']);
  assert.deepEqual([...shown.stoppedMessageIDs], ['early']);
  assert.deepEqual(shown.messages[0].segments, []);
});

test('a later unresolved outcome is not relabeled as stopped', () => {
  const later = outcome('later-outcome', 'same-op');
  later.segments[0].toolCall.outcome = 'failed';
  const saved = [message('partial', 'same-op', `Saved work.${note}`), outcome('cancelled', 'same-op'), later];
  const shown = compactStoppedMessages(saved);
  assert.deepEqual(shown.messages, saved);
  assert.equal(shown.stoppedMessageIDs.size, 0);
});

// The exact notes seam.RetainedInterruptedContent writes (internal/seam/partial_content.go).
const lost = '\n\nThe provider stopped before its final result was received. The work above is kept and the request will not be replayed.';
const execStopped = '\n\nGormlin stopped while exec was running; the command\'s result is unknown and it was not run again.';
const interrupted = (id, operationId, toolCall = {}) => ({ ...outcome(id, operationId),
  segments: [{ kind: 'tool-call', id: `${id}-outcome`, toolCall: { kind: 'outcome', outcome: 'interrupted', detail: 'durable outcome: interrupted', ...toolCall } }] });

test('an interrupted turn shows one heading word; its host note and outcome row are omitted from view only', () => {
  const saved = [message('partial', 'lost-op', `Saved work.${lost}`), interrupted('terminal', 'lost-op'), message('later', 'later-op', 'Later reply.')];
  const shown = compactStoppedMessages(saved);
  assert.deepEqual(shown.messages.map((row) => row.id), ['partial', 'later']);
  assert.equal(shown.messages[0].segments[0].text, 'Saved work.');
  assert.deepEqual([...shown.interruptedMessageIDs], ['partial']);
  assert.equal(shown.stoppedMessageIDs.size, 0);
  assert.equal(shown.outcomeLabels.get('partial').cause, lost.trim());
  assert.equal(saved[0].segments[0].text, `Saved work.${lost}`);
  const tool = { id: 'exec-run', role: 'assistant', chronology: { operationId: 'exec-op', source: 'baseline' }, segments: [
    { kind: 'tool-call', id: 'exec-call', toolCall: { kind: 'live-tool-call', name: 'exec', status: 'error' } }, { kind: 'text', id: 'exec-note', text: execStopped }] };
  const stopped = compactStoppedMessages([tool, interrupted('exec-terminal', 'exec-op')]);
  assert.deepEqual(stopped.messages.map((row) => row.segments.map((segment) => segment.id)), [['exec-call']]);
  assert.equal(stopped.outcomeLabels.get('exec-run').cause, execStopped.trim());
});

test('an interruption without a host note keeps the outcome cause for hover and leaves other turns verbatim', () => {
  const quoted = message('quote', 'unrelated-op', `Quoted:${lost}`);
  const release = interrupted('release', 'release-op', { detail: 'Hold released; remote outcome remains unobserved. Original request was not sent again.' });
  const shown = compactStoppedMessages([quoted, release, interrupted('generic', 'generic-op')]);
  assert.deepEqual(shown.messages[0], quoted);
  assert.deepEqual(shown.messages.slice(1).map((row) => [row.id, row.segments.length]), [['release', 0], ['generic', 0]]);
  assert.equal(shown.outcomeLabels.get('release').cause, release.segments[0].toolCall.detail);
  assert.equal(shown.outcomeLabels.get('generic').cause, undefined);
});

test('single accepted human message keeps inbox identity without another text copy', () => {
  const content = { blocks: [{ type: 'text', text: 'same message' }] };
  const rows = inboxInputRows([{ item_id: 'first', origin: 'operator', content }], null,
    () => [{ id: 'human', role: 'user', segments: [{ kind: 'text', id: 'text', text: 'same message' }] }]);
  assert.equal(rows.length, 1);
  assert.deepEqual([...representedInboxIDs(rows)], ['first']);
  assert.equal(representedInboxIDs(rows).has('a-different-message-with-the-same-text'), false);
});

test('delivered inline inputs and grouped input sections expose their exact identity', () => {
  const ids = representedInboxIDs([{ id: 'mixed', role: 'assistant', segments: [
    { kind: 'inbox', id: 'inline', itemIDs: ['inline-id'] },
    { kind: 'input-item', id: 'group', itemID: 'group-id', segments: [] },
  ] }]);
  assert.deepEqual([...ids], ['inline-id', 'group-id']);
});
