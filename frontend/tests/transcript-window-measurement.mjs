// Real Transcript + TranscriptViewport mount; measures visible row count and streamed-update latency.
import { JSDOM } from 'jsdom';
import React from 'react';
import { performance } from 'node:perf_hooks';
import { createServer } from 'vite';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator', 'MutationObserver'])
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
globalThis.CustomEvent = dom.window.CustomEvent;
globalThis.CSS = { escape: (value) => String(value).replace(/[^a-zA-Z0-9_-]/g, '\\$&') };
Object.defineProperty(dom.window, 'CSS', { configurable: true, value: globalThis.CSS });
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
const vite = await createServer({ configFile: './vite.config.ts', server: { middlewareMode: true }, appType: 'custom' });
const { Transcript } = await vite.ssrLoadModule('/src/shell/Transcript.tsx');
const { TranscriptViewport } = await vite.ssrLoadModule('/src/shell/TranscriptViewport.tsx');
const { createRoot } = await import('react-dom/client');
const { flushSync } = await import('react-dom');
const h = React.createElement;
const makeRows = (turns) => Array.from({ length: turns * 2 }, (_, i) => ({
  id: `m${i}`, role: i % 2 ? 'assistant' : 'user', segments: [{ kind: 'text', id: `s${i}`, text: `Message ${i}` }],
}));
const root = createRoot(document.getElementById('root'));
const state = React.createRef();
let virtualScrollTop = 0;
Object.defineProperty(dom.window.HTMLElement.prototype, 'getBoundingClientRect', { configurable: true, value() {
  const scroller = document.querySelector('.transcriptViewport__scroller');
  let top = 0; let height = 0;
  if (this === scroller) height = 600;
  else if (this.matches('.gormlinTranscript__window')) top = 24 - virtualScrollTop;
  else if (this.dataset.transcriptWindowRowId !== undefined) {
    top = 24 + Number.parseFloat(this.style.top || '0') - virtualScrollTop; height = 120;
  } else if (this.dataset.transcriptRowId !== undefined) {
    top = 24 + Number.parseFloat(this.parentElement?.style.top || '0') - virtualScrollTop; height = 120;
  }
  return { x: 0, y: top, top, bottom: top + height, left: 0, right: 800, width: 800, height, toJSON() {} };
} });
function Harness() {
  const [messages, setMessages] = React.useState([]);
  const [revision, setRevision] = React.useState(0);
  const [prependCount, setPrependCount] = React.useState(0);
  React.useImperativeHandle(state, () => ({
    set(value) { setMessages(value); setRevision((n) => n + 1); },
    delta(n) { setMessages((old) => old.map((message, i) => i === old.length - 1
      ? { ...message, segments: [{ kind: 'text', id: `s${n}`, text: `stream ${n} ${'d'.repeat(n * 8)}` }] } : message)); setRevision((v) => v + 1); },
    prepend() { setMessages((old) => [...Array.from({ length: 10 }, (_, i) => ({ id: `older${prependCount}-${i}`, role: 'user', segments: [{ kind: 'text', id: `os${i}`, text: 'Older history' }] })), ...old]); setPrependCount((n) => n + 1); setRevision((n) => n + 1); },
  }), []);
  const olderHistory = { hasOlder: true, loading: false, failure: null, prependCount,
    load: async () => state.current.prepend(), refresh: async () => undefined };
  return h(TranscriptViewport, { revision: String(revision), olderHistory }, h(Transcript, { messages, renderToolCall: () => null }));
}
flushSync(() => root.render(h(Harness)));
const sample = (turns) => {
  const scroller = document.querySelector('.transcriptViewport__scroller');
  document.activeElement?.blur();
  const runMedians = [];
  let visibleRows = 0;
  for (let run = 0; run < 5; run += 1) {
    flushSync(() => state.current.set(makeRows(turns)));
    Object.defineProperties(scroller, {
      scrollHeight: { configurable: true, get: () => Number.parseFloat(document.querySelector('.gormlinTranscript__window')?.style.height || '0') + 42 },
      clientHeight: { configurable: true, get: () => 600 },
      scrollTop: { configurable: true, get: () => virtualScrollTop, set: (value) => { virtualScrollTop = value; } },
    });
    scroller.scrollTop = Math.max(0, scroller.scrollHeight - 600);
    flushSync(() => scroller.dispatchEvent(new Event('scroll')));
    const times = [];
    for (let i = 1; i <= 10; i += 1) {
      const start = performance.now(); flushSync(() => state.current.delta(run * 10 + i)); times.push(performance.now() - start);
      if (scroller.scrollTop < scroller.scrollHeight - 24) throw new Error('follow mode did not stay pinned after a streamed delta');
    }
    times.sort((a, b) => a - b);
    runMedians.push(times[5]);
    visibleRows = document.querySelectorAll('[data-msg-item]').length;
  }
  runMedians.sort((a, b) => a - b);
  const mounted = [...document.querySelectorAll('[data-transcript-row-id]')];
  scroller.scrollTop = Math.floor(scroller.scrollHeight / 2);
  flushSync(() => scroller.dispatchEvent(new Event('scroll')));
  const readingPosition = scroller.scrollTop;
  flushSync(() => state.current.delta(100));
  if (scroller.scrollTop !== readingPosition) throw new Error('scrolled-back position moved after new content');
  if (!document.querySelector('.transcriptViewport__jump')) throw new Error('scrolled-back update count was not shown');
  const viewportTop = scroller.getBoundingClientRect().top;
  const anchor = [...scroller.querySelectorAll('[data-transcript-row-id]')]
    .find((row) => row.getBoundingClientRect().bottom > viewportTop);
  const anchorId = anchor?.dataset.transcriptRowId;
  const anchorOffset = anchor ? anchor.getBoundingClientRect().top - viewportTop : null;
  flushSync(() => document.querySelector('.transcriptViewport__history button').click());
  if (!anchorId || !document.querySelector(`[data-transcript-row-id="${anchorId}"]`)) throw new Error('older page did not keep its reading anchor mounted');
  const restoredAnchor = anchorId ? [...scroller.querySelectorAll('[data-transcript-row-id]')]
    .find((row) => row.dataset.transcriptRowId === anchorId) : undefined;
  if (!restoredAnchor) throw new Error('older page did not keep its reading anchor mounted');
  if (Math.abs(restoredAnchor.getBoundingClientRect().top - viewportTop - anchorOffset) > 1)
    throw new Error('older page did not keep its visible reading position');
  const focused = [...document.querySelectorAll('[data-transcript-row-id]')].at(-1);
  if (focused?.getAttribute('tabindex') !== '-1' || !focused?.getAttribute('aria-label')?.includes('message')) throw new Error('transcript row role/label attributes changed');
  focused.focus(); scroller.scrollTop = 0; flushSync(() => scroller.dispatchEvent(new Event('scroll')));
  if (document.activeElement !== focused || !focused.isConnected) throw new Error('focus was lost when its row left the visible window');
  const navStart = document.querySelector('[data-transcript-row-id=\"m39\"]') ??
    [...document.querySelectorAll('[data-transcript-row-id]')].at(-1);
  const nextId = `m${Number(navStart.dataset.transcriptRowId.slice(1)) + 1}`;
  navStart.focus();
  flushSync(() => navStart.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true })));
  if (document.activeElement?.getAttribute('data-transcript-row-id') !== nextId) throw new Error(`keyboard navigation focused ${document.activeElement?.getAttribute('data-transcript-row-id') ?? document.activeElement?.tagName}, expected ${nextId}`);
  return { turns, runs: runMedians.length, visibleRows, componentsPerDelta: visibleRows, firstMounted: mounted[0]?.dataset.transcriptRowId,
    lastMounted: mounted.at(-1)?.dataset.transcriptRowId, followPinned: true, scrolledBackPreserved: true,
    newerNotice: true, olderAnchorRetained: true, rowLabelsKept: true, focusedRowRetained: true,
    keyboardReveal: true, medianMsPerDelta: runMedians[2].toFixed(3) };
};
console.log('Real Transcript + TranscriptViewport; five batches of 10 tail updates; componentsPerDelta is the mounted message-row count. Also asserts pinned follow and scrolled-back position/newer notice.');
const results = [50, 500, 2000].map(sample);
console.table(results);
console.log(`RESULT ${JSON.stringify(results)}`);
flushSync(() => root.unmount()); await vite.close(); dom.window.close();
