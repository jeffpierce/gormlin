import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import ts from 'typescript';

const source = await readFile(new URL('./rulingHeading.ts', import.meta.url), 'utf8');
const js = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 } }).outputText;
const { rulingHeading } = await import(`data:text/javascript;base64,${Buffer.from(js).toString('base64')}`);

test('only a stuck run with known zero holds and parks needs action', () => {
  assert.equal(rulingHeading(0, 0, 1), 'NEEDS YOUR ACTION');
  assert.equal(rulingHeading(0, 0, 0), 'NEEDS YOUR RULING');
  assert.equal(rulingHeading(undefined, 0, 1), 'NEEDS YOUR RULING');
  assert.equal(rulingHeading(1, 0, 1), 'NEEDS YOUR RULING');
  assert.equal(rulingHeading(0, 1, 1), 'NEEDS YOUR RULING');
  assert.equal(rulingHeading(0, undefined, 1), 'NEEDS YOUR RULING');
});
