// An agent puts a change in the What changes pane (dag review_show, or a change
// it proposed from its conversation): the pane opens on it, reads each file's
// lines only as the file nears the visible part, and the person can close it.
import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true, url: 'http://localhost/' });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'MouseEvent', 'navigator', 'MutationObserver', 'requestAnimationFrame', 'cancelAnimationFrame']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
}
globalThis.ResizeObserver = class { observe() {} disconnect() {} };
/** Stands in for layout: a test says which files are near the visible part. */
let watcher;
globalThis.IntersectionObserver = class {
  constructor(report, options) { this.report = report; this.options = options; this.seen = new Map(); watcher = this; }
  observe(element) { this.seen.set(element.dataset.file, element); }
  unobserve(element) { this.seen.delete(element.dataset.file); }
  disconnect() { this.seen.clear(); }
  near(keys, isIntersecting = true) { this.report(keys.map((key) => ({ target: this.seen.get(key), isIntersecting }))); }
};
globalThis.IS_REACT_ACT_ENVIRONMENT = true;
const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
const React = await import('react');
const { act } = React;
const { createRoot } = await import('react-dom/client');
const { useReviewPane } = await vite.ssrLoadModule('/src/review/useReviewPane.ts');
const { ReviewPane } = await vite.ssrLoadModule('/src/review/ReviewPane.tsx');
test.after(() => vite.close());

const MANY = 400;
const file = (path, extra = {}) => ({ path, disposition: 'added', before_sha256: '', after_sha256: '', before_mode: '', after_mode: '100644', binary: false, added: 3, removed: 0, ...extra });
const range = { proposal_id: 'range', run_id: 'shown-range', intent: 'Everything since Monday', state: 'shown', needs_person: false, revision: 1, digest: '', created_at: '2026-12-23T21:00:00Z',
  repository: 'C:/repo', base_commit: '47a03bbb6aaa', head_commit: 'd0e2d31a1bbb', agent_display_name: 'Prime',
  files: [...Array.from({ length: MANY }, (_, i) => file(`src/file-${i}.ts`)), file('art/logo.png', { binary: true, added: 0, size: 2048 }), file('data/huge.json', { too_large: true, added: 90000, size: 5 * 1024 * 1024 })] };
const proposed = { ...range, proposal_id: 'chat', run_id: 'chat-1', intent: 'Rename the widget', state: 'proposed', needs_person: true, digest: 'd1', files: [file('src/widget.ts')] };

async function mount(change) {
  const listeners = new Set(), queries = [];
  let state = { ...change }, sequence = 0, told = false;
  const push = (topic, scope) => listeners.forEach((fn) => fn({ schema_version: 'gormlin.state.changed.v1', payload: { topic, scope, revision: 0, sequence: ++sequence } }));
  const client = {
    subscribeEvents: (fn) => { listeners.add(fn); return () => listeners.delete(fn); },
    uiEvent: async () => ({}),
    reviewQuery: async (query) => {
      queries.push(query);
      if (query.action === 'shown') return told ? { proposal: { run_id: state.run_id, proposal_id: state.proposal_id }, has_more: false } : { has_more: false };
      if (query.action === 'list') return { proposals: query.run_id === state.run_id ? [state] : [], has_more: false };
      if (query.action === 'file') return { proposal: { ...state, files: undefined }, has_more: false, diff: { path: query.path, binary: false, added: 3, removed: 0, total_lines: 4,
        lines: [{ kind: 'hunk', text: '@@ -0,0 +1,3 @@' }, ...[1, 2, 3].map((n) => ({ kind: 'added', text: `${query.path} line ${n}`, new_line: n }))] } };
      return { proposal: state, actions: [], has_more: false };
    },
    reviewCommand: async (command) => { state = { ...state, state: 'rejected', needs_person: false, revision: 2 }; setTimeout(() => push('review', state.run_id)); return { task_id: 't', command_id: command.command_id, proposal_id: state.proposal_id, action: command.action, state: 'rejected' }; },
  };
  let opened = 0;
  const NONE = [];
  function Pane() {
    const pane = useReviewPane(client, true, 'run-1', NONE, true, () => { opened += 1; });
    return React.createElement(ReviewPane, { model: pane.review, onClose: pane.onClose });
  }
  const host = document.getElementById('root'), root = createRoot(host);
  const settle = async () => { for (let i = 0; i < 12; i += 1) await act(async () => { await new Promise((resolve) => setTimeout(resolve, 2)); }); };
  await act(async () => root.render(React.createElement(Pane)));
  await settle();
  assert.match(host.textContent, /No change to review/);
  told = true;
  await act(async () => push('review.shown', ''));
  await settle();
  roots.push(root);
  const buttons = () => [...host.querySelectorAll('.reviewPane__actions button')].map((button) => button.textContent);
  const press = async (label) => { const button = [...host.querySelectorAll('button')].find((item) => item.textContent === label); assert.ok(button, `no ${label} button`); await act(async () => button.dispatchEvent(new MouseEvent('click', { bubbles: true }))); await settle(); };
  return { host, buttons, press, settle, opened: () => opened, reads: () => queries.filter((query) => query.action === 'file').map((query) => query.path) };
}
const roots = [];
test.afterEach(async () => { for (const root of roots.splice(0)) await act(async () => root.unmount()); });

