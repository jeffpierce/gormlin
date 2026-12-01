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
  const html = renderToStaticMarkup(React.createElement(BrowserPageAccess, {
    prompts: [{
      id: '7',
      origin: 'https://example.test',
      permissions: ['geolocation'],
      tab_id: '',
      content_revision: 2,
      callback_state: 'unknown',
      recovery_state: '',
      recovery_detail: 'Answer not confirmed. Ask again if you still want it.',
    }, {
      id: '8',
      origin: 'https://answer.example.test',
      permissions: ['camera'],
      tab_id: '',
      content_revision: 3,
      callback_state: 'consumed',
      recovery_state: '',
      recovery_detail: 'Answer sent.',
    }, {
      id: '9',
      origin: 'https://denied.example.test',
      permissions: ['microphone'],
      tab_id: '',
      content_revision: 4,
      callback_state: 'consumed',
      recovery_state: '',
      recovery_detail: '',
    }],
    popups: [],
    rules: [],
    rulesOpen: false,
    onRulesClose: () => {},
    activeTabId: '',
    disabled: false,
    onAction: () => {},
  }));
  assert.match(html, /Answer not confirmed\. Ask again if you still want it\./);
  assert.match(html, /Not granted\. Ask again if you still want it\./);
  assert.match(html, /Answer sent\./);
  assert.doesNotMatch(html, /Not granted\. Ask again if you still want it\.\./);
  assert.doesNotMatch(html, /exact native effect context|Original delivery is unconfirmed|Retry current settings|Finish cleanup/);
} finally {
  await vite.close();
  dom.window.close();
}
