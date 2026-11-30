import { after, test } from 'node:test';
import assert from 'node:assert/strict';
import { createIsolatedVite } from './fixtures/isolatedVite.mjs';

const vite = await createIsolatedVite();
after(() => vite.close());
const { createRowStateStore, MAX_CACHED_ROW_VALUES } = await vite.ssrLoadModule('/src/shell/transcriptRowStore.ts');

const withCleanup = (store, ran, slot, identity, value) => {
  store.trackCleanup(slot, identity, () => ran.push(`${slot}:${identity}`));
  store.set(slot, identity, value);
};

test('the cap is 50,000 slots', () => assert.equal(MAX_CACHED_ROW_VALUES, 50_000));

test('eviction drops the least recently written slot first and runs its cleanup', () => {
  const store = createRowStateStore(3); const ran = [];
  for (const slot of ['a', 'b', 'c']) withCleanup(store, ran, slot, 'i', slot.toUpperCase());
  store.set('a', 'i', 'A2'); // a is now the most recently written; b is the oldest
  withCleanup(store, ran, 'd', 'i', 'D');
  assert.deepEqual(ran, ['b:i'], 'the evicted slot released what it held');
  assert.equal(store.get('b', 'i', 'gone'), 'gone', 'an evicted value is not handed back');
  assert.deepEqual(['a', 'c', 'd'].map((slot) => store.get(slot, 'i', null)), ['A2', 'C', 'D']);
  assert.equal(store.size(), 3);
});

test('a slot a mounted row subscribes to is never evicted; mounting counts as recent use', () => {
  const store = createRowStateStore(2); const ran = [];
  withCleanup(store, ran, 'a', 'i', 'A'); withCleanup(store, ran, 'b', 'i', 'B');
  const unsubscribe = store.subscribe('a', () => undefined);
  withCleanup(store, ran, 'c', 'i', 'C');
  assert.deepEqual(ran, ['b:i'], 'the oldest unmounted slot went, not the mounted one');
  assert.equal(store.get('a', 'i', null), 'A');
  withCleanup(store, ran, 'd', 'i', 'D');
  assert.deepEqual(ran, ['b:i', 'c:i']);
  unsubscribe();
  withCleanup(store, ran, 'e', 'i', 'E');
  assert.deepEqual(ran, ['b:i', 'c:i', 'a:i'], 'once unmounted it is evictable again');
});

test('a different identity replaces the entry, runs its cleanup, and reads as not loaded', () => {
  const store = createRowStateStore(); const ran = [];
  withCleanup(store, ran, 'row\u0000image', 'A', 'blob:A');
  assert.equal(store.get('row\u0000image', 'B', 'loading'), 'loading', 'B never sees A\'s value');
  store.observe('row\u0000image', 'B');
  store.trackCleanup('row\u0000image', 'B', () => ran.push('B'));
  assert.deepEqual(ran, ['row\u0000image:A'], 'A\'s resource is released when B takes the slot');
  assert.equal(store.get('row\u0000image', 'A', 'loading'), 'loading', 'A is gone, not parked');
});

test('a late write from an older identity is dropped and its fresh resource released', () => {
  const store = createRowStateStore(); const ran = [];
  withCleanup(store, ran, 'slot', 'A', 'a1');
  store.observe('slot', 'B');
  store.set('slot', 'A', 'late A');
  assert.equal(store.get('slot', 'A', 'initial'), 'a1', 'the entry was not overwritten');
  store.trackCleanup('slot', 'A', () => ran.push('late-A-resource'));
  assert.deepEqual(ran, ['late-A-resource'], 'a resource handed to a stale identity is released immediately');
  store.set('slot', 'B', 'b1');
  assert.equal(store.get('slot', 'B', null), 'b1');
});

test('an empty slot already belongs to the identity on screen: an older identity can neither write nor claim it', () => {
  const store = createRowStateStore(); const ran = [];
  store.observe('slot', 'B'); // B is mounted and has stored nothing yet
  store.set('slot', 'A', 'late A'); // A's reply lands first
  store.trackCleanup('slot', 'A', () => ran.push('late-A-resource'));
  assert.equal(store.get('slot', 'A', 'initial'), 'initial', 'A wrote nothing');
  assert.deepEqual(ran, ['late-A-resource'], "A's resource is released at once");
  store.set('slot', 'B', 'b1');
  assert.equal(store.get('slot', 'B', null), 'b1', "B's write is not discarded");
});

test('dispose releases every entry; a throwing cleanup does not stop the rest', () => {
  const store = createRowStateStore(); const ran = [];
  store.trackCleanup('x', '', () => { throw new Error('boom'); }); store.set('x', '', 1);
  withCleanup(store, ran, 'y', '', 2);
  store.dispose();
  assert.deepEqual(ran, ['y:']);
  assert.equal(store.size(), 0);
});
