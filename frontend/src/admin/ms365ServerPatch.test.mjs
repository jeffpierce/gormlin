import assert from 'node:assert/strict';
import test from 'node:test';
import { teamsServerItem } from './ms365ServerPatch.ts';

const server = { name: 'ms365', enabled: true, transport: 'stdio', command: 'node', shared: true };

test('saving Microsoft 365 again keeps a saved shared choice', () => {
  const item = teamsServerItem([{ ...server, shared: false }], server);
  assert.equal(item.op, 'edit');
  assert.equal(item.server.shared, false);
});

test('an entry saved without the setting, and a new one, are written shared', () => {
  const { shared: _unset, ...older } = server;
  assert.equal(teamsServerItem([older], server).server.shared, true);
  assert.equal(teamsServerItem([], server).server.shared, true);
});
