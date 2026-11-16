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
const BOUND = { timeout: 5000 };

// Every owner is stopped in `finally`, so a failing assertion ends the test in bounded time instead of leaving timers alive.
async function withOwner(owner, body) { try { await body(); } finally { owner.stop(); } }

test('a failed setup-preference read is one attempt, shown with its cause, and read again only on the operator Retry', BOUND, async () => {
  let reads = 0; const events = [];
  const owner = new OnboardingStateOwner({ client: { readConfig: async () => { reads += 1; throw refusal; }, applyConfig: async () => { throw refusal; } }, report: (event) => events.push(event) });
  await withOwner(owner, async () => {
    let state; owner.start((next) => { state = next; }); owner.setReady(true);
    await wait(700);
    assert.equal(reads, 1, 'nothing reads again on its own');
    assert.match(state.error, /could not be read/); assert.doesNotMatch(state.error, /[Rr]etrying automatically/);
    owner.retry(); await wait(50);
    assert.equal(reads, 2, 'the operator Retry reads once more');
    assert.equal(events.filter((event) => event.event === 'onboarding.read_failed').length, 2);
  });
});

test('a failed accessibility read is one attempt until the operator Retry', BOUND, async () => {
  let reads = 0;
  const owner = new PageAccessibilityOwner({ readConfig: async () => { reads += 1; throw refusal; }, applyConfig: async () => { throw refusal; } }, () => undefined);
  await withOwner(owner, async () => {
    let state; owner.start((next) => { state = next; }); owner.setReady(true);
    await wait(700);
    assert.equal(reads, 1); assert.doesNotMatch(state.error, /[Rr]etrying automatically/);
    owner.read(); await wait(50); assert.equal(reads, 2);
  });
});

test('a failed starting-model read is one attempt, with no attempt counter, until the operator Retry', BOUND, async () => {
  let reads = 0;
  const owner = new ModelDefaultOwner({ conversationModelDefaultRead: async () => { reads += 1; throw refusal; }, conversationModelDefaultSet: async () => { throw refusal; } }, () => undefined);
  await withOwner(owner, async () => {
    let state; owner.start((next) => { state = next; }); owner.setReady(true);
    await wait(700);
    assert.equal(reads, 1); assert.doesNotMatch(state.error, /automatic|attempt/i);
    owner.read(); await wait(50); assert.equal(reads, 2);
  });
});

// ---- ERR-CONFIG-STALE is optimistic concurrency, not a failure.
function configHost({ preferences, applies }) {
  // preferences: the preference the host holds at each successive read; applies: the outcome of each successive apply.
  let read = 0; const calls = [];
  return { calls, client: {
    readConfig: async () => { const preference = preferences[Math.min(read, preferences.length - 1)]; read += 1; return { revision: 10 + read, accounts: [], general: { onboarding: preference, page_accessibility_policy: preference } }; },
    applyConfig: async (command) => { calls.push(command); const outcome = applies[calls.length - 1]; return outcome === 'stale'
      ? { outcome: 'rejected', error_code: 'ERR-CONFIG-STALE', resulting_revision: null } : { outcome: 'applied', resulting_revision: 100 + calls.length }; } } };
}

test('a stale write whose field is unchanged is rebased once as a fresh command and logged config.write_rebased', BOUND, async () => {
  const host = configHost({ preferences: ['', ''], applies: ['stale', 'ok'] }); const events = [];
  const owner = new OnboardingStateOwner({ client: host.client, report: (event) => events.push(event) });
  await withOwner(owner, async () => {
    let state; owner.start((next) => { state = next; }); owner.setReady(true); await wait(30);
    owner.finish('completed'); await wait(100);
    assert.equal(host.calls.length, 2, 'one stale refusal, one re-application');
    assert.notEqual(host.calls[0].command_id, host.calls[1].command_id, 'the re-application is a fresh command');
    assert.ok(host.calls[1].expected_revision > host.calls[0].expected_revision, 'it targets the newer revision');
    const rebased = events.filter((event) => event.event === 'config.write_rebased');
    assert.equal(rebased.length, 1); assert.equal(rebased[0].level, 'info');
    assert.equal(rebased[0].fields.stale_revision, host.calls[0].expected_revision); assert.equal(rebased[0].fields.new_revision, host.calls[1].expected_revision);
    assert.equal(state.error, ''); assert.equal(state.persisting, false);
  });
});

test('a stale write whose field changed is a conflict, shown with Retry, and Retry applies it on top', BOUND, async () => {
  const host = configHost({ preferences: ['', 'skipped', 'skipped'], applies: ['stale', 'ok'] }); const events = [];
  const owner = new PageAccessibilityOwner(host.client, (event) => events.push(event));
  await withOwner(owner, async () => {
    let state; owner.start((next) => { state = next; }); owner.setReady(true); await wait(30);
    owner.choose('auto'); await wait(100);
    assert.equal(host.calls.length, 1, 'a real conflict is not applied over the other writer');
    assert.match(state.error, /changed by another edit/);
    assert.equal(events.filter((event) => event.event === 'config.write_conflict').length, 1);
    owner.read(); await wait(100);
    assert.equal(host.calls.length, 2, 'the operator Retry applies the choice on top of the newer revision');
    assert.equal(state.error, '');
  });
});

test('a second stale after a rebase is shown as a failure and never loops', BOUND, async () => {
  const host = configHost({ preferences: ['', '', ''], applies: ['stale', 'stale', 'stale', 'stale'] });
  const owner = new OnboardingStateOwner({ client: host.client, report: () => undefined });
  await withOwner(owner, async () => {
    let state; owner.start((next) => { state = next; }); owner.setReady(true); await wait(30);
    owner.finish('skipped'); await wait(300);
    assert.equal(host.calls.length, 2, 'exactly one rebase, then stop');
    assert.match(state.error, /could not be saved: settings changed while saving/);
  });
});

// The project lead, 2026-11-05 20:48: a profile from before the plain-file homes has accounts but lost its marker with the ledger.
// Its accounts mean setup is done; only a profile with no account and no marker gets first run.
test('first run shows only when there is no marker and no provider account', BOUND, async () => {
  for (const [accounts, expected] of [[[{ account_id: 'acct-synthetic' }], 'workspace'], [[], 'setup']]) {
    const events = [];
    const owner = new OnboardingStateOwner({ client: { readConfig: async () => ({ revision: 3, accounts, general: { onboarding: '' } }),
      applyConfig: async () => { throw refusal; } }, report: (event) => events.push(event) });
    await withOwner(owner, async () => {
      let state; owner.start((next) => { state = next; }); owner.setReady(true);
      await wait(50);
      assert.equal(state.phase, expected, `${accounts.length} accounts, no marker`);
      assert.equal(events.some((event) => event.event === 'onboarding.marker_absent_accounts_present'), accounts.length > 0);
    });
  }
});