test('a commit range opens for reading: no approval buttons, one scroll of every file, lines read as a file comes near, and Close', async () => {
  const view = await mount(range);
  assert.equal(view.opened(), 1);
  assert.match(view.host.textContent, /Everything since Monday/);
  assert.match(view.host.textContent, /47a03bbb6\.\.d0e2d31a1 · shown by Prime/);
  assert.match(view.host.textContent, new RegExp(`${MANY + 2} files`));
  assert.deepEqual(view.buttons(), ['Close']);
  assert.equal(view.host.querySelectorAll('.reviewFile').length, MANY + 2, 'every file has its place in the scroll');
  assert.deepEqual(view.reads(), [], 'the index arrives before any lines');
  assert.equal(view.host.querySelector('.reviewFile__pending').style.height, '4lh', 'the lines hold their place');
  assert.match(view.host.querySelector('[aria-label="art/logo.png"]').textContent, /Binary file · added · 2\.0 KB/);
  assert.match(view.host.querySelector('[aria-label="data/huge.json"]').textContent, /Large file, its lines are not shown · added · 5\.0 MB/);

  await act(async () => watcher.near(['src/file-0.ts', 'src/file-1.ts', 'art/logo.png', 'data/huge.json']));
  await view.settle();
  assert.deepEqual(view.reads(), ['src/file-0.ts', 'src/file-1.ts']);
  assert.match(view.host.querySelector('[aria-label="src/file-1.ts"]').textContent, /src\/file-1\.ts line 3/);

  await view.press('Close');
  assert.match(view.host.textContent, /No change to review/);
});

test('dragging past many files reads only those still near when their turn comes', async () => {
  const view = await mount(range);
  const passed = Array.from({ length: 200 }, (_, i) => `src/file-${i}.ts`);
  await act(async () => { watcher.near(passed); watcher.near(passed, false); watcher.near(['src/file-300.ts']); });
  await view.settle();
  assert.ok(view.reads().length <= 5, `${view.reads().length} files read`);
  assert.ok(view.reads().includes('src/file-300.ts'));
});

test("a change an agent proposed from its conversation opens with its name and the approval buttons, and leaves once decided", async () => {
  const view = await mount(proposed);
  assert.match(view.host.textContent, /Prime proposed this change/);
  assert.ok(view.buttons().includes('Approve change'));
  assert.ok(view.buttons().includes('Close'));
  await view.press('Approve change');
  assert.equal(view.host.querySelector('.reviewPane__approve'), null);
});
