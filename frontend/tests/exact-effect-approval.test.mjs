import test from 'node:test';
import assert from 'node:assert/strict';
import React, { act } from 'react';
import { createRoot } from 'react-dom/client';
import { JSDOM } from 'jsdom';
import { createIsolatedVite } from './fixtures/isolatedVite.mjs';

const server = await createIsolatedVite();
const { AskUserDialog } = await server.ssrLoadModule('/src/shell/AskUserDialog.tsx');
test.after(() => server.close());

test('the global question card renders a literal exact effect and submits only a one-shot decision', async (t) => {
  const dom = new JSDOM('<!doctype html><div id="root"></div>');
  const globals = { window: dom.window, document: dom.window.document, HTMLElement: dom.window.HTMLElement,
    Node: dom.window.Node, requestAnimationFrame: (f) => setTimeout(f, 0), cancelAnimationFrame: clearTimeout,
    IS_REACT_ACT_ENVIRONMENT: true };
  const prior = Object.fromEntries(Object.keys(globals).map((key) => [key, Object.getOwnPropertyDescriptor(globalThis, key)]));
  for (const [key, value] of Object.entries(globals)) Object.defineProperty(globalThis, key, { configurable: true, value });
  const root = createRoot(document.getElementById('root'));
  t.after(async () => {
    await act(async () => root.unmount());
    dom.window.close();
    for (const [key, descriptor] of Object.entries(prior)) {
      if (descriptor) Object.defineProperty(globalThis, key, descriptor);
      else delete globalThis[key];
    }
  });
  const detail = 'Recipient: "To: person@example.test"\nContent: "<img src=not-a-request> Cc: test"\n';
  const answers = [];
  let reads = 0;
  let firstResolve;
  let onEvent;
  const first = new Promise((resolve) => { firstResolve = resolve; });
  const client = {
    async askUserPending() {
      if (++reads === 1) return first;
      return answers.length > 0 ? [] : [{ question_id: 'exact', conversation_id: 'different-chat', operation_id: 'op', tool_call_id: 'tool',
        question: 'Approve this message?', options: [{ label: 'Approve this action' }, { label: 'Deny' }],
        exact_effect: detail, secret: true, multiple: false, created_at: 'now' }];
    },
    diagnostics: { warn() {} },
    subscribeEvents(callback) { onEvent = callback; return () => {}; },
    async answerAskUser(answer) { answers.push(answer); return answer; },
  };
  await act(async () => root.render(React.createElement(AskUserDialog, { client, enabled: true })));
  // A background question arrives while a read with stale data is in flight.
  await act(async () => {
    onEvent({ schema_version: 'gormlin.state.changed.v1',
      payload: { topic: 'ask_user.pending', scope: 'global', sequence: 1 } });
    firstResolve([]);
  });
  assert.equal(reads, 2);
  const dialog = document.querySelector('[role="dialog"]');
  assert.equal(dialog.querySelector('pre').textContent, detail);
  assert.equal(dialog.querySelector('img, input, textarea'), null);
  const buttons = [...dialog.querySelectorAll('button')];
  assert.equal(buttons.some((button) => /always|conversation|type your own/i.test(button.textContent)), false);
  await act(async () => buttons.find((button) => button.textContent === 'Approve this action').click());
  assert.equal(answers.length, 1);
  assert.equal(answers[0].question_id, 'exact');
  assert.equal(answers[0].outcome, 'selected');
  assert.deepEqual(answers[0].selected, [0]);
  assert.equal(answers[0].text, undefined);
  assert.equal(document.querySelector('[role="dialog"]'), null);
});
