import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/shell/composerModelMenuFocus.ts', import.meta.url)), formats: ['es'], fileName: 'model-menu-focus' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { ComposerModelMenuFocus } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

test('inventory reprojection preserves manual field focus and scroll; explicit open/navigation focuses once even at the same option', () => {
  const focus = new ComposerModelMenuFocus();
  const selected = 'ollama-local-2/glm-5.1:cloud';
  const calls = [];
  let foreground = 'trigger', scrollTop = 0;
  const lookup = (key) => ({ focus: () => { calls.push(key); foreground = key; scrollTop = 400; } });
  focus.request(selected); focus.flush('first', lookup);
  assert.deepEqual(calls, [selected]);
  // Actual Source91 interaction: open local2 manual form, scroll and focus its
  // field, then observe newly allocated inventory options without navigation.
  focus.cancel(); foreground = 'local2-model-id'; scrollTop = 890;
  for (const refreshedFirstKey of ['first', 'new-first', 'first']) focus.flush(refreshedFirstKey, lookup);
  assert.equal(foreground, 'local2-model-id'); assert.equal(scrollTop, 890);
  assert.deepEqual(calls, [selected]);
  // Arrow/Home/End explicitly request focus; repeating Home on the same key
  // still works. Subsequent inventory refreshes cannot repeat that focus.
  for (const key of ['next', 'first', 'first', 'last']) {
    focus.request(key); focus.flush('new-first', lookup); focus.flush('new-first', lookup);
  }
  assert.deepEqual(calls, [selected, 'next', 'first', 'first', 'last']);
  // Opening before models arrive focuses the first available row once.
  focus.request(''); focus.flush(undefined, lookup);
  focus.flush('arrived', lookup); focus.flush('later', lookup);
  assert.equal(calls.at(-1), 'arrived');
  const count = calls.length;
  // Entering the typed form or closing cancels an unfulfilled old request.
  focus.request(''); focus.cancel(); foreground = 'local2-model-id'; scrollTop = 920;
  focus.flush('arrived-after-manual-focus', lookup);
  assert.equal(calls.length, count); assert.equal(foreground, 'local2-model-id'); assert.equal(scrollTop, 920);
});
