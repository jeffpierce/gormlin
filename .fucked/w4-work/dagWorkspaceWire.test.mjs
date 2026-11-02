import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';
import ts from 'typescript';

const source = await readFile(new URL('./dagWorkspaceWire.ts', import.meta.url), 'utf8');
const compiled = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ES2022 } }).outputText;
const { parseDAGWorkspace } = await import(`data:text/javascript;base64,${Buffer.from(compiled).toString('base64')}`);

test('retains accepted workspace source, exact selector and config revisions', () => {
  for (const revision of [52, '52']) {
    const wire = { selection: { conversation_id: 'accepted-caller', revision: 0, path: 'C:\\selected-workspace', source: 'operation' }, config_revision: revision };
    assert.deepEqual(parseDAGWorkspace(wire), wire);
  }
  const unavailable = { selection: { conversation_id: 'historical-caller', revision: 0, path: '', source: 'boot' }, config_revision: 1 };
  assert.deepEqual(parseDAGWorkspace(unavailable), unavailable);
});

test('does not invent a workspace or accept an incomplete source observation', () => {
  assert.throws(() => parseDAGWorkspace(undefined));
  assert.throws(() => parseDAGWorkspace({ selection: { conversation_id: 'caller', revision: 1, path: 'relative', source: 'conversation' }, config_revision: 1 }));
  assert.throws(() => parseDAGWorkspace({ selection: { conversation_id: 'caller', revision: 1, path: '/actual', source: 'guessed' }, config_revision: 1 }));
  assert.throws(() => parseDAGWorkspace({ selection: { conversation_id: 'caller', revision: 1, path: '/actual', source: ['boot'] }, config_revision: 1 }));
});
