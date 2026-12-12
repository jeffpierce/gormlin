import assert from 'node:assert/strict';
import fs from 'node:fs';
import { execFileSync } from 'node:child_process';
import { untilLine, untilTrue, sendPrompt } from './scenarios.mjs';
import { startSecurityFixture } from './security-fixture.mjs';

export function historyFixture(action, dataRoot) {
  return JSON.parse(execFileSync(process.env.WITNESS_GO || 'go', [
    'run', './tools/witness/history-fixture.go', action, dataRoot,
  ], { encoding: 'utf8' }));
}

async function admin(ctx, name) {
  await ctx.page.getByRole('tab', { name: 'Admin', exact: true }).click();
  await ctx.page.getByRole('tab', { name, exact: true }).click();
}

function evidence(ctx, step, data) {
  ctx.results.push({ name: step, ...data });
  console.log(step + ' ' + JSON.stringify(data));
}

async function drive(ctx, step, ...calls) {
  const from = fs.statSync(ctx.mockLog).size;
  const mark = ctx.log.mark();
  await sendPrompt(ctx, step + ' WITNESS_BROWSER ' + Buffer.from(JSON.stringify(calls)).toString('base64url'));
  let rows;
  try {
    await untilTrue(() => {
      rows = fs.readFileSync(ctx.mockLog).subarray(from).toString().trim().split('\n').filter(Boolean).map(JSON.parse);
      return rows.some((r) => r.kind === 'browser-script-complete');
    }, 30000, step + ' mock browser script completed');
  } finally {
    await ctx.shot(step);
  }
  const results = rows.filter((r) => r.kind === 'tool-result' && r.for?.startsWith('call_wit_site_'));
  evidence(ctx, step, { mock: results, operations: ctx.log.after(mark).filter((r) => r.msg === 'browser ownership admission' || r.msg === 'browser site blocked') });
  assert.equal(results.length, calls.length, step + ' result count');
  return { results, mark };
}

async function readHistoryUI(ctx, expected) {
  await admin(ctx, 'Memory Bank');
  await ctx.page.getByLabel('Database', { exact: true }).selectOption('history');
  await ctx.page.getByRole('heading', { name: expected, exact: true }).waitFor({ timeout: 15000 });
}

export async function legacyHistory(ctx) {
  const migrations = () => ctx.log.all().filter((r) => r.msg === 'legacy browser history cleared' && r.database === 'history');
  const first = migrations();
  evidence(ctx, 'E1-first-boot', { migrations: first });
  await readHistoryUI(ctx, '0 memories');
  await ctx.shot('E1-history-empty');
  assert.equal(first.length, 1);
  assert.equal(first[0].removed, 2);
  const fixture = await startSecurityFixture();
  try {
    await drive(ctx, 'E1-fresh-visit', { action: 'navigate', url: fixture.allowed + '/fresh-history' });
    await untilTrue(() => fixture.hits.some((h) => h.pathname === '/fresh-history'), 10000, 'fresh ordinary visit reached fixture');
    let saved;
    await ctx.restartApp((root) => { saved = historyFixture('read', root); });
    const retained = saved.filter((row) => row.url === fixture.allowed + '/fresh-history');
    const reopened = migrations();
    evidence(ctx, 'E1-restart', { saved, migrations: reopened });
    assert.equal(retained.length, 1, 'ordinary visit was saved before restart');
    assert.deepEqual(reopened, first, 'second boot did not write another migration receipt');
    await readHistoryUI(ctx, '1 memory');
    await ctx.shot('E1-history-retained');
    evidence(ctx, 'E1', { status: 'not-observed', migration: 'pass', secureVisit: 'Browser stage absent from remote UI' });
  } finally {
    await fixture.stop();
  }
}

export async function securePanels(ctx, step) {
  const tabs = await ctx.page.getByRole('tab').allTextContents();
  await admin(ctx, 'Secure browsing');
  await ctx.page.getByRole('heading', { name: 'Secure browsing', exact: true }).waitFor();
  const browserTabs = await ctx.page.getByRole('tab', { name: 'Browser', exact: true }).count();
  const newSecure = await ctx.page.getByRole('button', { name: 'New secure tab' }).count();
  const signOut = ctx.page.getByRole('button', { name: 'Sign out', exact: true });
  const signOutEnabled = await signOut.count() === 1 && await signOut.isEnabled();
  await ctx.shot(step + '-secure-settings');
  evidence(ctx, step, { status: 'not-observed', tabs, browserTabs, newSecure, signOutEnabled,
    captureDecisions: ctx.log.all().filter((r) => /^browser\.secure\.capture_(withheld|protected|requested)/.test(r.msg)) });
}

