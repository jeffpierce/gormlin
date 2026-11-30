import { after, test } from 'node:test';
import assert from 'node:assert/strict';
import { JSDOM } from 'jsdom';
import React from 'react';
import { createServer } from 'vite';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator', 'MutationObserver'])
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
globalThis.CustomEvent = dom.window.CustomEvent;
globalThis.CSS = { escape: (value) => String(value).replace(/[^a-zA-Z0-9_-]/g, '\\$&') };
Object.defineProperty(dom.window, 'CSS', { configurable: true, value: globalThis.CSS });
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

let resizeObservers = [];
const measuredHeights = new Map();
const forcedGroupHeights = new Map();
class DeterministicResizeObserver {
  constructor(callback) { this.callback = callback; this.targets = new Set(); resizeObservers.push(this); }
  observe(target) { this.targets.add(target); }
  disconnect() { this.targets.clear(); }
}
globalThis.ResizeObserver = DeterministicResizeObserver;
Object.defineProperty(dom.window, 'ResizeObserver', { configurable: true, value: DeterministicResizeObserver });
Object.defineProperty(dom.window.HTMLElement.prototype, 'getBoundingClientRect', { configurable: true, value() {
  const scroller = document.querySelector('.transcriptViewport__scroller');
  const scrollTop = scroller?._testScrollTop ?? 0;
  let top = 0; let height = 0;
  if (this === scroller) height = 600;
  else if (this.matches('.gormlinTranscript__window')) top = 24 - scrollTop;
  else if (this.dataset.transcriptGroup !== undefined) {
    top = 24 + Number.parseFloat(this.style.top || '0') - scrollTop;
    height = forcedGroupHeights.get(Number(this.dataset.transcriptGroup)) ?? this.querySelectorAll('[data-transcript-row-id]').length * 120;
  } else if (this.dataset.transcriptWindowRowId !== undefined) {
    top = 24 + Number.parseFloat(this.style.top || '0') - scrollTop;
    height = measuredHeights.get(this.dataset.transcriptWindowRowId) ?? 120;
  } else if (this.dataset.transcriptRowId !== undefined) {
    const wrapper = this.parentElement;
    if (wrapper?.dataset.transcriptWindowRowId !== undefined)
      top = 24 + Number.parseFloat(wrapper.style.top || '0') - scrollTop;
    else {
      const peers = [...(wrapper?.querySelectorAll('[data-transcript-row-id]') ?? [])];
      top = 24 + Number.parseFloat(wrapper?.style.top || '0') + peers.indexOf(this) * 138 - scrollTop;
    }
    height = measuredHeights.get(this.dataset.transcriptRowId) ?? 120;
  }
  return { x: 0, y: top, top, bottom: top + height, left: 0, right: 800, width: 800, height, toJSON() {} };
} });

const vite = await createServer({ configFile: './vite.config.ts', server: { middlewareMode: true }, appType: 'custom' });
after(async () => { await vite.close(); dom.window.close(); });
const { Transcript } = await vite.ssrLoadModule('/src/shell/Transcript.tsx');
const { TranscriptViewport } = await vite.ssrLoadModule('/src/shell/TranscriptViewport.tsx');
const { ToolCallRow } = await vite.ssrLoadModule('/src/shell/ToolCallRow.tsx');
const { createRoot } = await import('react-dom/client');
const { flushSync } = await import('react-dom');
const h = React.createElement;
const makeRows = (count) => Array.from({ length: count }, (_, index) => ({
  id: `m${index}`, role: index % 2 ? 'assistant' : 'user',
  segments: [{ kind: 'text', id: `s${index}`, text: `Message ${index}` }],
}));

