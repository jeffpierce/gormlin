import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true, url: 'http://localhost/' });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator', 'MutationObserver', 'localStorage', 'sessionStorage']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
}
const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
const React = await import('react');
const { Transcript } = await vite.ssrLoadModule('/src/shell/Transcript.tsx');
const { useLayoutToolCalls } = await vite.ssrLoadModule('/src/shell/useLayoutToolCalls.tsx');
const { projectConversationFrames } = await vite.ssrLoadModule('/src/shell/conversationFrameProjection.ts');
const { entryRows } = await vite.ssrLoadModule('/src/shell/transcriptCanonical.ts');
const { createRoot } = await import('react-dom/client');
const { flushSync } = await import('react-dom');
const framesFor = (operation, outcome, code) => {
  const frame = (id, sequence, schema, payload) => ({ frame_id: `${operation}-${id}`, conversation_id: 'conversation-a', conversation_sequence: sequence,
    operation_id: operation, schema_version: `gormlin.message.${schema}.v1`, created_at: '2026-10-16T20:00:00Z', payload });
  return projectConversationFrames([], [
    frame('accepted', 1, 'accepted', { state: 'accepted', command_id: `send-${operation}`, input: { blocks: [{ type: 'text', text: 'Do the work' }] } }),
    frame('result', 2, 'result', { outcome, error: { code, message: 'The turn was stopped by the operator.' } }),
  ]).messages;
};
const messages = [...framesFor('cancel-op', 'cancelled', 'ERR-CANCELLED'), ...framesFor('interrupt-op', 'interrupted', 'ERR-STREAM-TERMINAL-LOST')];
function Harness() {
  const renderToolCall = useLayoutToolCalls();
  return React.createElement(Transcript, { messages, renderToolCall });
}
function CanonicalHarness({ outcome }) {
  const renderToolCall = useLayoutToolCalls();
  const messages = entryRows([{ Outcome: outcome, Input: { blocks: [{ type: 'text', text: 'Do the work' }] } }]);
  return React.createElement(Transcript, { messages, renderToolCall });
}

test('mounted stopped turn shows plain wording and keeps its code in collapsed details', () => {
  const root = createRoot(document.getElementById('root'));
  try {
    flushSync(() => root.render(React.createElement(Harness)));
    const labels = [...document.querySelectorAll('.gormlinTranscript__outcome')];
    assert.equal(labels.length, 2);
    assert.deepEqual(labels.map((label) => label.lastChild.textContent), ['Stopped.', 'Stopped.']);
    const details = [...document.querySelectorAll('.gormlinTranscript__outcomeDetails')];
    assert.equal(details.length, 2);
    assert.ok(details.every((row) => !row.open));
    assert.deepEqual(details.map((row) => row.querySelector('summary').textContent), ['Technical details', 'Technical details']);
    assert.match(details[0].querySelector('p').textContent, /ERR-CANCELLED/);
    assert.match(details[1].querySelector('p').textContent, /ERR-STREAM-TERMINAL-LOST/);
    assert.doesNotMatch(document.getElementById('root').textContent, /Terminal outcome:|durable outcome:/);
  } finally { flushSync(() => root.unmount()); }
});

test('mounted canonical stopped row without an operation ID uses plain wording', () => {
  const root = createRoot(document.getElementById('root'));
  try {
    for (const outcome of ['cancelled', 'interrupted']) {
      flushSync(() => root.render(React.createElement(CanonicalHarness, { key: outcome, outcome })));
      const toggle = document.querySelector('.toolCallRow__toggle');
      assert.equal(toggle.querySelector('.toolCallRow__summary').textContent, 'Stopped.');
      assert.equal(toggle.querySelector('.toolCallRow__name').textContent, '');
      assert.equal(toggle.getAttribute('aria-label'), 'Stopped.');
      assert.equal(toggle.querySelector('.toolCallRow__status').getAttribute('aria-hidden'), 'true');
      assert.equal(toggle.getAttribute('aria-expanded'), 'false');
      flushSync(() => toggle.click());
      const technicalDetails = document.querySelector('.toolCallRow__resultDetails');
      assert.equal(technicalDetails.open, false);
      assert.match(technicalDetails.textContent, new RegExp('durable outcome: ' + outcome));
    }
  } finally { flushSync(() => root.unmount()); }
});

test.after(async () => { await vite.close(); dom.window.close(); });
