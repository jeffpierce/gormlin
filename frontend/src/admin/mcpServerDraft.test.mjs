import assert from 'node:assert/strict';
import test from 'node:test';
import { serverPatch, toDraft } from './mcpServerDraft.ts';

const saved = { name: 'lantern-stall', enabled: true, transport: 'stdio', command: 'lanternstall', arguments: [], shared: true };

test('an edit keeps the saved shared setting, which this panel does not show', () => {
  const draft = toDraft(saved, 'k');
  const edited = { ...draft, shared: undefined, command: 'lanternstall2' };
  assert.equal(serverPatch(edited, toDraft(saved, 'k')).shared, true);
});

test('a server that is not shared sends no shared field', () => {
  const plain = toDraft({ ...saved, shared: undefined }, 'k');
  assert.equal('shared' in serverPatch(plain, plain), false);
});
