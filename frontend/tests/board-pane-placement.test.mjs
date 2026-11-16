// Which conversation a Board pane shows: place, replace, move, give back, a conversation leaving the
// window, and the placement surviving a restart through the shell's saved layout.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./fixtures/boardPanePlacementEntry.ts', import.meta.url)), formats: ['es'], fileName: 'board-pane-placement' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { placeOnPane, giveBackPane, dropClosedConversations, readBoardPanePlacements, paneShowing, readShellLayout, saveShellLayout } =
  await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

test('placing shows the conversation; placing on a full pane replaces it; placing elsewhere moves it', () => {
  const placed = placeOnPane({}, 'board', 'c-1');
  assert.deepEqual(placed, { placements: { board: 'c-1' }, decision: 'placed' });
  const replaced = placeOnPane(placed.placements, 'board', 'c-2');
  assert.deepEqual(replaced, { placements: { board: 'c-2' }, decision: 'replaced', replaced: 'c-1' });
  const both = placeOnPane(replaced.placements, 'review', 'c-1').placements;
  assert.deepEqual(both, { board: 'c-2', review: 'c-1' });
  const moved = placeOnPane(both, 'review', 'c-2');
  assert.deepEqual(moved, { placements: { review: 'c-2' }, decision: 'moved', replaced: 'c-1', movedFrom: 'board' });
  assert.equal(paneShowing(moved.placements, 'c-2'), 'review');
  assert.equal(placeOnPane(moved.placements, 'review', 'c-2').decision, 'unchanged');
});

test('giving a pane back clears only that pane and names what it showed', () => {
  assert.deepEqual(giveBackPane({ board: 'c-1', review: 'c-2' }, 'board'), { placements: { review: 'c-2' }, conversationId: 'c-1' });
  assert.deepEqual(giveBackPane({ review: 'c-2' }, 'board'), { placements: { review: 'c-2' } });
});

test('a conversation that left the window gives its pane back, but nothing is given back before the tabs are restored', () => {
  const placements = { board: 'c-1', review: 'c-2' };
  assert.deepEqual(dropClosedConversations(placements, null), { placements, removed: [] });
  assert.deepEqual(dropClosedConversations(placements, new Set(['c-2', 'c-3'])),
    { placements: { review: 'c-2' }, removed: [{ pane: 'board', conversationId: 'c-1' }] });
  assert.equal(dropClosedConversations(placements, new Set(['c-1', 'c-2'])).placements, placements);
});

test('saved placements are read back after a restart; damaged ones are left out', () => {
  const stored = new Map();
  globalThis.window = { localStorage: { getItem: (key) => stored.get(key) ?? null, setItem: (key, value) => stored.set(key, value) } };
  try {
    saveShellLayout({ ...readShellLayout(), reviewLayout: 'side', boardPanes: { board: 'c-1', review: 'c-2' } });
    const restored = readShellLayout();
    assert.deepEqual(restored.boardPanes, { board: 'c-1', review: 'c-2' });
    assert.equal(restored.reviewLayout, 'side');
    stored.set('gormlin.shell.layout.v1', JSON.stringify({ boardPanes: { board: 'c-1', review: 'c-1', teams: 'c-9' } }));
    assert.deepEqual(readShellLayout().boardPanes, { board: 'c-1' });
    stored.set('gormlin.shell.layout.v1', JSON.stringify({ boardPanes: ['c-1'] }));
    assert.deepEqual(readShellLayout().boardPanes, {});
  } finally { delete globalThis.window; }
  assert.deepEqual(readBoardPanePlacements({ board: '', review: 42 }), {});
});
