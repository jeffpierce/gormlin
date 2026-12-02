// Switching between two long conversations (gormlin_bugs:548). Drives the real Transcript inside the real
// TranscriptViewport, keyed by conversation exactly like ChatSurface, through switches. The layout shim
// behaves like the browser where it matters: rows lay out at their real height (not the 120 px estimate),
// a scrollTop write fires its scroll event at the next frame, and ResizeObserver reports real heights.
import { after, test } from 'node:test';
import assert from 'node:assert/strict';
import { JSDOM } from 'jsdom';
import React from 'react';
import { createIsolatedVite } from './fixtures/isolatedVite.mjs';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator', 'MutationObserver'])
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
globalThis.CustomEvent = dom.window.CustomEvent;
globalThis.CSS = { escape: (value) => String(value).replace(/[^a-zA-Z0-9_-]/g, '\\$&') };
Object.defineProperty(dom.window, 'CSS', { configurable: true, value: globalThis.CSS });
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

const VIEWPORT = 600; const TOP_PAD = 24; const BOTTOM_PAD = 42;
const grown = new Map();
const realHeight = (id) => grown.get(id) ?? 200 + (Number(/\d+$/.exec(id ?? '')?.[0] ?? 0) % 5) * 70;
let observers = [];
class FrameResizeObserver {
  constructor(callback) { this.callback = callback; this.targets = new Set(); this.seen = new Map(); observers.push(this); }
  observe(target) { this.targets.add(target); }
  disconnect() { this.targets.clear(); this.seen.clear(); }
}
globalThis.ResizeObserver = FrameResizeObserver;
Object.defineProperty(dom.window, 'ResizeObserver', { configurable: true, value: FrameResizeObserver });
const scroller = () => document.querySelector('.transcriptViewport__scroller');
const rowTop = (wrapper) => TOP_PAD + Number.parseFloat(wrapper.style.top || '0') - (scroller()?._top ?? 0);
Object.defineProperty(dom.window.HTMLElement.prototype, 'getBoundingClientRect', { configurable: true, value() {
  let top = 0; let height = 0;
  if (this === scroller()) height = VIEWPORT;
  else if (this.matches('.gormlinTranscript__window')) top = TOP_PAD - (scroller()?._top ?? 0);
  else if (this.dataset.transcriptWindowRowId !== undefined) { top = rowTop(this); height = realHeight(this.dataset.transcriptWindowRowId); }
  else if (this.dataset.transcriptRowId !== undefined) { top = rowTop(this.parentElement); height = realHeight(this.dataset.transcriptRowId); }
  return { x: 0, y: top, top, bottom: top + height, left: 0, right: 800, width: 800, height, toJSON() {} };
} });
function scrollHeight() {
  const window = document.querySelector('.gormlinTranscript__window');
  let bottom = Number.parseFloat(window?.style.height || '0');
  for (const row of document.querySelectorAll('[data-transcript-window-row-id]'))
    bottom = Math.max(bottom, Number.parseFloat(row.style.top || '0') + realHeight(row.dataset.transcriptWindowRowId));
  return TOP_PAD + bottom + BOTTOM_PAD;
}

const vite = await createIsolatedVite();
after(async () => { await vite.close(); dom.window.close(); });
const { Transcript } = await vite.ssrLoadModule('/src/shell/Transcript.tsx');
const { TranscriptViewport } = await vite.ssrLoadModule('/src/shell/TranscriptViewport.tsx');
const { createRoot } = await import('react-dom/client');
const { flushSync } = await import('react-dom');
const h = React.createElement;
const rows = (conversation, count, prefix = 'm') => Array.from({ length: count }, (_, index) => ({ id: `${conversation}-${prefix}${index}`,
  role: index % 2 ? 'assistant' : 'user', segments: [{ kind: 'text', id: `${conversation}-${prefix}${index}-s`, text: `Message ${index}` }] }));
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

