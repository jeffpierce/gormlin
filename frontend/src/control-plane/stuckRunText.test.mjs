import assert from 'node:assert/strict';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./stuckRunText.ts', import.meta.url)), formats: ['es'], fileName: 'stuckruntext' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { stuckRunText, interruptedRetryText } = await import(`data:text/javascript;base64,${Buffer.from(chunk.code).toString('base64')}`);
const task = (key, state, depends_on = [], title = '') => ({ state, spec: { key, title, depends_on } });

test('a refused admission names the task waiting to start and says why in words', { timeout: 30000 }, () => {
  assert.equal(stuckRunText([{ ...task('extract_1', 'held', [], 'Extract projects'), reason: 'admission_refused' }]), 'Extract projects is waiting to start. Admission refused.');
});

test('a run held on interrupted tasks says what happened and names its one Retry', { timeout: 30000 }, () => {
  const cut = task('fix', 'interrupted', [], 'Correct action history');
  assert.deepEqual(interruptedRetryText([cut]), { text: 'Correct action history stopped before it finished.', label: 'Retry Correct action history' });
  assert.deepEqual(interruptedRetryText([{ ...cut, reason: 'ERR-UNSAFE-RETRY: gormlin_restarted_child_unfinished' }]),
    { text: 'Cut off by a restart while Correct action history was running.', label: 'Retry Correct action history' });
  assert.deepEqual(interruptedRetryText([cut, task('recover', 'interrupted')]), { text: '2 tasks stopped before they finished.', label: 'Retry 2 interrupted tasks' });
  assert.equal(interruptedRetryText([]), undefined);
  assert.equal(stuckRunText([cut, task('next', 'pending', ['fix'], 'Next step')]), 'Correct action history stopped before it finished; Next step waits on it.');
});

test('a stuck run names the failed and cancelled tasks and what waits on them', { timeout: 30000 }, () => {
  const tasks = [task('plan', 'completed'), task('extract_1', 'failed', ['plan'], 'Extract projects'), task('extract_2', 'cancelled', ['plan']), task('curate_projects', 'pending', ['extract_1', 'extract_2'], 'Curate projects')];
  assert.equal(stuckRunText(tasks), 'Extract projects failed and extract_2 was cancelled; Curate projects waits on them.');
});
