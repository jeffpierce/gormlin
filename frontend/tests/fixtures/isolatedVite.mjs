// A Vite dev server no other test file can collide with. `node --test` runs files in parallel, so a shared
// node_modules/.vite/deps (ENOTEMPTY on removal) or a shared HMR WebSocket port (24678) made suites exit 1.
// Each server gets its own cache directory and no WebSocket; the directory is removed when it closes.
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createServer } from 'vite';

export async function createIsolatedVite() {
  const cacheDir = mkdtempSync(join(tmpdir(), 'gormlin-vite-'));
  const server = await createServer({
    configFile: './vite.config.ts', appType: 'custom', logLevel: 'silent',
    // These tests only load SSR modules. Client prebundling can outlive close()
    // and write into the deleted cache. Clear React's explicit includes after config merging.
    plugins: [{
      name: 'ssr-tests',
      configEnvironment(name, config) {
        if (name === 'client') config.optimizeDeps = { noDiscovery: true, include: [] };
      },
    }],
    cacheDir, server: { middlewareMode: true, hmr: false, ws: false },
  });
  const close = server.close.bind(server);
  server.close = async () => {
    await close();
    try {
      rmSync(cacheDir, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 });
    } catch (error) {
      console.warn(`WARN: Failed to remove Vite cache directory ${cacheDir}:`, error);
    }
  };
  return server;
}
