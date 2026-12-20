import assert from 'node:assert/strict';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import { JSDOM } from 'jsdom';
import React, { act } from 'react';
import { createRoot } from 'react-dom/client';
import reactPlugin from '@vitejs/plugin-react';
import { createServer } from 'vite';

test('chat copies email addresses without navigating or copying mail headers', async (t) => {
  const server = await createServer({ root: fileURLToPath(new URL('../../', import.meta.url)), configFile: false, plugins: [reactPlugin()], server: { middlewareMode: true }, optimizeDeps: { noDiscovery: true } });
  t.after(() => server.close());
  const { TranscriptMarkdown } = await server.ssrLoadModule('/src/shell/TranscriptMarkdown.tsx');
  const dom = new JSDOM('<div id="root"></div>');
  const { window } = dom;
  const { document, navigator } = window;
  for (const [key, value] of Object.entries({ window, document, navigator, IS_REACT_ACT_ENVIRONMENT: true }))
    Object.defineProperty(globalThis, key, { configurable: true, value });
  const copied = [], opened = [];
  navigator.clipboard = { writeText: async text => copied.push(text) };
  const root = createRoot(document.querySelector('#root'));
  t.after(async () => { await act(() => root.unmount()); window.close(); });
  const text = '**one.two.4729@example.com** [Support](mailto:help+tag@example.com?subject=Hello) [Web](https://example.com)';
  await act(() => root.render(React.createElement(TranscriptMarkdown, { text, onOpenLink: url => opened.push(url) })));
  assert.doesNotMatch(document.body.textContent, /unavailable/);
  assert.match(document.body.textContent, /Support.*help\+tag@example.com/);
  for (const button of document.querySelectorAll('button')) await act(async () => button.click());
  assert.deepEqual(copied, ['one.two.4729@example.com', 'help+tag@example.com']);
  assert.deepEqual(opened, []);
  document.querySelector('a').click();
  assert.deepEqual(opened, ['https://example.com/']);
});
