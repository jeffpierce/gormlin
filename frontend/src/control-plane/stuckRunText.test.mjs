import assert from 'node:assert/strict';
import test from 'node:test';
import { readFile } from 'node:fs/promises';
import ts from 'typescript';

const source = await readFile(new URL('./stuckRunText.ts', import.meta.url), 'utf8');
const code = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 } }).outputText;
const { stuckRunText } = await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`);
const task = (key, state, depends_on = []) => ({ state, spec: { key, depends_on } });

test('a refused admission names the task waiting to start', () => {
  assert.equal(stuckRunText([{ ...task('extract_1', 'held'), reason: 'admission_refused' }]), 'extract_1 is waiting to start (admission_refused).');
});

test('a stuck run names the failed and cancelled tasks and what waits on them', () => {
  const tasks = [task('plan', 'completed'), task('extract_1', 'failed', ['plan']), task('extract_2', 'cancelled', ['plan']), task('curate_projects', 'pending', ['extract_1', 'extract_2'])];
  assert.equal(stuckRunText(tasks), 'extract_1 failed and extract_2 was cancelled; curate_projects waits on them.');
});
