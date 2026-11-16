// Builds the OpenAI-compatible host price fixture page (tests/fixtures/compat-form-fixture) with the
// application's stylesheets into <repo>/.tmp/compat-form-fixture as a static index.html plus assets. Asset
// URLs are relative, so any plain HTTP server rooted at that folder serves it.
//   cd frontend && node tests/build-compat-form-fixture.mjs
import { fileURLToPath } from 'node:url';
import { existsSync, statSync } from 'node:fs';
import react from '@vitejs/plugin-react';
import { build } from 'vite';

const root = fileURLToPath(new URL('./fixtures/compat-form-fixture/', import.meta.url));
const outDir = fileURLToPath(new URL('../../.tmp/compat-form-fixture/', import.meta.url));

await build({ configFile: false, root, base: './', logLevel: 'warn', plugins: [react()],
  build: { outDir, emptyOutDir: true, reportCompressedSize: false } });

const page = `${outDir}index.html`;
if (!existsSync(page)) throw new Error(`compat form fixture build wrote no page at ${page}`);
console.log(`compat form fixture built: ${page} (${statSync(page).size} bytes)`);
