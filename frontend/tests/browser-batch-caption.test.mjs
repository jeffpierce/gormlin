import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('../src/shell/toolResultPresentation.ts', import.meta.url)), formats: ['es'], fileName: 'tool-caption' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { toolResultPresentation } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
const call = (extra) => toolResultPresentation({ kind: 'live-tool-call', toolCallId: 't', name: 'browser', arguments: { action: 'batch', actions: [] }, ...extra }).summary;
const saved = (summary) => [{ kind: 'json', text: JSON.stringify({ action: 'batch', ...summary }) }, { kind: 'text', text: 'actions[0] (read_page) result:\n{"action":"read_page"}' }, { kind: 'image', uri: 'u' }];

test('a batch row says how many steps were done', () => {
  assert.equal(call({ status: 'running' }), 'Browser steps · running');
  const done = { steps_requested: 2, steps_done: 2, steps: [{ action: 'click_selector', status: 'done' }, { action: 'screenshot', status: 'done' }] };
  assert.equal(call({ status: 'done', result: 'x', blocks: saved(done) }), 'Did 2 of 2 steps on the page');
  const stopped = { steps_requested: 3, steps_done: 1, stopped_at: 1, steps: [{ action: 'click_selector', status: 'done' }, { action: 'evaluate', status: 'refused' }, { action: 'scroll', status: 'not_run' }] };
  assert.equal(call({ status: 'error', errorMessage: 'x', blocks: saved(stopped) }), 'Did 1 of 3 steps on the page · step 2 (evaluate) refused');
  assert.match(call({ status: 'error', errorMessage: 'browser.batch: ERR-TOOL-UNKNOWN (batch): actions[1]: "navigate" cannot run in a batch.', blocks: [] }), /^Browser steps · failed: .*cannot run in a batch/);
});
