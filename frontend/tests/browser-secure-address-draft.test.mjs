import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

// Text in the address field of a secure tab, typed text included, must not stay
// there when an ordinary tab comes to the front: the window can be captured then.
const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true, url: 'http://localhost/' });
for (const key of ['window', 'document', 'navigator', 'Element', 'Node', 'HTMLElement', 'Event', 'MutationObserver', 'requestAnimationFrame', 'cancelAnimationFrame', 'getComputedStyle']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
}
globalThis.ResizeObserver = dom.window.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} };
globalThis.IS_REACT_ACT_ENVIRONMENT = true;
const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
test.after(() => vite.close());
const React = await import('react');
const { act } = React;
const { createRoot } = await import('react-dom/client');
const { BrowserSurface } = await vite.ssrLoadModule('/src/browser/BrowserSurface.tsx');
const { initialBrowserState } = await vite.ssrLoadModule('/src/browser/browserClient.ts');

const tabs = [
  { id: 'open', title: 'Open', url: 'https://open.example/' },
  { id: 'shop', title: 'Shop', url: 'https://shop.example/' },
  { id: 'sec', title: 'Claims', url: 'https://bank.example/claim', secure: true },
];
const view = (id) => ({ ...initialBrowserState, attached: true, target_id: 'target', generation: 1, tabs, active_tab_id: id, url: tabs.find((t) => t.id === id).url });

async function typedThenSwitched(from, to) {
  const root = createRoot(document.getElementById('root'));
  const show = (id) => act(async () => root.render(React.createElement(BrowserSurface, {
    hostRef: { current: null }, attachedNote: '', browser: { state: view(id), error: '', control: async () => ({}) } })));
  const field = () => document.querySelector('[data-browser-chatbar-input]');
  await show(from);
  await act(async () => {
    field().focus();
    Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, 'value').set.call(field(), 'claim 4921');
    field().dispatchEvent(new dom.window.Event('input', { bubbles: true }));
  });
  assert.equal(field().value, 'claim 4921');
  await show(to);
  const value = field().value;
  await act(async () => root.unmount());
  return value;
}

test('text typed in a secure tab leaves the address field with the tab', async () => {
  assert.equal(await typedThenSwitched('sec', 'open'), 'https://open.example/');
});

test('text typed in an ordinary tab is kept across a switch, as before', async () => {
  assert.equal(await typedThenSwitched('open', 'shop'), 'claim 4921');
});
