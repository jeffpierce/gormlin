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
const { WebSearchKeyCard } = await vite.ssrLoadModule('/src/admin/WebSearchKeyCard.tsx');
test.after(() => vite.close());

test('the DuckDuckGo box shows the saved value, saves only itself and keeps a typed key', async () => {
  const general = { web_search_brave_key_configured: true, web_search_duckduckgo_fallback: false };
  const patches = [];
  const client = new Proxy({
    readConfig: async () => ({ general: { ...general } }),
    applyConfig: async ({ patch }) => { patches.push(patch); Object.assign(general, patch.general); return { outcome: 'applied' }; },
  }, { get: (target, name) => target[name] ?? (() => () => undefined) });
  const settle = () => act(async () => { await new Promise((resolve) => setTimeout(resolve, 20)); });
  const root = createRoot(document.getElementById('root'));
  await act(async () => { root.render(React.createElement(WebSearchKeyCard, { client })); });
  await settle();
  const box = document.querySelector('input[type="checkbox"]');
  const key = document.querySelector('input[type="password"]');
  assert.equal(box.closest('label').textContent.trim(), "Use DuckDuckGo when Brave can't answer");
  assert.equal(box.checked, false);
  await act(async () => {
    Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, 'value').set.call(key, 'typed');
    key.dispatchEvent(new dom.window.Event('input', { bubbles: true }));
  });
  await act(async () => { box.click(); });
  await settle();
  assert.deepEqual(patches, [{ general: { web_search_duckduckgo_fallback: true } }]);
  assert.equal(box.checked, true);
  assert.equal(key.value, 'typed');
  await act(async () => { root.unmount(); });
});
