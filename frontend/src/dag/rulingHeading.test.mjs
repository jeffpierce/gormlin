import assert from 'node:assert/strict';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./rulingHeading.ts', import.meta.url)), formats: ['es'], fileName: 'rulingheading' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { rulingHeading } = await import(`data:text/javascript;base64,${Buffer.from(chunk.code).toString('base64')}`);

test('a held run with no hold asks for action, not a ruling', { timeout: 30000 }, () => {
  assert.equal(rulingHeading(0, 0, 1), 'NEEDS YOUR ACTION');
  assert.equal(rulingHeading(0, undefined, 2), 'NEEDS YOUR ACTION');
});

test('an open hold or a park is a ruling', { timeout: 30000 }, () => {
  assert.equal(rulingHeading(1, 0, 1), 'NEEDS YOUR RULING');
  assert.equal(rulingHeading(0, 1, 1), 'NEEDS YOUR RULING');
  assert.equal(rulingHeading(1, 0, 0), 'NEEDS YOUR RULING');
});

test('an unknown hold count keeps the ruling heading', { timeout: 30000 }, () => {
  assert.equal(rulingHeading(undefined, 0, 1), 'NEEDS YOUR RULING');
  assert.equal(rulingHeading(0, 0, 0), 'NEEDS YOUR RULING');
});