function fixture(count = 100, renderToolCall = () => null, pendingInbox) {
  resizeObservers = [];
  measuredHeights.clear(); forcedGroupHeights.clear();
  const root = createRoot(document.getElementById('root'));
  const ref = React.createRef();
  function Harness() {
    const [messages, setMessages] = React.useState([]);
    const [prependCount, setPrependCount] = React.useState(0);
    const [revision, setRevision] = React.useState(0);
    React.useImperativeHandle(ref, () => ({ set: setMessages, snapshot: () => messages,
      delta() { setMessages((old) => old.map((message, index) => index === old.length - 1
        ? { ...message, segments: [{ kind: 'text', id: `delta-${revision}`, text: `streamed ${revision}` }] } : message)); setRevision((n) => n + 1); },
      prepend() {
      setMessages((old) => [...Array.from({ length: 10 }, (_, i) => ({ id: `older${prependCount}-${i}`, role: 'user', segments: [{ kind: 'text', id: `o${prependCount}-${i}`, text: 'Older history' }] })), ...old]);
      setPrependCount((value) => value + 1);
    } }), [messages, prependCount, revision]);
    const history = { hasOlder: true, loading: false, failure: null, prependCount,
      load: async () => ref.current.prepend(), refresh: async () => undefined };
    return h(TranscriptViewport, { revision: `${messages.length}:${revision}`, olderHistory: history },
      h(Transcript, { messages, renderToolCall, pendingInbox }));
  }
  flushSync(() => root.render(h(Harness)));
  const scroller = document.querySelector('.transcriptViewport__scroller');
  Object.defineProperties(scroller, {
    clientHeight: { configurable: true, get: () => 600 },
    scrollTop: { configurable: true, get() { return this._testScrollTop ?? 0; }, set(value) { this._testScrollTop = value; } },
    scrollHeight: { configurable: true, get() { return Number.parseFloat(document.querySelector('.gormlinTranscript__window')?.style.height || '0') + 42; } },
  });
  flushSync(() => ref.current.set(makeRows(count)));
  return { root, ref, scroller, async close() { flushSync(() => root.unmount()); } };
}

function visibleOffset(scroller, id) {
  const row = [...scroller.querySelectorAll('[data-transcript-row-id]')].find((node) => node.dataset.transcriptRowId === id);
  assert.ok(row, `${id} must be mounted`);
  return row.getBoundingClientRect().top - scroller.getBoundingClientRect().top;
}

function fireResize(target, height) {
  const observer = resizeObservers.find((candidate) => candidate.targets.has(target));
  assert.ok(observer, 'row is observed for height changes');
  if (target.dataset.transcriptWindowRowId) measuredHeights.set(target.dataset.transcriptWindowRowId, height);
  if (target.dataset.transcriptGroup !== undefined) forcedGroupHeights.set(Number(target.dataset.transcriptGroup), height);
  flushSync(() => observer.callback([{ target, contentRect: { height } }]));
}

test('follow mode remains pinned after streamed row growth and tail resize', async () => {
  const f = fixture(100);
  try {
    flushSync(() => f.ref.current.delta());
    assert.ok(f.scroller.scrollTop >= f.scroller.scrollHeight - f.scroller.clientHeight - 1, 'streamed tail content keeps follow mode pinned');
    const tail = [...f.scroller.querySelectorAll('[data-transcript-row-id]')].at(-1);
    const target = tail.closest('[data-transcript-window-row-id], [data-transcript-group]');
    fireResize(target, target.dataset.transcriptGroup !== undefined ? 120 * 20 + 18 * 19 + 300 : 420);
    assert.ok(f.scroller.scrollTop >= f.scroller.scrollHeight - f.scroller.clientHeight - 1, 'tail resize keeps the viewport at bottom');
  } finally { await f.close(); }
});

test('height growth above a scrolled-back anchor preserves its committed viewport offset', async () => {
  const f = fixture(100);
  try {
    f.scroller.scrollTop = f.scroller.querySelector('[data-transcript-group]') ? 5050 : 41 * 138 + 53;
    flushSync(() => f.scroller.dispatchEvent(new Event('scroll')));
    const before = visibleOffset(f.scroller, 'm41');
    const target = f.scroller.querySelector('[data-transcript-group="1"]') ??
      [...f.scroller.querySelectorAll('[data-transcript-window-row-id]')].find((row) => row.dataset.transcriptWindowRowId === 'm35');
    fireResize(target, target.dataset.transcriptGroup !== undefined ? 120 * 20 + 300 : 420);
    const after = visibleOffset(f.scroller, 'm41');
    assert.ok(Math.abs(after - before) <= 1, `anchor offset is unchanged after new positions commit (before ${before}, after ${after}, top ${f.scroller.scrollTop})`);
  } finally { await f.close(); }
});

