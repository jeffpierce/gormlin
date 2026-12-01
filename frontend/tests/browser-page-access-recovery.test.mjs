import assert from 'node:assert/strict';
import { JSDOM } from 'jsdom';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { createServer } from 'vite';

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
  const outcomeDetails = [
    ['confirmed', 'Answer sent.'],
    ['unconfirmed', 'Answer sent.'],
    ['native-completed', 'Answer sent.'],
    ['unknown', 'Answer not confirmed. Ask again if you still want it.'],
    ['denied', 'Not granted. Ask again if you still want it.'],
  ];
  const html = renderToStaticMarkup(React.createElement(BrowserPageAccess, {
    prompts: outcomeDetails.map(([id, recovery_detail], index) => ({
      id,
      origin: `https://${id}.example.test`,
      permissions: ['geolocation'],
      tab_id: '',
      content_revision: index + 1,
      callback_state: 'consumed',
      recovery_state: '',
      recovery_detail,
    })),
    popups: [],
    rules: [],
    rulesOpen: false,
    onRulesClose: () => {},
    activeTabId: '',
    disabled: false,
    onAction: () => {},
  }));
  const rendered = new JSDOM(html).window.document;
  const visibleRows = [...rendered.querySelectorAll('.browser-page-access__prompt > p:first-of-type')].map((row) => row.textContent.trim());
  const expectedRows = outcomeDetails.map(([id, detail]) => `${id}.example.test ${detail}`);
  assert.deepEqual(visibleRows, expectedRows);
  const liveText = rendered.querySelector('[role="status"][aria-live="polite"]').textContent;
  assert.equal(liveText, expectedRows.join(' '));
  assert.doesNotMatch(html, /Not granted\. Ask again if you still want it\.\./);
  assert.doesNotMatch(html, /exact native effect context|Original delivery is unconfirmed|Retry current settings|Finish cleanup/);
} finally {
  await vite.close();
  dom.window.close();
}
