import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

// Jeff's browser UI nit (2026-11-29): the closing x covered most of a pinned tab, and a pinned tab cannot be closed
// without unpinning it. So a pinned tab offers no Close button at all and the whole tab stays the click target;
// an unpinned tab is unchanged. The strip's Delete key goes through the same onClose (Tabs.tsx), so its absence
// covers that route too.
async function load(path, name) {
  const built = await build({ configFile: false, logLevel: 'silent', esbuild: { jsx: 'automatic' },
    build: { write: false, minify: false, lib: { entry: fileURLToPath(new URL(path, import.meta.url)), formats: ['es'], fileName: name } } });
  const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((item) => item.type === 'chunk' && item.isEntry);
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
}
const { items, renderTabs } = await load('./fixtures/browserPinTabRender.tsx', 'browserpintab');

test('a pinned browser tab offers no Close button, and an unpinned one still does', () => {
  const built = items();
  const pinned = built.find((item) => item.id === 'page:pinned');
  const plain = built.find((item) => item.id === 'page:plain');
  assert.equal(pinned.pinned, true);
  assert.equal(pinned.onClose, undefined, 'a pinned tab carries no onClose, so neither the button nor Delete can close it');
  assert.equal(typeof plain.onClose, 'function', 'an unpinned tab still closes from the strip');

  const html = renderTabs();
  assert.equal((html.match(/class="tabs__tab-close"/g) ?? []).length, 1, 'only the unpinned tab draws a close button');
  assert.match(html, /aria-label="Close Plain tab"/);
  assert.doesNotMatch(html, /Close Pinned tab/, 'the pinned tab offers no Close control');
  assert.match(html, /tabs__item--pinned/);
  assert.doesNotMatch(html, /tabs__item--pinned tabs__item--closeable/, 'a pinned tab is never closeable, so no reserved button space');
});
