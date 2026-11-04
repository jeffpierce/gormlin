import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

async function load(path, name) {
  const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
    lib: { entry: fileURLToPath(new URL(path, import.meta.url)), formats: ['es'], fileName: name } } });
  const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((item) => item.type === 'chunk' && item.isEntry);
  return import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));
}
const { OnboardingStateOwner } = await load('../src/onboarding/onboardingState.ts', 'onboarding');
const { PageAccessibilityOwner } = await load('../src/onboarding/pageAccessibilityState.ts', 'accessibility');
const { ModelDefaultOwner } = await load('../src/onboarding/modelDefaultState.ts', 'modeldefault');
const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const refusal = { code: 'ERR-ROUTE-UNAVAILABLE' };

test('a failed setup-preference read is one attempt, shown with its cause, and read again only on the operator Retry', async () => {
  let reads = 0; const events = [];
  const owner = new OnboardingStateOwner({ client: { readConfig: async () => { reads += 1; throw refusal; }, applyConfig: async () => { throw refusal; } }, report: (event) => events.push(event) });
  let state; owner.start((next) => { state = next; }); owner.setReady(true);
  await wait(700);
  assert.equal(reads, 1, 'nothing reads again on its own');
  assert.match(state.error, /could not be read/); assert.doesNotMatch(state.error, /[Rr]etrying automatically/);
  owner.retry(); await wait(50);
  assert.equal(reads, 2, 'the operator Retry reads once more');
  assert.equal(events.filter((event) => event.event === 'onboarding.read_failed').length, 2);
  owner.stop();
});

test('a failed accessibility read is one attempt until the operator Retry', async () => {
  let reads = 0;
  const owner = new PageAccessibilityOwner({ readConfig: async () => { reads += 1; throw refusal; }, applyConfig: async () => { throw refusal; } }, () => undefined);
  let state; owner.start((next) => { state = next; }); owner.setReady(true);
  await wait(700);
  assert.equal(reads, 1); assert.doesNotMatch(state.error, /[Rr]etrying automatically/);
  owner.read(); await wait(50); assert.equal(reads, 2);
  owner.stop();
});

test('a failed starting-model read is one attempt, with no attempt counter, until the operator Retry', async () => {
  let reads = 0;
  const owner = new ModelDefaultOwner({ conversationModelDefaultRead: async () => { reads += 1; throw refusal; }, conversationModelDefaultSet: async () => { throw refusal; } }, () => undefined);
  let state; owner.start((next) => { state = next; }); owner.setReady(true);
  await wait(700);
  assert.equal(reads, 1); assert.doesNotMatch(state.error, /automatic|attempt/i);
  owner.read(); await wait(50); assert.equal(reads, 2);
  owner.stop();
});