/** Two conversations in one chat surface; the viewport is keyed by conversation like ChatSurface.tsx. */
function shell() {
  observers = []; grown.clear();
  const chats = { a: { messages: rows('a', 80), prependCount: 0, revision: 0 }, b: { messages: rows('b', 90), prependCount: 0, revision: 0 } };
  let active = 'a'; let rerender = () => undefined;
  function Harness() {
    const [, setTick] = React.useState(0);
    rerender = () => setTick((tick) => tick + 1);
    const chat = chats[active];
    const history = { hasOlder: true, loading: false, failure: null, prependCount: chat.prependCount,
      load: async () => { await Promise.resolve(); chat.messages = [...rows(active, 10, `older${chat.prependCount}-`), ...chat.messages];
        chat.prependCount += 1; flushSync(() => rerender()); }, refresh: async () => undefined };
    return h(TranscriptViewport, { key: `${active}:attachment`, positionKey: active, revision: `${chat.messages.length}:${chat.revision}`, olderHistory: history },
      h(Transcript, { messages: chat.messages, renderToolCall: () => null }));
  }
  const root = createRoot(document.getElementById('root'));
  let pendingScroll = false;
  function install() {
    const element = scroller();
    if (element._installed) return;
    element._installed = true; element._top = 0;
    Object.defineProperties(element, {
      clientHeight: { configurable: true, get: () => VIEWPORT },
      scrollHeight: { configurable: true, get: scrollHeight },
      scrollTop: { configurable: true, get() { return this._top; }, set(value) {
        const next = Math.max(0, Math.min(value, scrollHeight() - VIEWPORT));
        if (next !== this._top) { this._top = next; pendingScroll = true; }
      } },
    });
  }
  /** One browser frame: the coalesced scroll event, then ResizeObserver deliveries. */
  function frame() {
    install();
    const element = scroller();
    let work = false;
    if (element._top > Math.max(0, scrollHeight() - VIEWPORT)) { element._top = Math.max(0, scrollHeight() - VIEWPORT); pendingScroll = true; }
    if (pendingScroll) { pendingScroll = false; work = true; flushSync(() => element.dispatchEvent(new Event('scroll'))); }
    for (const observer of [...observers]) {
      const entries = [];
      for (const target of observer.targets) {
        if (!target.isConnected) continue;
        const id = target.dataset.transcriptWindowRowId;
        const size = id !== undefined ? realHeight(id) : target.classList.contains('gormlinTranscript__measure') ? scrollHeight() : VIEWPORT;
        if (observer.seen.get(target) === size) continue;
        observer.seen.set(target, size);
        entries.push({ target, contentRect: { height: size } });
      }
      if (entries.length) { work = true; flushSync(() => observer.callback(entries)); }
    }
    return work;
  }
  function settle() { for (let i = 0; i < 60 && frame(); i += 1); }
  flushSync(() => root.render(h(Harness))); install(); settle();
  return {
    chats,
    switchTo(id) { active = id; flushSync(() => rerender()); install(); settle(); },
    update(fn) { fn(chats[active], chats); flushSync(() => rerender()); settle(); },
    async loadOlder() { flushSync(() => scroller().querySelector('.transcriptViewport__history button').click()); await sleep(5); settle(); },
    async userScrollTo(top) {
      flushSync(() => scroller().dispatchEvent(new dom.window.WheelEvent('wheel', { deltaY: top < scroller().scrollTop ? -400 : 400, bubbles: true })));
      scroller().scrollTop = top; settle(); await sleep(200); settle();
    },
    position() {
      const element = scroller();
      const article = [...element.querySelectorAll('[data-transcript-row-id]')].find((row) => row.getBoundingClientRect().bottom > 0);
      const last = chats[active].messages.at(-1).id;
      const lastRow = element.querySelector(`[data-transcript-row-id="${last}"]`);
      return { anchor: article?.dataset.transcriptRowId, offset: Math.round(article?.getBoundingClientRect().top ?? NaN),
        fromBottom: Math.round(element.scrollHeight - element.scrollTop - VIEWPORT),
        latestVisible: Boolean(lastRow && lastRow.getBoundingClientRect().bottom <= VIEWPORT + 1) };
    },
    close() { flushSync(() => root.unmount()); },
  };
}
const atLatest = (position, what) => assert.ok(position.fromBottom <= 1 && position.latestVisible, `${what}: at the latest (${JSON.stringify(position)})`);

