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
const { TaskRow } = await vite.ssrLoadModule('/src/dag/DAGRuns.tsx');
const { createRoot } = await import('react-dom/client');
const { flushSync } = await import('react-dom');
const task = { task_id: 'task-a', spec: { key: 'work', title: 'Do the work', standing_agent_id: 'agent', instructions: '', depends_on: [] },
  state: 'completed', current_attempt_id: 'attempt-private', attempts: [{ attempt_id: 'attempt-private', ordinal: 1, state: 'completed',
    work_origin_id: 'origin-private', child: { conversation_id: 'child-private', standing_agent_id: 'agent', head_id: 'head-private', generation: 2 },
    child_receipt_id: 'child-receipt-private', config_revision: 7, operation_id: 'operation-private', results: [{ result_id: 'result-private', receipt_id: 'result-receipt-private',
      sequence: 1, source: { kind: 'child', operation_id: 'operation-private', receipt_id: 'source-receipt-private' }, outcome: 'completed' }],
    dependencies: [{ task_id: 'dependency-task', attempt_id: 'dependency-attempt', result_id: 'dependency-result', receipt_id: 'dependency-receipt' }],
    cancel_requested: false, created_at: '2026-10-16T20:00:00Z', worktree: { worktree_id: 'worktree-private', state: 'offered',
      branch: 'private-branch', proposal_id: 'changeset-private' } }] };

test('mounted task details omit per-attempt IDs but retain worktree branch and changeset', () => {
  const root = createRoot(document.getElementById('root'));
  try {
    flushSync(() => root.render(React.createElement(TaskRow, { client: {}, task, taskById: new Map(), onControl: () => {}, onOpenChild: async () => {}, childOpenId: null, childOpenAvailable: false })));
    const shown = document.getElementById('root').textContent;
    for (const id of ['task-a', 'attempt-private', 'origin-private', 'child-private', 'head-private', 'child-receipt-private', 'operation-private', 'result-private', 'result-receipt-private', 'dependency-attempt', 'dependency-result', 'dependency-receipt', 'worktree-private']) {
      assert.equal(shown.includes(id), false, `unexpected ID in mounted task view: ${id}`);
    }
    assert.doesNotMatch(document.getElementById('root').innerHTML, /child-private|worktree-private/);
    assert.equal(document.querySelector('button[aria-label*="child-private"]'), null);
    assert.match(document.querySelector('button[aria-label^="Open child conversation"]').getAttribute('aria-label'), /Do the work/);
    assert.match(shown, /Do the work/);
    assert.match(shown, /branch private-branch · changeset changeset-private/);
  } finally {
    flushSync(() => root.unmount());
  }
});

test('mounted abandoned attempt omits only the duplicate outcome note and keeps the retry warning', () => {
  const abandoned = structuredClone(task);
  abandoned.state = 'interrupted';
  abandoned.attempts[0].state = 'interrupted';
  abandoned.attempts[0].results[0] = { ...abandoned.attempts[0].results[0], outcome: 'interrupted',
    source: { kind: 'ordinary_local_abandon', operation_id: 'operation-private', receipt_id: 'abandon-receipt' } };
  const previous = structuredClone(abandoned.attempts[0]);
  previous.attempt_id = 'old-abandoned-attempt';
  const current = structuredClone(abandoned.attempts[0]);
  current.attempt_id = 'current-abandoned-attempt';
  current.ordinal = 2;
  abandoned.current_attempt_id = current.attempt_id;
  abandoned.attempts = [previous, current];
  const root = createRoot(document.getElementById('root'));
  try {
    flushSync(() => root.render(React.createElement(TaskRow, { client: {}, task: abandoned, taskById: new Map(), onControl: () => {}, onOpenChild: async () => {}, childOpenId: null, childOpenAvailable: false })));
    const shown = document.getElementById('root').textContent;
    assert.doesNotMatch(shown, /This request was abandoned locally\. Its outcome is unknown\./);
    assert.match(shown, /The previous outcome is unknown\. Retrying may repeat external effects\./);
  } finally {
    flushSync(() => root.unmount());
  }
});

test.after(async () => { await vite.close(); dom.window.close(); });
