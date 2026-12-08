// gormlin_bugs:640 follow-up: a retained diff too long for one shell message is
// read a page at a time. The pane gets the first rows with the change, and the
// existing "Show the next ... lines" control reads the next page when pressed.
import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true, url: 'http://localhost/' });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'MouseEvent', 'navigator', 'MutationObserver']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
}
globalThis.IS_REACT_ACT_ENVIRONMENT = true;
const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
const React = await import('react');
const { act } = React;
const { createRoot } = await import('react-dom/client');
const { ReviewDiffFile } = await vite.ssrLoadModule('/src/review/ReviewDiffFile.tsx');
const { REVIEW_DIFF_FIRST_ROWS, REVIEW_DIFF_MORE_ROWS } = await vite.ssrLoadModule('/src/review/reviewDiffWindow.ts');
test.after(() => vite.close());

const TOTAL = REVIEW_DIFF_FIRST_ROWS + REVIEW_DIFF_MORE_ROWS + 500;
const all = [{ kind: 'hunk', text: `@@ -1,1 +1,${TOTAL - 1} @@` },
  ...Array.from({ length: TOTAL - 1 }, (_, i) => ({ kind: 'added', text: `row ${i + 1}`, new_line: i + 1 }))];
const file = { path: 'blank.txt', disposition: 'modified', before_sha256: 'b', after_sha256: 'a', before_mode: '100644', after_mode: '100644',
  binary: false, added: TOTAL - 1, removed: 0 };
const firstPage = { path: 'blank.txt', binary: false, added: TOTAL - 1, removed: 0, lines: all.slice(0, REVIEW_DIFF_FIRST_ROWS), offset: 0, total_lines: TOTAL };

async function mount(loadRows) {
  const host = document.getElementById('root');
  const root = createRoot(host);
  await act(async () => root.render(React.createElement(ReviewDiffFile, { file, diff: firstPage, index: 0, total: 1, elementRef: () => {}, loadRows })));
  const painted = () => [...host.querySelectorAll('.reviewDiff__text')].map((cell) => cell.textContent);
  const button = () => host.querySelector('.reviewFile__more');
  const press = async () => { await act(async () => { button().dispatchEvent(new MouseEvent('click', { bubbles: true })); }); await act(async () => {}); };
  return { host, root, painted, button, press };
}

test('each press reads the next page from the host and the label counts every row, read or not', async () => {
  const calls = [];
  const view = await mount(async (offset, limit) => { calls.push([offset, limit]); return all.slice(offset, offset + limit); });
  assert.equal(view.painted().length, REVIEW_DIFF_FIRST_ROWS);
  assert.equal(view.button().textContent, `Show the next ${REVIEW_DIFF_MORE_ROWS.toLocaleString('en-US')} of ${(TOTAL - REVIEW_DIFF_FIRST_ROWS).toLocaleString('en-US')} remaining lines`);
  await view.press();
  assert.deepEqual(calls, [[REVIEW_DIFF_FIRST_ROWS, REVIEW_DIFF_MORE_ROWS]]);
  assert.equal(view.painted().length, REVIEW_DIFF_FIRST_ROWS + REVIEW_DIFF_MORE_ROWS);
  assert.equal(view.button().textContent, 'Show the remaining 500 lines');
  await view.press();
  assert.deepEqual(calls.at(-1), [REVIEW_DIFF_FIRST_ROWS + REVIEW_DIFF_MORE_ROWS, 500]);
  assert.deepEqual(view.painted(), all.map((line) => line.text), 'every row, in order, exactly once');
  assert.equal(view.button(), null);
  await act(async () => view.root.unmount());
});

test('a page the host refuses is shown with its cause and the control stays to try again', async () => {
  let refuse = true;
  const view = await mount(async (offset, limit) => {
    if (refuse) throw new Error('ERR-REVIEW-DIFF-PAGE-TOO-LARGE: This page of the diff is 40000000 UTF-16 units, over the 33554432-unit limit for one reply.');
    return all.slice(offset, offset + limit);
  });
  await view.press();
  assert.match(view.host.querySelector('[role="alert"]').textContent, /40000000 UTF-16 units, over the 33554432-unit limit/);
  assert.equal(view.painted().length, REVIEW_DIFF_FIRST_ROWS, 'no rows are made up for a page that was not read');
  assert.equal(view.button().disabled, false);
  refuse = false;
  await view.press();
  assert.equal(view.host.querySelector('[role="alert"]'), null);
  assert.equal(view.painted().length, REVIEW_DIFF_FIRST_ROWS + REVIEW_DIFF_MORE_ROWS);
  await act(async () => view.root.unmount());
});
