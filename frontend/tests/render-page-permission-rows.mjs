// Renders BrowserPageAccess for page-permission rows given as JSON on stdin (the
// wire rows the Go browser state route produced) and prints each visible row's
// text as a JSON array. Used by cmd/gormlin's projection test, and by hand.
import { JSDOM } from 'jsdom';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { createServer } from 'vite';

let input = '';
for await (const chunk of process.stdin) input += chunk;
const rows = JSON.parse(input);

const dom = new JSDOM('<!doctype html><html><body></body></html>');
for (const key of ['window', 'document', 'Element', 'HTMLElement', 'navigator']) {
  Object.defineProperty(globalThis, key, {
    configurable: true,
    value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key],
  });
}
const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
try {
  const { BrowserPageAccess } = await vite.ssrLoadModule('/src/browser/BrowserPageAccess.tsx');
  const html = renderToStaticMarkup(React.createElement(BrowserPageAccess, {
    prompts: rows, popups: [], rules: [], rulesOpen: false, onRulesClose: () => {},
    activeTabId: '', disabled: false, onAction: () => {},
  }));
  const rendered = new JSDOM(html).window.document;
  const texts = [...rendered.querySelectorAll('.browser-page-access__prompt > p:first-of-type')].map((row) => row.textContent.trim());
  process.stdout.write(JSON.stringify(texts));
} finally {
  await vite.close();
  dom.window.close();
}