test('older prepend and follow-up row measurement preserve anchor offset and focused row', async () => {
  const f = fixture(100);
  try {
    f.scroller.scrollTop = 4477;
    flushSync(() => f.scroller.dispatchEvent(new Event('scroll')));
    f.scroller.scrollTop += visibleOffset(f.scroller, 'm32') + 37;
    flushSync(() => f.scroller.dispatchEvent(new Event('scroll')));
    const anchorOffset = visibleOffset(f.scroller, 'm32');
    const focused = [...f.scroller.querySelectorAll('[data-transcript-row-id]')].find((row) => row.dataset.transcriptRowId === 'm32');
    focused.focus();
    flushSync(() => f.scroller.querySelector('.transcriptViewport__history button').click());
    assert.equal(f.ref.current.snapshot()[0]?.id, 'older0-0', 'Load older messages actually prepends the page');
    const afterPrepend = visibleOffset(f.scroller, 'm32');
    const focusAfterPrepend = document.activeElement === focused;
    const older = f.scroller.querySelector('[data-transcript-group="1"]') ??
      [...f.scroller.querySelectorAll('[data-transcript-window-row-id]')].find((row) => row.dataset.transcriptWindowRowId === 'm31');
    const beforeMeasure = visibleOffset(f.scroller, 'm32');
    fireResize(older, older.dataset.transcriptGroup !== undefined ? 120 * 20 + 300 : 150);
    const afterMeasure = visibleOffset(f.scroller, 'm32');
    const focusAfterMeasure = document.activeElement === focused;
    assert.deepEqual({ prependOffset: Math.abs(afterPrepend - anchorOffset) <= 1,
      measuredOffset: Math.abs(afterMeasure - beforeMeasure) <= 1, focusAfterPrepend, focusAfterMeasure },
    { prependOffset: true, measuredOffset: true, focusAfterPrepend: true, focusAfterMeasure: true });
  } finally { await f.close(); }
});

test('keyboard reveal mounts and focuses a row outside the current window', async () => {
  const f = fixture(100);
  try {
    f.scroller.scrollTop = 0;
    flushSync(() => f.scroller.dispatchEvent(new Event('scroll')));
    assert.equal(f.scroller.querySelector('[data-transcript-row-id="m90"]'), null);
    flushSync(() => f.scroller.querySelector('.gormlinTranscript__window').dispatchEvent(
      new CustomEvent('gormlin-transcript-reveal', { detail: 'm90' })));
    const target = f.scroller.querySelector('[data-transcript-row-id="m90"]');
    assert.ok(target, 'revealed row is mounted');
    assert.equal(document.activeElement, target, 'revealed row receives keyboard focus');
  } finally { await f.close(); }
});

