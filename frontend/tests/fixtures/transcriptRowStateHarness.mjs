// Shared jsdom + Vite + real Transcript harness for the row-state identity regressions.
// The measurement shim mirrors transcript-window-regressions.test.mjs (deterministic layout, no timers).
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
export const vite = await createServer({ configFile: './vite.config.ts', server: { middlewareMode: true }, appType: 'custom' });
export async function shutdown() { await vite.close(); dom.window.close(); }
export const { Transcript } = await vite.ssrLoadModule('/src/shell/Transcript.tsx');
export const { TranscriptViewport } = await vite.ssrLoadModule('/src/shell/TranscriptViewport.tsx');
export const { ToolCallRow } = await vite.ssrLoadModule('/src/shell/ToolCallRow.tsx');
export const historyResultExpand = await vite.ssrLoadModule('/src/shell/historyResultExpand.ts');
export const { createRoot } = await import('react-dom/client');
export const { flushSync } = await import('react-dom');
export const h = React.createElement;
export const makeRows = (count) => Array.from({ length: count }, (_, index) => ({
  id: `m${index}`, role: index % 2 ? 'assistant' : 'user',
  segments: [{ kind: 'text', id: `s${index}`, text: `Message ${index}` }],
}));

/** A real Transcript inside a real TranscriptViewport. `set` replaces the whole message list. */
export function fixture(count = 100, renderToolCall = () => null, props = {}) {
  resizeObservers = [];
  measuredHeights.clear(); forcedGroupHeights.clear();
  const root = createRoot(document.getElementById('root'));
  const ref = React.createRef();
  function Harness() {
    const [messages, setMessages] = React.useState([]);
    React.useImperativeHandle(ref, () => ({ set: setMessages, snapshot: () => messages }), [messages]);
    const history = { hasOlder: false, loading: false, failure: null, prependCount: 0, load: async () => undefined, refresh: async () => undefined };
    return h(TranscriptViewport, { revision: `${messages.length}`, olderHistory: history },
      h(Transcript, { messages, renderToolCall, ...props }));
  }
  flushSync(() => root.render(h(Harness)));
  const scroller = document.querySelector('.transcriptViewport__scroller');
  Object.defineProperties(scroller, {
    clientHeight: { configurable: true, get: () => 600 },
    scrollTop: { configurable: true, get() { return this._testScrollTop ?? 0; }, set(value) { this._testScrollTop = value; } },
    scrollHeight: { configurable: true, get() { return Number.parseFloat(document.querySelector('.gormlinTranscript__window')?.style.height || '0') + 42; } },
  });
  flushSync(() => ref.current.set(makeRows(count)));
  const scrollTo = (top) => { scroller.scrollTop = top; flushSync(() => scroller.dispatchEvent(new Event('scroll'))); };
  scrollTo(0);
  return { root, ref, scroller, scrollTo,
    /** Replaces the message list and shows the start of the transcript. */
    show(messages) { flushSync(() => ref.current.set(messages)); scrollTo(0); },
    /** Unmounts the first rows by scrolling to the end of a long transcript. */
    scrollAway() { scrollTo(7000); assert.equal(document.querySelector('[data-transcript-row-id="m0"]'), null, 'first rows actually unmounted'); },
    scrollToStart() { scrollTo(0); },
    async close() { flushSync(() => root.unmount()); } };
}

/** Lets pending promise continuations (fetch, digest) run to completion. */
export async function settle(times = 12) { for (let i = 0; i < times; i++) await new Promise((resolve) => setTimeout(resolve, 0)); }

