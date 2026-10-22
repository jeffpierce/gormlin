import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/shell/toolResultPresentation.ts', import.meta.url)), formats: ['es'], fileName: 'tool-caption' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { toolResultPresentation } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const call = { kind: 'live-tool-call', toolCallId: 'toolu_01BbVdAaPqr8fGf35R6CLKcb', name: 'ask_user',
  arguments: { question: 'Unicode boundary check', options: [{ label: 'Keep' }, { label: 'Change' }] }, status: 'done' };
// Exact Source87 selected reply; current internal/askuser.Reply outcomes replace
// the decoder's obsolete answered/cancelled guesses. Typed body is illustrative.
const selected = { question_id: 'f43832ddf551c8fe65efb41c539e92b2', command_id: 'd3a43235-fe4f-4454-a619-92d8413298b5',
  outcome: 'selected', selected: [0], labels: ['Keep'] };

test('canonical ask_user outcomes produce compact factual captions while preserving raw answers and precise failures', () => {
  const shown = { ...call, result: JSON.stringify(selected) };
  assert.equal(toolResultPresentation(shown).summary, 'Answered · Keep');
  assert.equal(shown.result, JSON.stringify(selected));
  assert.equal(toolResultPresentation({ ...call, result: JSON.stringify({ ...selected, selected: [0, 1], labels: ['Keep', 'Change'] }) }).summary,
    'Answered · Keep, Change');
  const typed = { question_id: '349d5e54fa14e0d542d4a1e8f1f5066e', command_id: '2b3bffe9-cbf7-46a8-bfbd-540dd2b85ca9',
    outcome: 'typed', text: 'private answer café 🦝 漢字' };
  const typedCall = { ...call, result: JSON.stringify(typed), arguments: { options: [], freeform_only: true, suggested_answer: 'suggestion' } };
  assert.equal(toolResultPresentation(typedCall).summary, 'Answered · typed');
  assert.equal(typedCall.result, JSON.stringify(typed));
  assert.doesNotMatch(toolResultPresentation(typedCall).summary, /private|café|🦝|漢字|suggestion|349d5|2b3bff/);
  assert.equal(toolResultPresentation({ ...call, result: JSON.stringify({ question_id: selected.question_id, command_id: selected.command_id, outcome: 'dismissed' }) }).summary,
    'Question · dismissed');
  assert.equal(toolResultPresentation({ ...call, result: JSON.stringify({ question_id: selected.question_id, outcome: 'interrupted' }) }).summary,
    'Question · interrupted');
  assert.equal(toolResultPresentation({ ...call, result: JSON.stringify({ outcome: 'selected', labels: ['Keep'] }) }).summary,
    'Ask you a question · answer outcome not observed');
  assert.equal(toolResultPresentation({ ...call, status: 'running' }).summary, 'Ask you a question · running');
  assert.equal(toolResultPresentation({ ...call, status: 'error', errorMessage: 'ERR-ASK-USER-INVALID: options[1].description is 244 characters; maximum is 240' }).summary,
    'Ask you a question · failed: options[1].description is 244 characters; maximum is 240');
});