test('user disclosures, tool audit and queued-message edit state survive virtual row unmount/remount', async () => {
  const pendingChip = { item: { item_id: 'queued-0', state: 'pending', origin: 'operator', content: { blocks: [{ type: 'text', text: 'queued text' }] } }, held: true };
  const pendingInbox = { chips: [pendingChip], busy: false, interrupt: async () => undefined, escape: () => false,
    edit: async () => undefined, remove: async () => ({}), retry: async () => undefined, restore: async () => undefined,
    returnUndelivered: async () => undefined, pauseEdit: () => undefined, cancelEdit: () => undefined };
  const renderToolCall = (_segment, context) => h(ToolCallRow, {
    status: { kind: 'completed', word: 'Completed', textColorToken: 'text-success' }, name: 'shell', summary: 'Completed', detail: 'output',
    rowStateKey: context.rowStateKey,
  });
  const f = fixture(100, renderToolCall, pendingInbox);
  try {
    const messages = makeRows(100);
    messages[0].inboxItemIDs = ['queued-0'];
    messages[0].segments = [{ kind: 'thinking', id: 'thinking-0', text: 'private reasoning' }];
    messages[1].segments = [{ kind: 'inbox', id: 'worker-1', itemIDs: ['worker-result'], origin: 'agent', deliveryState: 'delivered',
      childResult: { kind: 'child_result.v1', result_id: 'worker-result' }, text: JSON.stringify({ schema_version: 'gormlin.work.child-result-input.v1', observation: {
        schema_version: 'gormlin.work.child-result.v1', result_id: 'worker-result', outcome: 'completed',
        child: { standing_agent_id: 'agent:scout' }, response: { blocks: [{ type: 'text', text: 'done' }] },
        transcript: { delivery: 'final_text_only.v1', tool_calls: 0, final_text: 'done' },
      } }), images: [] }];
    messages[2].segments = [{ kind: 'tool-call', id: 'audit-2', toolCall: {} }];
    flushSync(() => f.ref.current.set(messages));
    f.scroller.scrollTop = 0;
    flushSync(() => f.scroller.dispatchEvent(new Event('scroll')));
    const thinking = document.querySelector('[data-transcript-row-id="m0"] button[aria-expanded]');
    const worker = document.querySelector('[data-transcript-row-id="m1"] .toolCallRow__toggle');
    assert.ok(thinking && worker, 'thinking and worker rows mounted at the start');
    flushSync(() => { thinking.click(); worker.click(); });
    const tool = document.querySelector('[data-transcript-row-id="m2"] .toolCallRow__toggle');
    assert.ok(tool, 'tool row mounted');
    flushSync(() => tool.click());
    const audit = document.querySelector('[data-transcript-row-id="m2"] .toolCallRow__resultDetails');
    assert.ok(audit, 'tool audit disclosure mounted after opening the tool row');
    flushSync(() => audit.querySelector('summary').click());
    assert.equal(document.querySelector('[data-transcript-row-id="m0"] button[aria-expanded]').getAttribute('aria-expanded'), 'false');
    assert.equal(document.querySelector('[data-transcript-row-id="m1"] .toolCallRow__toggle').getAttribute('aria-expanded'), 'true');
    assert.equal(document.querySelector('[data-transcript-row-id="m2"] .toolCallRow__toggle').getAttribute('aria-expanded'), 'true');
    assert.equal(document.querySelector('[data-transcript-row-id="m2"] .toolCallRow__resultDetails').open, true);

    const pendingDetails = document.querySelector('[data-transcript-row-id="m0"] .pendingInbox__actions');
    flushSync(() => pendingDetails.querySelector('summary').click());
    flushSync(() => pendingDetails.querySelector('button').click());
    assert.equal(document.querySelector('[data-transcript-row-id="m0"] textarea[aria-label="Edit pending message"]').value, 'queued text');

    const outsideFocus = document.createElement('button'); document.body.append(outsideFocus); outsideFocus.focus();
    assert.equal(document.activeElement, outsideFocus, 'focus moved outside the transcript before scrolling');
    f.scroller.scrollTop = 7000;
    flushSync(() => f.scroller.dispatchEvent(new Event('scroll')));
    assert.equal(document.querySelector('[data-transcript-row-id="m0"]'), null, 'old rows actually unmounted');
    f.scroller.scrollTop = 0;
    flushSync(() => f.scroller.dispatchEvent(new Event('scroll')));
    assert.equal(document.querySelector('[data-transcript-row-id="m0"] button[aria-expanded]').getAttribute('aria-expanded'), 'false');
    assert.equal(document.querySelector('[data-transcript-row-id="m1"] .toolCallRow__toggle').getAttribute('aria-expanded'), 'true');
    assert.equal(document.querySelector('[data-transcript-row-id="m2"] .toolCallRow__toggle').getAttribute('aria-expanded'), 'true');
    assert.equal(document.querySelector('[data-transcript-row-id="m2"] .toolCallRow__resultDetails').open, true);
    const restoredPendingDetails = document.querySelector('[data-transcript-row-id="m0"] .pendingInbox__actions');
    assert.equal(restoredPendingDetails.open, true);
    assert.equal(document.querySelector('[data-transcript-row-id="m0"] textarea[aria-label="Edit pending message"]').value, 'queued text');
    outsideFocus.remove();
  } finally { await f.close(); }
});