test('first open and coming back to a chat left at the bottom both land on the latest, with what arrived meanwhile', () => {
  const s = shell();
  try {
    atLatest(s.position(), 'first open of a');
    s.switchTo('b');
    atLatest(s.position(), 'first open of b');
    s.update((_, chats) => { chats.a.messages = [...chats.a.messages, ...rows('a', 2, 'new')]; });
    s.switchTo('a');
    atLatest(s.position(), 'back to a after two new messages arrived away');
    for (let i = 0; i < 8; i += 1) { s.switchTo(i % 2 ? 'a' : 'b'); }
    atLatest(s.position(), 'after eight fast switches');
  } finally { s.close(); }
});

test('a chat left scrolled up comes back to the same message at the same offset', async () => {
  const s = shell();
  try {
    await s.userScrollTo(scroller().scrollTop - 4000);
    const left = s.position();
    assert.ok(left.fromBottom > 1000, `the user scrolled well away from the bottom (${JSON.stringify(left)})`);
    s.switchTo('b');
    s.switchTo('a');
    const back = s.position();
    assert.deepEqual({ anchor: back.anchor, offset: back.offset }, { anchor: left.anchor, offset: left.offset },
      `same message, same offset (left ${JSON.stringify(left)}, back ${JSON.stringify(back)})`);
  } finally { s.close(); }
});

test('streaming keeps a following chat at the latest and an anchored chat in place across switches', async () => {
  const s = shell();
  try {
    await s.userScrollTo(scroller().scrollTop - 3000);
    const left = s.position();
    s.switchTo('b');
    for (let i = 1; i <= 4; i += 1) s.update((chat) => { grown.set(chat.messages.at(-1).id, 300 + i * 120); chat.revision += 1; });
    atLatest(s.position(), 'b follows its own streaming turn');
    s.update((_, chats) => { chats.a.messages = [...chats.a.messages, ...rows('a', 1, 'live')]; });
    s.switchTo('a');
    const back = s.position();
    assert.deepEqual({ anchor: back.anchor, offset: back.offset }, { anchor: left.anchor, offset: left.offset }, 'a kept its place while its turn streamed');
    s.update((chat) => { chat.messages = [...chat.messages, ...rows('a', 1, 'live2')]; });
    s.update((_, chats) => { chats.b.messages = [...chats.b.messages, ...rows('b', 2, 'live')]; });
    s.switchTo('b');
    atLatest(s.position(), 'b at the latest, including replies streamed while away');
  } finally { s.close(); }
});

test('older history prepended while reading keeps the message, and so does the next switch back', async () => {
  const s = shell();
  try {
    await s.userScrollTo(scroller().scrollTop - 3500);
    const left = s.position();
    await s.loadOlder();
    assert.equal(s.chats.a.messages[0].id, 'a-older0-0', 'Load older messages actually prepended a page');
    const afterPrepend = s.position();
    s.switchTo('b');
    s.switchTo('a');
    const back = s.position();
    assert.deepEqual([afterPrepend.anchor, back.anchor, back.offset], [left.anchor, left.anchor, left.offset],
      `anchor kept through prepend and switch (left ${JSON.stringify(left)}, prepend ${JSON.stringify(afterPrepend)}, back ${JSON.stringify(back)})`);
  } finally { s.close(); }
});

test('empty follow-mode visit preserves the reading position through switches', async () => {
  const s = shell();
  try {
    await s.userScrollTo(scroller().scrollTop - 4000);
    const left = s.position();
    assert.ok(left.fromBottom > 1000);
    s.switchTo('b');
    const savedMessages = s.chats.a.messages;
    s.update((_, chats) => { chats.a.messages = []; });
    s.switchTo('a');
    assert.equal(scroller().querySelectorAll('[data-transcript-row-id]').length, 0);
    s.switchTo('b');
    s.update((_, chats) => { chats.a.messages = savedMessages; });
    s.switchTo('a');
    const back = s.position();
    assert.deepEqual({ anchor: back.anchor, offset: back.offset }, { anchor: left.anchor, offset: left.offset });
  } finally { s.close(); }
});
