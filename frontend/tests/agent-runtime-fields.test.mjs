import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

// The runtime keys the Agents page writes are decoded by Go's DecodeAgentDef
// (internal/standingagent/agent_def_decode_fields.go): quoted strings, a
// fallbacks[n] length header, bare numbers.
const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/admin/agentEntries.ts', import.meta.url)), formats: ['es'], fileName: 'agent-entries' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const mod = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const { writeAgentDefFields } = mod;
const runtime = { model: 'llama3:8b', fallbacks: 'model-a\nmodel,b', effort: 'high', maxTokens: '2000', contextWindow: '8192', temperature: '0.5', database: 'personal' };
const fields = { name: 'Sandy', enabled: true, standing: true, entries: { soul: 1, role: 2, agent_instructions: 3 }, runtime };

test('runtime overrides are written as decodable agent_def lines', () => {
  const body = writeAgentDefFields('thinking: high\nmodel: "old"\nfallbacks[1]: "x"\n', fields);
  assert.ok(body.includes('model: "llama3:8b"'));
  assert.ok(body.includes('fallbacks[2]: "model-a","model,b"'));
  assert.ok(body.includes('maxTokens: 2000') && body.includes('temperature: 0.5') && body.includes('database: "personal"'));
  assert.ok(body.includes('thinking: high'), 'unmanaged keys are kept');
  assert.equal((body.match(/^model:/gm) ?? []).length, 1);
  assert.equal((body.match(/^fallbacks\[/gm) ?? []).length, 1);
});

test('an emptied override writes no line, so the agent inherits the General default', () => {
  const body = writeAgentDefFields('model: "old"\nmaxTokens: 5\n', { ...fields, runtime: { ...runtime, model: '', maxTokens: '', fallbacks: '' } });
  assert.equal(body.includes('model:'), false);
  assert.equal(body.includes('maxTokens:'), false);
  assert.equal(body.includes('fallbacks'), false);
});
