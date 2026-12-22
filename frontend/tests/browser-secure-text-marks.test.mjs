import assert from 'node:assert/strict';
import test from 'node:test';
import { JSDOM } from 'jsdom';
import { createServer } from 'vite';

// The shell's report that a secure page's text is gone looks for marked
// elements, so everything it draws of such a page must carry the mark.
const dom = new JSDOM('<!doctype html><html><body></body></html>', { url: 'http://localhost/' });
for (const key of ['window', 'document', 'navigator', 'Element']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : dom.window[key] });
}
const vite = await createServer({ configFile: false, server: { middlewareMode: true }, appType: 'custom', logLevel: 'silent' });
test.after(() => vite.close());
const { renderPermission, renderChrome } = await vite.ssrLoadModule('/tests/fixtures/browserSecureTextMarksRender.tsx');

test('a secure page\'s permission request is marked, an ordinary one is not', () => {
  const secure = renderPermission({ secure: true });
  assert.ok(secure.includes('bank.example'), secure);
  assert.match(secure, /<section[^>]*data-secure-text=""/);
  assert.doesNotMatch(renderPermission({}), /data-secure-text/);
});

test('the chrome is marked while a secure tab is on stage', () => {
  assert.match(renderChrome(true), /<div class="browser-chrome" data-secure-text="">/);
  assert.doesNotMatch(renderChrome(false), /data-secure-text/);
});
