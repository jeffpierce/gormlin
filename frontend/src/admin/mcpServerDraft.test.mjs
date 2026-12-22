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

test('an edit keeps a saved shared: false, which is a choice and not an absent setting', () => {
  const off = toDraft({ ...saved, shared: false }, 'k');
  assert.equal(serverPatch({ ...off, command: 'lanternstall2' }, off).shared, false);
});
