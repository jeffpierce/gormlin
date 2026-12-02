import { test } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { syncBuiltinESMExports } from 'node:module';
import { basename } from 'node:path';
import { createIsolatedVite } from './fixtures/isolatedVite.mjs';

test('permanent cache cleanup failure warns without failing server close', async () => {
  const server = await createIsolatedVite();
  const originalRemove = fs.rmSync;
  const originalWarn = console.warn;
  const warnings = [];
  let target;
  let options;
  try {
    fs.rmSync = (path, opts) => {
      if (basename(String(path)).startsWith('gormlin-vite-')) {
        target = path; options = opts;
        throw Object.assign(new Error('simulated ENOTEMPTY'), { code: 'ENOTEMPTY' });
      }
      return originalRemove(path, opts);
    };
    syncBuiltinESMExports();
    console.warn = (...args) => warnings.push(args.map(String).join(' '));
    await server.close();
    assert.ok(target, 'cache cleanup was attempted');
    assert.ok(options.maxRetries > 0 && options.retryDelay > 0, 'transient cleanup failures are retried');
    assert.equal(warnings.length, 1);
    assert.match(warnings[0], /simulated ENOTEMPTY/);
    assert.ok(warnings[0].includes(String(target)), 'warning identifies the directory');
  } finally {
    fs.rmSync = originalRemove;
    syncBuiltinESMExports();
    console.warn = originalWarn;
    if (target) originalRemove(target, { recursive: true, force: true });
  }
});
