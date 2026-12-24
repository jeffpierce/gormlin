// A task held because the worktree of its next start could not be made has no attempt for that start, and often no
// attempt at all. Jobs still offers Retry and Cancel for it, and both send their command.
import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true, url: 'http://localhost/' });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator', 'MutationObserver']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true;
const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
const React = await import('react');
const { act } = React;
const { createRoot } = await import('react-dom/client');
const { taskMenuItems } = await vite.ssrLoadModule('/src/control-plane/taskMenuItems.ts');
const { DAGJobsTaskDetails } = await vite.ssrLoadModule('/src/control-plane/DAGJobsTaskDetails.tsx');
const { taskControls } = await vite.ssrLoadModule('/src/control-plane/taskControls.ts');
test.after(() => vite.close());

const completed = { attempt_id: 'att-1', ordinal: 1, state: 'completed', work_origin_id: 'w', child: { conversation_id: '', standing_agent_id: 'agent:worker' }, child_receipt_id: 'r',
  config_revision: 1, results: [], dependencies: [], cancel_requested: false, created_at: '2026-12-23T10:00:00Z' };
const task = (extra = {}) => ({ task_id: 'task-1', state: 'held', reason: 'worktree_add', worktree_held: true, attempts: [],
  spec: { key: 'build', title: 'Build', standing_agent_id: 'agent:worker', instructions: 'Do it.', depends_on: [] }, ...extra });
const held = { 'never started': task(), 'an attempt a review ordered': task({ current_attempt_id: 'att-1', attempts: [completed] }) };
const run = (t) => ({ run_id: 'run-1', title: 'Run', state: 'held', stop_requested: false, tasks: [t], logs: [] });

for (const [name, item] of Object.entries(held)) {
  test(`${name}: the menu offers Retry and Cancel, and both reach the host`, () => {
    const sent = [];
    const context = { run: run(item), holds: [], selectedTaskId: 'task-1', taskActions: { issue: async (command) => { sent.push(command); } }, onSelectTask() {}, onOpenBoard() {}, onOpenConversation: async () => {}, revealTask() {} };
    const items = taskMenuItems(context, item);
    for (const key of ['retry', 'cancel']) items.find((choice) => choice.key === key)?.run();
    assert.deepEqual(sent.map((command) => [command.action, command.run_id, command.task_id]), [['retry', 'run-1', 'task-1'], ['cancel', 'run-1', 'task-1']]);
  });

  test(`${name}: the task details have the same two buttons`, async () => {
    const sent = [];
    const root = createRoot(document.getElementById('root'));
    await act(async () => { root.render(React.createElement(DAGJobsTaskDetails, { client: {}, run: run(item), task: item, agents: [], hasHold: false,
      taskActions: { scope: null, receipt: null, error: null, pending: null, issue: async (command) => { sent.push(command.action); } }, onOpenConversation: async () => {}, onOpenBoard() {}, onSelectTask() {} })); });
    for (const label of ['Start fresh retry', 'Cancel task']) {
      const button = [...document.querySelectorAll('button')].find((node) => node.textContent === label);
      assert.ok(button, `no button ${label}`);
      await act(async () => { button.dispatchEvent(new dom.window.MouseEvent('click', { bubbles: true })); });
    }
    assert.deepEqual(sent, ['retry', 'cancel']);
    assert.match(document.body.textContent, /Its git worktree could not be made/);
    await act(async () => { root.unmount(); });
  });
}

test('a task that waits for something else, or was cancelled, offers what the host takes', () => {
  assert.equal(taskControls({ task: task({ worktree_held: undefined, reason: 'admission_refused' }) }).canRetry, false);
  const cancelled = taskControls({ task: task({ worktree_held: undefined, state: 'cancelled', reason: 'cancelled_while_held', current_attempt_id: 'att-1', attempts: [completed] }) });
  assert.deepEqual([cancelled.canRetry, cancelled.canCancel], [false, false], 'its attempt completed: the host has nothing to retry');
});
