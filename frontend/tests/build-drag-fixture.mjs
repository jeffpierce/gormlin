// Builds the chat-tab-to-Board-pane fixture page (tests/fixtures/drag-fixture) with the application's
// stylesheets into <repo>/.tmp/drag-fixture as a static index.html plus assets. Asset URLs are
// relative, so any plain HTTP server rooted at that folder serves it.
//   cd frontend && node tests/build-drag-fixture.mjs
import { fileURLToPath } from 'node:url';
import { existsSync, statSync } from 'node:fs';
import react from '@vitejs/plugin-react';
import { build } from 'vite';

const root = fileURLToPath(new URL('./fixtures/drag-fixture/', import.meta.url));
const outDir = fileURLToPath(new URL('../../.tmp/drag-fixture/', import.meta.url));

await build({ configFile: false, root, base: './', logLevel: 'warn', plugins: [react()],
  build: { outDir, emptyOutDir: true, reportCompressedSize: false } });

const page = `${outDir}index.html`;
if (!existsSync(page)) throw new Error(`drag fixture build wrote no page at ${page}`);
console.log(`drag fixture built: ${page} (${statSync(page).size} bytes)`);
