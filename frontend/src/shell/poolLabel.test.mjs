import assert from 'node:assert/strict';
import test from 'node:test';
import { readFile } from 'node:fs/promises';

test('composer pool and branch title use the same middle dot as Main', async () => {
  const layout = await readFile(new URL('./Layout.tsx', import.meta.url), 'utf8');
  assert.equal(layout.match(/`Pool (.*?) \$\{/u)?.[1], '·');
  const controllers = await readFile(new URL('./useConversationControllers.ts', import.meta.url), 'utf8');
  assert.ok(controllers.includes('source.title.replace(/ · Main$/'));
});
