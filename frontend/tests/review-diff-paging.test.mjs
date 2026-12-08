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
const { readReviewDiffRows } = await vite.ssrLoadModule('/src/review/reviewReadProjection.ts');
test.after(() => vite.close());

const TOTAL = REVIEW_DIFF_FIRST_ROWS + REVIEW_DIFF_MORE_ROWS + 500;
const all = [{ kind: 'hunk', text: `@@ -1,1 +1,${TOTAL - 1} @@` },
  ...Array.from({ length: TOTAL - 1 }, (_, i) => ({ kind: 'added', text: `row ${i + 1}`, new_line: i + 1 }))];
const file = { path: 'blank.txt', disposition: 'modified', before_sha256: 'b', after_sha256: 'a', before_mode: '100644', after_mode: '100644',
  binary: false, added: TOTAL - 1, removed: 0 };
const firstPage = { path: 'blank.txt', binary: false, added: TOTAL - 1, removed: 0, lines: all.slice(0, REVIEW_DIFF_FIRST_ROWS), offset: 0, total_lines: TOTAL };

async function mount(loadRows, onReload) {
  const host = document.getElementById('root');
  const root = createRoot(host);
  const render = (diff) => act(async () => root.render(React.createElement(ReviewDiffFile, { file, diff, index: 0, total: 1, elementRef: () => {}, loadRows, onReload })));
  await render(firstPage);
  const painted = () => [...host.querySelectorAll('.reviewDiff__text')].map((cell) => cell.textContent);
  const button = () => host.querySelector('.reviewFile__more');
  const click = async (element) => { await act(async () => { element.dispatchEvent(new MouseEvent('click', { bubbles: true })); }); await act(async () => {}); };
  const press = () => click(button());
  mounted.push(root);
  return { host, root, painted, button, press, click, render };
}
// A test that fails before its own unmount must not leave a root rendering into the shared document.
const mounted = [];
test.afterEach(async () => { for (const root of mounted.splice(0)) await act(async () => root.unmount()); });

// A same-digest refresh hands the mounted file a new first-page object.
const refreshedPage = () => ({ ...firstPage, lines: [...firstPage.lines] });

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
});

test('the in-place error shows its sentence; the code goes to diagnostics, not the hover title', async () => {
  const view = await mount(async () => { throw { code: 'ERR-REVIEW-DIFF-PAGE-TOO-LARGE', message: 'ERR-REVIEW-DIFF-PAGE-TOO-LARGE: This page of the diff is too large.' }; });
  await view.press();
  const alert = view.host.querySelector('[role="alert"]');
  assert.equal(alert.textContent, 'This page of the diff is too large.');
  assert.ok(alert.querySelector('[title]') === null, 'no code in a hover title');
  assert.doesNotMatch(alert.outerHTML, /ERR-/);
});

// Dot on #64: the refresh keeps the component mounted with a new first-page
// object, and the old setter rejected every page because it still held the old
// one, so the file stuck at the first rows.
test('after a same-digest refresh, Show more starts over from the new read and still reads every page', async () => {
  const calls = [];
  const view = await mount(async (offset, limit) => { calls.push([offset, limit]); return all.slice(offset, offset + limit); });
  await view.press();
  assert.equal(view.painted().length, REVIEW_DIFF_FIRST_ROWS + REVIEW_DIFF_MORE_ROWS);
  await view.render(refreshedPage());
  assert.equal(view.painted().length, REVIEW_DIFF_FIRST_ROWS, 'paging restarts with the new read');
  await view.press();
  assert.deepEqual(calls.at(-1), [REVIEW_DIFF_FIRST_ROWS, REVIEW_DIFF_MORE_ROWS]);
  assert.equal(view.painted().length, REVIEW_DIFF_FIRST_ROWS + REVIEW_DIFF_MORE_ROWS, 'stuck at the first rows after a refresh');
  await view.press();
  assert.deepEqual(view.painted(), all.map((line) => line.text));
});

test('a reply to a request made before the refresh is ignored, and the new read pages on its own', async () => {
  const pending = [];
  const view = await mount((offset, limit) => new Promise((resolve) => pending.push(() => resolve(all.slice(offset, offset + limit)))));
  await view.press();
  assert.equal(view.button().disabled, true);
  await view.render(refreshedPage());
  assert.equal(view.button().disabled, false, 'the new read is not busy with the old request');
  await act(async () => { pending.shift()(); });
  await act(async () => {});
  assert.equal(view.painted().length, REVIEW_DIFF_FIRST_ROWS, 'a superseded reply adds no rows');
  await view.press();
  await act(async () => { pending.shift()(); });
  await act(async () => {});
  assert.equal(view.painted().length, REVIEW_DIFF_FIRST_ROWS + REVIEW_DIFF_MORE_ROWS);
});

test('a stale page offers a reload of the change, not a retry of that offset', async () => {
  let reloads = 0;
  const calls = [];
  const view = await mount(async (offset, limit) => {
    calls.push([offset, limit]);
    throw { code: 'ERR-REVIEW-DIFF-STALE', message: 'This change was updated after it was opened, so these lines are no longer current. Reload the change to read its diff.' };
  }, () => { reloads += 1; });
  await view.press();
  assert.match(view.host.querySelector('[role="alert"]').textContent, /updated after it was opened/);
  assert.ok(view.button() === null, 'no Show more: the same offset cannot succeed');
  const reload = view.host.querySelector('.reviewFile__reload');
  assert.equal(reload?.textContent, 'Reload the change');
  await view.click(reload);
  assert.equal(reloads, 1);
  assert.equal(calls.length, 1, 'the stale offset is not read again');
  assert.equal(view.painted().length, REVIEW_DIFF_FIRST_ROWS);
});

test('a later page is pinned to the digest on screen, and a moved snapshot reads as stale', async () => {
  const proposal = { proposal_id: 'prop1', digest: 'd1', revision: 1 };
  const manifestFile = { path: 'blank.txt' };
  const queries = [];
  let digest = 'd1';
  const client = { reviewQuery: async (query) => { queries.push(query);
    return { proposal: { ...proposal, digest, revision: 2 }, diff: { ...firstPage, lines: all.slice(query.offset, query.offset + query.limit), offset: query.offset } }; } };
  const rows = await readReviewDiffRows(client, proposal, manifestFile, 500, 2);
  assert.equal(rows.length, 2);
  assert.equal(queries[0].digest, 'd1', 'the host is told which snapshot the page belongs to');
  digest = 'd2';
  await assert.rejects(readReviewDiffRows(client, proposal, manifestFile, 500, 2), (error) => error.code === 'ERR-REVIEW-DIFF-STALE');
});
