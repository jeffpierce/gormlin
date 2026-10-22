import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/admin/agentDefBody.ts', import.meta.url)),
    formats: ['es'], fileName: 'agent-def-body' } } });
const outputs = Array.isArray(built) ? built : [built];
const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { readAgentDef, writeAgentDef } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

test('editing agent instructions preserves optional Palace agent_def fields and source references', () => {
  const source = [
    'name: "Sandy"', 'enabled: true', 'standing: true', 'instructions: "old"',
    'model: "model-with:colon"', 'fallbacks[2]: model-a, "model,b"',
    'maxTokens: 2000', 'contextWindow: 8192', 'temperature: 0.5',
    'thinking: high', 'thinkingLevel: medium', 'effort: high',
    'persona:', '  database: agents', '  memory_id: 12',
    '  digest: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', '',
  ].join('\n');
  const form = readAgentDef(source);
  assert.equal(form.model, 'model-with:colon');
  const edited = writeAgentDef(source, { ...form, instructions: 'new\nline' });
  for (const field of ['model: "model-with:colon"', 'fallbacks[2]: model-a, "model,b"', 'maxTokens: 2000',
    'contextWindow: 8192', 'temperature: 0.5', 'thinking: high', 'thinkingLevel: medium',
    'effort: high']) assert.ok(edited.includes(field), field);
  assert.equal(readAgentDef(edited).instructions, 'new\nline');
  assert.deepEqual(readAgentDef(edited).persona, form.persona);
  assert.equal((edited.match(/\bpersona:/g) ?? []).length, 1);
});

test('Admin edits and clears an optional model without adding a binding field', () => {
  const source = 'name: "Sandy"\nenabled: true\nstanding: true\ninstructions: ""\n';
  const added = writeAgentDef(source, { ...readAgentDef(source), model: '  model-a  ' });
  assert.equal(readAgentDef(added).model, 'model-a');
  assert.equal((added.match(/^model:/gm) ?? []).length, 1);
  assert.equal(added.includes('default_model_binding_id'), false);
  const cleared = writeAgentDef(added, { ...readAgentDef(added), model: '' });
  assert.equal(readAgentDef(cleared).model, '');
  assert.equal(cleared.includes('model:'), false);
});
