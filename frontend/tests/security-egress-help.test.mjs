import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

test('Agent egress help says what Full checks and what shell commands bypass', () => {
  const source = readFileSync(new URL('../src/admin/SecurityAgents.tsx', import.meta.url), 'utf8');
  const help = source.match(/<h2>Agent egress<\/h2>\s*<p[^>]*>([^<]+)<\/p>/)?.[1];
  assert.match(help ?? '', /Full access.*browsing and fetching/);
  assert.match(help ?? '', /shell commands are not filtered/);
});
