// Builds the "review clears after approval" fixture page (tests/fixtures/review-clears-fixture): the
// real review pane, review model and Board change list over a fake host, with the application's
// stylesheets, into <repo>/.tmp/review-clears-fixture as a static index.html plus assets. Asset
// URLs are relative, so any plain HTTP server rooted at that folder serves it.
//   cd frontend && node tests/build-review-clears-fixture.mjs
import { fileURLToPath } from 'node:url';
import { existsSync, statSync } from 'node:fs';
import react from '@vitejs/plugin-react';
import { build } from 'vite';

const root = fileURLToPath(new URL('./fixtures/review-clears-fixture/', import.meta.url));
const outDir = fileURLToPath(new URL('../../.tmp/review-clears-fixture/', import.meta.url));

await build({ configFile: false, root, base: './', logLevel: 'warn', plugins: [react()],
  build: { outDir, emptyOutDir: true, reportCompressedSize: false } });

const page = `${outDir}index.html`;
if (!existsSync(page)) throw new Error(`review clears fixture build wrote no page at ${page}`);
console.log(`review clears fixture built: ${page} (${statSync(page).size} bytes)`);