async function allowLoopbackIP(ctx) {
  await admin(ctx, 'Tools & Sandbox');
  const row = ctx.page.getByRole('group', { name: 'Add an egress row' });
  await row.getByLabel('Agent', { exact: true }).fill('*');
  await row.getByLabel('Mode', { exact: true }).selectOption('allowlist');
  await row.getByLabel('Allowed hosts, one per line').fill('127.0.0.1');
  await row.getByRole('button', { name: 'Add egress row' }).click();
  const mark = ctx.log.mark();
  await ctx.page.getByRole('button', { name: 'Save security settings' }).click();
  const saved = await untilLine(ctx, mark, (r) => r.msg === 'security settings committed', 10000);
  assert.ok(saved, 'operator egress policy commit');
  await ctx.shot('B1-egress');
  evidence(ctx, 'B1-policy', { saved });
}

export async function browserSiteBlocks(ctx) {
  const fixture = await startSecurityFixture();
  const nav = (url) => ({ action: 'navigate', url });
  const evaluate = (script) => ({ action: 'evaluate', script });
  const list = { action: 'list_tabs' };
  const driveStep = (step, ...calls) => drive(ctx, 'B1-' + step, ...calls, list);
  try {
    await driveStep('seed-reload', nav(fixture.blocked + '/by-reload'));
    await driveStep('seed-back', { action: 'new_tab', url: fixture.blocked + '/by-back' }, nav(fixture.allowed + '/allowed'));
    const seeded = await driveStep('seed-forward', { action: 'new_tab', url: fixture.allowed + '/allowed' }, nav(fixture.blocked + '/by-forward'), { action: 'back' });
    for (const pathname of ['/by-reload', '/by-back', '/by-forward']) {
      assert.ok(fixture.hits.some((h) => h.pathname === pathname), 'history seed reached ' + pathname);
    }
    const finalList = seeded.results.at(-1).content;
    const framed = finalList.match(/\n(\{"active_tab_id":.+\})\n/);
    assert.ok(framed, 'tab list JSON in browser result: ' + finalList);
    const { tabs } = JSON.parse(framed[1]);
    assert.ok(tabs.length >= 3, 'three distinct browser tabs seeded');
    const [reload, back, forward] = tabs.slice(-3);
    await allowLoopbackIP(ctx);
    const afterPolicy = fixture.hits.length;
    const attempt = async (label, hops, ...calls) => {
      const result = await driveStep(label, ...calls);
      const records = ctx.log.after(result.mark).filter((r) => r.msg === 'browser site blocked' &&
        r.url_host === 'localhost' && r.cause === 'configured_rule_denied' && r.effect === 'request_cancelled');
      return { label, records, observed: records.some((r) => hops.includes(r.hop_kind)) };
    };
    const observed = [];
    const select = (t) => ({ action: 'switch_tab', tab_id: t.id });
    observed.push(await attempt('forward', ['navigation'], select(forward), { action: 'forward' }));
    observed.push(await attempt('back', ['navigation'], select(back), { action: 'back' }));
    observed.push(await attempt('reload', ['navigation'], select(reload), { action: 'reload' }));
    observed.push(await attempt('redirect', ['redirect'], nav(fixture.allowed + '/redirect')));
    observed.push(await attempt('link', ['navigation', 'frame'], nav(fixture.allowed + '/link'), evaluate('document.querySelector("#target").click()')));
    observed.push(await attempt('form', ['navigation', 'frame'], nav(fixture.allowed + '/form'), evaluate('document.querySelector("#target").requestSubmit()')));
    observed.push(await attempt('resource', ['resource'], nav(fixture.allowed + '/resource')));
    const sibling = await driveStep('sibling', { action: 'new_tab', url: fixture.allowed + '/sibling' }, { action: 'read_page' });
    const requests = fixture.hits.slice(afterPolicy);
    const unexpected = requests.filter((h) => h.host.startsWith('localhost:') && h.pathname.startsWith('/by-'));
    const siblingReached = requests.some((h) => h.pathname === '/sibling') &&
      sibling.results.some((r) => r.content.includes('Scratch loopback fixture'));
    evidence(ctx, 'B1', { observed, requests, unexpected, siblingReached });
    assert.ok(observed.every((o) => o.observed) && !unexpected.length && siblingReached, 'all hops cancelled and sibling readable');
  } finally {
    evidence(ctx, 'B1-fixture-requests', { requests: fixture.hits });
    await fixture.stop();
  }
}
