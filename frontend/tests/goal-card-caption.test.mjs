import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/shell/toolResultPresentation.ts', import.meta.url)), formats: ['es'], fileName: 'x' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { toolResultPresentation } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const card = (action, state) => toolResultPresentation({ name: 'jobs', arguments: JSON.stringify({ action: `goal_${action}` }), status: 'done',
  result: JSON.stringify({ action, state, revision: 2 }) }).summary;

test('goal create and stop cards read as plain sentences', () => {
  assert.equal(card('create', 'active'), 'Created a goal · Goal created · active · revision 2');
  assert.equal(card('stop', 'stopped'), 'Stopped a goal · Goal stopped · stopped · revision 2');
});
