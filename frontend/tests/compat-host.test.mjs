import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./fixtures/compatHostExports.ts', import.meta.url)), formats: ['es'], fileName: 'compat-host' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((i) => i.type === 'chunk' && i.isEntry);
const { compatProblem, compatBaseURLAcceptable } =
  await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

const compat = (over = {}) => ({ base_url: 'https://openrouter.ai/api/v1', host_kind: 'openrouter', display_name: 'OpenRouter', price_source: 'listing', ...over });

test('operator prices are required exactly for the operator price source', () => {
  assert.equal(compatProblem(compat({ price_source: 'operator' })) !== undefined, true);
  assert.equal(compatProblem(compat({ price_source: 'operator', operator_input_per_million: '0.25', operator_output_per_million: 'abc' })) !== undefined, true);
  assert.equal(compatProblem(compat({ price_source: 'operator', operator_input_per_million: '0.25', operator_output_per_million: '1.5' })), undefined);
  assert.equal(compatProblem(compat({ operator_input_per_million: '0.25' })) !== undefined, true);
});

test('plain http is refused off loopback; unknown fields are refused', () => {
  assert.equal(compatBaseURLAcceptable('http://example.com/v1'), false);
  assert.equal(compatBaseURLAcceptable('http://localhost:11434/v1'), true);
  assert.equal(compatBaseURLAcceptable('http://127.0.0.1:8080/v1'), true);
  assert.equal(compatBaseURLAcceptable('https://user:pw@example.com/v1'), false);
  assert.equal(compatProblem({ ...compat(), extra: 1 }) !== undefined, true);
});
