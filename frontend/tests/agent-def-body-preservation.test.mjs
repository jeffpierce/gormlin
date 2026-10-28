import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/admin/agentEntries.ts', import.meta.url)),
    formats: ['es'], fileName: 'agent-entries' } } });
const outputs = Array.isArray(built) ? built : [built];
const chunk = outputs.flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { writeAgentDefFields } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

test('editing an agent_def keeps optional fields exactly and rewrites only the managed keys', () => {
  const source = [
    'name: "Sandy"', 'enabled: true', 'standing: true', 'soul: 1', 'role: 2', 'agent_instructions: 3',
    'model: "model-with:colon"', 'fallbacks[2]: model-a, "model,b"',
    'maxTokens: 2000', 'contextWindow: 8192', 'temperature: 0.5',
    'thinking: high', 'thinkingLevel: medium', 'effort: high', '',
  ].join('\n');
  const edited = writeAgentDefFields(source, { name: 'Sandy 2', enabled: false, standing: true,
    entries: { soul: 10, role: 2, agent_instructions: null } });
  for (const field of ['model: "model-with:colon"', 'fallbacks[2]: model-a, "model,b"', 'maxTokens: 2000',
    'contextWindow: 8192', 'temperature: 0.5', 'thinking: high', 'thinkingLevel: medium',
    'effort: high']) assert.ok(edited.includes(field), field);
  assert.ok(edited.includes('name: "Sandy 2"'));
  assert.ok(edited.includes('enabled: false'));
  assert.ok(edited.includes('soul: 10'));
  assert.equal(edited.includes('agent_instructions:'), false);
  assert.equal((edited.match(/^name:/gm) ?? []).length, 1);
  assert.equal((edited.match(/^soul:/gm) ?? []).length, 1);
});
