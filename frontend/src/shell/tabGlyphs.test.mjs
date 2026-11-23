import assert from 'node:assert/strict';
import test from 'node:test';
import { load, stubs } from './tabTestKit.mjs';

const signals = await load('./backgroundTabSignals.ts', { './conversationControllerState': stubs.controllerState });
const { chatTabState } = await import(signals);
const { tabsFor } = await import(await load('./conversationViewProjection.ts', { './backgroundTabSignals': signals }));

const live = (state, operation_id = 'op-1') => ({ operation_id, state, conversation_id: 'x' });
const tab = (over = {}) => ({ id: 'x', title: 'Title x', attachment: null, hydrated: false, messages: [], operations: [],
  liveOperations: [], signal: null, unread: 0, muted: false, ...over });

test('a dormant tab shows working and waiting from the host-pushed live operations, and nothing else', () => {
  assert.equal(chatTabState(undefined), null, 'no controller yet: no glyph');
  assert.equal(chatTabState(tab()), null);
  assert.equal(chatTabState(tab({ liveOperations: [live('running')] })), 'working');
  assert.equal(chatTabState(tab({ liveOperations: [live('queued')] })), 'working');
  assert.equal(chatTabState(tab({ liveOperations: [live('cancelling')] })), 'working');
  assert.equal(chatTabState(tab({ liveOperations: [live('operator_wait')] })), 'waiting');
  assert.equal(chatTabState(tab({ liveOperations: [live('running'), live('operator_wait', 'op-2')] })), 'waiting');
});

test('a dormant tab ignores frame-derived operations it kept from before it was parked', () => {
  assert.equal(chatTabState(tab({ operations: [{ state: 'pending', operationId: 'op-old' }] })), null);
});

test('a dormant tab keeps an outcome signal seen while it was open', () => {
  assert.equal(chatTabState(tab({ signal: 'finished' })), 'finished');
  assert.equal(chatTabState(tab({ signal: 'failed', liveOperations: [live('running')] })), 'failed');
});

test('an opened tab keeps its frame-derived glyph rules', () => {
  const open = (over) => tab({ attachment: { attachment_id: 'a' }, hydrated: true, ...over });
  assert.equal(chatTabState(open({ operations: [{ state: 'pending', operationId: 'op-1' }] })), 'working');
  assert.equal(chatTabState(open({ operations: [{ state: 'held', operationId: 'op-1' }], liveOperations: [live('operator_wait')] })), 'waiting');
  assert.equal(chatTabState(open({ operations: [{ state: 'held', operationId: 'op-1' }] })), null, 'a held turn waits only while the host reports it');
  assert.equal(chatTabState(open({ signal: 'finished' })), 'finished');
});

test('the strip lists every saved tab: dormant tabs by catalog title, then a short id, with the loading flag', () => {
  const catalog = [{ conversation_id: 'b', title: 'Catalog b', is_current_agent_main: false }];
  const controllers = {
    a: tab({ id: 'a', title: 'Title a', attachment: { attachment_id: 'att' }, hydrated: true }),
    c: tab({ id: 'c', title: 'Title c', liveOperations: [live('running')] }),
  };
  const tabs = tabsFor(controllers, catalog, ['a', 'b', 'c', '0123456789abcdef'], 'a', new Set(['c']));
  assert.deepEqual(tabs.map((entry) => entry.id), ['a', 'b', 'c', '0123456789abcdef']);
  assert.deepEqual(tabs.map((entry) => entry.title), ['Title a', 'Catalog b', 'Title c', 'Conversation 01234567']);
  assert.deepEqual(tabs.map((entry) => entry.loading), [false, false, true, false]);
  assert.equal(tabs[2].signal, 'working');
  assert.equal(tabs[2].ariaLabel, 'Title c, opening, working');
  assert.equal(tabs[1].signal, undefined);
  assert.equal(tabs[0].ariaLabel, 'Title a');
});
