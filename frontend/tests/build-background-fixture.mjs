// Builds the Run in background fixture page (tests/fixtures/background-fixture) with the application's
// stylesheets into <repo>/.tmp/background-fixture as a static index.html plus assets. Asset URLs are
// relative, so any plain HTTP server rooted at that folder serves it.
//   cd frontend && node tests/build-background-fixture.mjs
import { fileURLToPath } from 'node:url';
import { existsSync, statSync } from 'node:fs';
import react from '@vitejs/plugin-react';
import { build } from 'vite';

const root = fileURLToPath(new URL('./fixtures/background-fixture/', import.meta.url));
const outDir = fileURLToPath(new URL('../../.tmp/background-fixture/', import.meta.url));

await build({ configFile: false, root, base: './', logLevel: 'warn', plugins: [react()],
  build: { outDir, emptyOutDir: true, reportCompressedSize: false } });

const page = `${outDir}index.html`;
if (!existsSync(page)) throw new Error(`background fixture build wrote no page at ${page}`);
console.log(`background fixture built: ${page} (${statSync(page).size} bytes)`);
