import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';
const built = await build({ configFile: false, logLevel: 'silent', resolve: { conditions: ['node'] }, esbuild: { jsx: 'automatic' },
  build: { write: false, minify: false, rollupOptions: { external: (id) => id.startsWith('node:') },
    lib: { entry: fileURLToPath(new URL('./fixtures/generatedImageCaption.ts', import.meta.url)), formats: ['es'], fileName: 'generated-image-caption' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((output) => output.output).find((item) => item.type === 'chunk' && item.isEntry);
const { generatedImageCaption, generatedImageInfo, accountLabelsFromRoutes } = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

// Jeff, 2026-12-01 13:09: the caption read "Made by gpt-image-2.6-sunburst on
// 786dabaf-e877-4883-91b0-55e4fede701c · 1536x1024 · max". Ids belong in logs.
const account = '786dabaf-e877-4883-91b0-55e4fede701c';
const info = generatedImageInfo({ tool: 'openai.image_generation', model: 'gpt-6.2-sol', generator: 'gpt-image-2.6-sunburst',
  account_id: account, width: 1536, height: 1024, quality: 'max' });

test('a generated image caption names the account by its label, never its id', () => {
  const labels = accountLabelsFromRoutes(new Map([['op-1', { account_id: account, account_label: 'OpenAI · API key' }]]));
  assert.equal(generatedImageCaption(info, labels.get(account)), 'Made by gpt-image-2.6-sunburst on OpenAI · API key · 1536×1024 · max');
});

test('an account the conversation cannot name is left out rather than shown as an id', () => {
  const caption = generatedImageCaption(info, accountLabelsFromRoutes(new Map()).get(account));
  assert.equal(caption, 'Made by gpt-image-2.6-sunburst · 1536×1024 · max');
  assert.ok(!caption.includes(account));
});
