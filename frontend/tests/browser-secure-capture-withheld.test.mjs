import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

// A secure page whose window cannot be kept out of screen capture is not shown;
// this panel stands in its place with the host's sentence, word for word.
async function load(path, name) {
  const built = await build({ configFile: false, logLevel: 'silent', esbuild: { jsx: 'automatic' },
    build: { write: false, minify: false, lib: { entry: fileURLToPath(new URL(path, import.meta.url)), formats: ['es'], fileName: name } } });
  const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((item) => item.type === 'chunk' && item.isEntry);
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
}
const { renderWithheld } = await load('./fixtures/browserSecureCaptureWithheldRender.tsx', 'browsersecurecapture');

test('the withheld secure page shows the host sentence as an alert', () => {
  const sentence = "This secure page can't be protected from screen capture on this display, so it isn't shown";
  const html = renderWithheld(sentence);
  assert.match(html, /role="alert"/);
  assert.match(html, /class="browser-secure-capture-withheld"/);
  assert.ok(html.includes('This secure page can&#x27;t be protected from screen capture on this display, so it isn&#x27;t shown'), html);
});
