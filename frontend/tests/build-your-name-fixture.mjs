// Builds the "What to call you" fixture page (tests/fixtures/your-name-fixture): the real primary-agent setup step in
// three states (empty, filled, invalid) and the real Admin › General field, with the application's stylesheets and no
// host, into <repo>/.tmp/your-name-fixture as a static index.html plus assets. Asset URLs are relative, so any plain
// HTTP server rooted at that folder serves it.
//   cd frontend && node tests/build-your-name-fixture.mjs
import { fileURLToPath } from 'node:url';
import { existsSync, statSync } from 'node:fs';
import react from '@vitejs/plugin-react';
import { build } from 'vite';

const root = fileURLToPath(new URL('./fixtures/your-name-fixture/', import.meta.url));
const outDir = fileURLToPath(new URL('../../.tmp/your-name-fixture/', import.meta.url));

await build({ configFile: false, root, base: './', logLevel: 'warn', plugins: [react()],
  build: { outDir, emptyOutDir: true, reportCompressedSize: false } });

const page = `${outDir}index.html`;
if (!existsSync(page)) throw new Error(`your-name fixture build wrote no page at ${page}`);
console.log(`your-name fixture built: ${page} (${statSync(page).size} bytes)`);
