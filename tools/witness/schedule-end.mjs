// Run under WSL: node tools/witness/schedule-end.mjs /absolute/package/Gormlin
// How a schedule's run ends: failed, completed, agent turned off, and cut off by a restart. The schedule is made in
// Admin with the shortest interval; a scripted local model answers, refuses or hangs. Every run is counted twice,
// from the requests the model got and from the host log, so a run that started twice is seen.
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { createRequire } from 'node:module';
import { freePort, sleep, startXvfb, startApp, HostLog } from './lib.mjs';
import { sendPrompt, untilTrue } from './scenarios.mjs';
import { startProbeMock } from './r3-project-mock.mjs';
import { admin, connectModel } from './local-model.mjs';

const pkg = process.argv[2];
if (process.platform !== 'linux' || !path.isAbsolute(pkg ?? '')) throw new Error('Run this witness in Linux with the absolute package path.');

const outRoot = path.join(os.homedir(), 'gormlin-witness-out');
fs.mkdirSync(outRoot, { recursive: true, mode: 0o700 });
const base = fs.mkdtempSync(path.join(outRoot, 'schedule-witness-'));
const dataRoot = path.join(base, 'witness-data');
const evidence = path.join(base, 'evidence');
const project = path.join(base, 'project');
for (const dir of [dataRoot, project, evidence]) fs.mkdirSync(dir, { recursive: true });
// A data root that has settings opens the app itself, not first-run setup.
fs.writeFileSync(path.join(dataRoot, 'gormlin.json'), JSON.stringify({ tools: { workspace: project } }));

const results = [];
const check = (name, ok, seen) => {
  results.push({ name, ok: Boolean(ok), seen });
  console.log((ok ? 'PASS ' : 'FAIL ') + name + (ok ? '' : ' ' + JSON.stringify(seen)?.slice(0, 1200)));
};
const note = (name, seen) => { results.push({ name, ok: true, note: true, seen }); console.log('NOTE ' + name + ': ' + JSON.stringify(seen)); };

const PROMPT = 'WSCHED daily report';
let mode = 'fail';
const asked = []; // each request the model got for the schedule's prompt
const answer = ({ id, prompt, messages, tools }) => {
  if (prompt.includes('WBUSY')) return { lane: 'busy', text: 'busy turn answered', waitMs: 60000 };
  if (!prompt.includes(PROMPT)) return undefined;
  asked.push({ id, at: Date.now(), mode, tools: tools.length, prompt: prompt.slice(0, 700), messages: messages.length });
  if (mode === 'fail') return { lane: 'schedule', status: 400, text: 'WITNESS-REFUSAL the scripted model refuses this run' };
  return { lane: 'schedule', text: 'scheduled run answered ' + id, waitMs: mode === 'hang' ? 60000 : 0 };
};

const log = new HostLog(dataRoot);
// The host's account of each run, in the order they were claimed.
const runs = () => {
  const byID = new Map();
  for (const r of log.all()) {
    if (!r.occurrence_id || !/^heartbeat\./.test(r.msg)) continue;
    const run = byID.get(r.occurrence_id) ?? { id: r.occurrence_id, claimed: 0, enrolled: 0, ended: [], warned: 0 };
    byID.set(r.occurrence_id, run);
    if (r.msg === 'heartbeat.occurrence_claimed') { run.claimed++; run.due = r.due_sequence; run.claimedAt = r.time; run.state = r.state; }
    if (r.msg === 'heartbeat.occurrence_enrolled') { run.enrolled++; run.work = r.work_origin_id; }
    // The store and the scheduler each log this message for one end; only the store's line has a revision.
    if (r.msg === 'heartbeat.occurrence_resolved' && r.resolution_revision) run.ended.push({ as: r.resolution, cause: r.cause, at: r.time });
    if (r.msg === 'heartbeat.run_ended_badly') { run.warned++; run.bad = { as: r.resolution, cause: r.cause, at: r.time }; }
  }
  return [...byID.values()];
};
const ended = (run) => run.ended.length > 0 || Boolean(run.bad);
const nextEnd = async (known, ms = 60000) => {
  await untilTrue(() => runs().some(r => !known.includes(r.id) && ended(r)), ms, 'the next run ended');
  await sleep(700);
  return runs().find(r => !known.includes(r.id) && ended(r));
};
const ids = () => runs().map(r => r.id);

let xvfb, mock, app, browser, page;
try {
  const { chromium } = createRequire((process.env.WITNESS_TOOLS ?? path.join(os.homedir(), 'gormlin-witness-tools')) + '/')('playwright-core');
  xvfb = await startXvfb();
  mock = await startProbeMock(new Map(), path.join(evidence, 'mock-model.jsonl'), { answer });
  const port = await freePort();
  const start = () => startApp({ pkg, dataRoot, port, display: xvfb.display, outDir: evidence, extraArgs: ['--log-level=info'] });
  app = await start();
  browser = await chromium.launch();
  page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
  page.setDefaultTimeout(15000);
  await page.goto('http://127.0.0.1:' + port + '/');
  const shot = (name) => page.screenshot({ path: path.join(evidence, name + '.png') });
  const ctx = { page, shot };
  const button = (name, where = page) => where.getByRole('button', { name, exact: true });
  const beats = page.locator('#agent-heartbeats');
  const banner = page.locator('.alertNotificationBanner');
  const items = page.locator('.alertActivity__item', { hasText: PROMPT });

  const restart = async (name) => {
    await app.stop();
    note(name + ': the app stopped', app.exited());
    const m = log.mark();
    app = await start();
    for (const msg of ['window receipt', 'remote listener serving']) await untilTrue(() => log.after(m).some(r => r.msg === msg && (r.stage ?? 'host-ready') === 'host-ready'), 90000, msg);
    await page.goto('http://127.0.0.1:' + port + '/');
    await page.getByLabel('Message', { exact: true }).waitFor({ timeout: 60000 });
    return m;
  };
  const agents = async () => { await admin(page, 'Agents'); await beats.waitFor(); };
  const setEnabled = async (on) => {
    await agents();
    if (!on) await button('Pause new occurrences', beats).click();
    else {
      await button('Edit heartbeat', beats).click();
      await beats.getByLabel('Enable recurring work when saved').check();
      await button('Save heartbeat changes', beats).click();
    }
    await beats.getByText(on ? /^Enabled heartbeat saved/ : /^Paused heartbeat saved/).waitFor();
  };
  const setAgent = async (on) => {
    await agents();
    await page.getByLabel('Enabled for new turns').setChecked(on);
    await button('Save').click();
    await sleep(1500);
  };
  const alerts = async () => { await admin(page, 'Alerts & Ceilings'); await page.locator('#alert-activity-heading').waitFor(); await sleep(500); return items.count(); };
  const eventID = () => items.first().locator('[data-event-id]').getAttribute('data-event-id');

  try {
    await connectModel(page, mock.port);
    await sendPrompt(ctx, 'setup chat');
    await page.getByText('Run 3 witness ready.', { exact: true }).waitFor();
    // Counts each notice that names the schedule, so one that came and went is seen too.
    const watch = () => page.evaluate((prompt) => {
      window.notices = [];
      let shown = '';
      new MutationObserver(() => {
        const now = document.querySelector('.alertNotificationBanner__copy')?.textContent ?? '';
        if (now !== shown && now.includes(prompt)) window.notices.push(now);
        shown = now;
      }).observe(document.body, { childList: true, subtree: true, characterData: true });
    }, PROMPT);
    const notices = () => page.evaluate(() => window.notices);
    await watch();

    await agents();
    const agentName = await page.getByLabel('Name', { exact: true }).inputValue();
    await beats.getByLabel('Interval in minutes').fill('0.5');
    await beats.getByLabel('Instructions').fill(PROMPT);
    await beats.getByLabel('Enable recurring work when saved').check();
    await button('Save heartbeat', beats).click();
    await beats.getByText(/^Enabled heartbeat saved/).waitFor();
    await page.getByRole('tab', { name: 'Chat', exact: true }).click();

    // 10
    let known = [];
    let run = await nextEnd(known);
    note('10 the first run', run);
    check('10 the refused run ends as failed, once, with the cause', run.ended.length === 1 && run.ended[0].as === 'failed' && run.warned === 1 && Boolean(run.ended[0].cause), run);
    check('10 the model was asked once for it', asked.length === 1, asked.map(a => a.id));
    await shot('10-chat');
    check('10 the Board tab shows one waiting thing from the chat', /1/.test(await page.getByRole('tab', { name: /^Board/ }).innerText()), await page.getByRole('tab', { name: /^Board/ }).innerText());
    await page.getByRole('tab', { name: /^Board/ }).click(); // the notice is at the top of the Board
    await banner.waitFor();
    await shot('10-notice');
    const words = await banner.innerText();
    note('10 the notice', words);
    check('10 the notice names the agent, the schedule and the cause', words.includes(agentName) && words.includes(PROMPT) && /refus|400|reject/i.test(words), words);
    check('10 one alert is listed', await alerts() === 1, await items.count());
    const firstAlert = await eventID();
    await items.first().scrollIntoViewIfNeeded();
    await shot('10-alert');
    note('10 the alert', await items.first().innerText());
    await button('View schedule', items.first()).click();
    await beats.waitFor();
    await sleep(1000);
    await shot('10-view-schedule');
    const box = await beats.boundingBox();
    check('10 View schedule opens that schedule in Admin', box && box.y < 900 && box.y + box.height > 80 && (await beats.innerText()).includes('The last bad run failed'), { box, text: (await beats.innerText()).slice(0, 600) });
    const top = await page.evaluate(() => ({ tabs: document.querySelector('#stage-tab-admin').getBoundingClientRect().top,
      moved: [...document.querySelectorAll('*')].filter(e => e.scrollTop > 0).map(e => e.tagName + '.' + e.className + ' ' + e.scrollTop + ' ' + getComputedStyle(e).overflowY) }));
    check('10 after View schedule the tab bar is still on the screen', top.tabs >= 0, top);
    await page.mouse.move(100, 500);
    await page.mouse.wheel(0, -3000);
    await page.mouse.move(1000, 500);
    await page.mouse.wheel(0, -3000);
    await sleep(500);
    await shot('10-view-schedule-wheel-up');
    note('10 the tab bar\'s place after turning the wheel up', await page.evaluate(() => document.querySelector('#stage-tab-admin').getBoundingClientRect().top));
    await page.getByRole('tab', { name: /^Board/ }).click();
    if (await banner.isVisible()) await button('Dismiss notification').click();

    // 11
    known = [run.id];
    const second = await nextEnd(known);
    note('11 the second run', second);
    check('11 the next due time runs again and fails', second.ended.length === 1 && second.ended[0].as === 'failed' && asked.length === 2 && second.due === run.due + 1, { second, asked: asked.length });
    await sleep(2000);
    check('11 no second alert', await alerts() === 1 && await eventID() === firstAlert && (await notices()).length === 1, { alerts: await items.count(), notices: await notices() });

    // 12
    mode = 'ok';
    known = ids();
    run = await nextEnd(known);
    check('12 an answered run completes', run.ended.length === 1 && run.ended[0].as === 'completed' && run.warned === 0, run);
    await sleep(1500);
    check('12 and its alert is gone', await alerts() === 0, await items.count());
    mode = 'fail';
    known = ids();
    run = await nextEnd(known);
    await sleep(2000);
    check('12 a failure after that raises a new alert', run.ended[0]?.as === 'failed' && await alerts() === 1 && await eventID() !== firstAlert && (await notices()).length === 2, { run, notices: await notices() });
    await shot('12-new-alert');

    // 13
    mode = 'ok';
    known = ids();
    await nextEnd(known); // back to a clean schedule, so that the next alert is this step's own
    await setAgent(false);
    await shot('13-agent-off');
    known = ids();
    let before = asked.length;
    run = await nextEnd(known);
    note('13 the run while the agent is off', run);
    const took = Date.parse((run.bad ?? run.ended[0]).at) - Date.parse(run.claimedAt);
    check('13 with the agent off the run ends at once with that cause', run.bad?.cause?.startsWith('agent_disabled') && took < 2000 && asked.length === before, { run, took, asked: asked.length - before });
    await alerts();
    note('13 the alert', await items.allInnerTexts());
    check('13 its alert says the agent is turned off', await items.count() === 1 && (await items.first().innerText()).includes('Its agent is turned off.'), await items.allInnerTexts());
    await setAgent(true);
    known = ids();
    before = asked.length;
    run = await nextEnd(known);
    check('13 with the agent on the next one runs', run.ended[0]?.as === 'completed' && asked.length === before + 1, { run, asked: asked.length - before });

    // 14, a run the model is answering. The schedule is paused once it runs, so a later request can only be this run.
    const cutOff = async (name, prepare) => {
      await prepare();
      const list = ids();
      before = asked.length;
      const last = runs().at(-1);
      await setEnabled(false);
      check('14 ' + name + ': the run is still open when the app stops', !ended(last) && last.enrolled === 1, last);
      mode = 'ok';
      const m = await restart('14 ' + name);
      await sleep(60000);
      const after = runs().find(r => r.id === last.id);
      const again = asked.slice(before);
      const seen = { run: after, askedBefore: before, askedAfterRestart: again, newRuns: runs().filter(r => !list.includes(r.id)),
        log: log.after(m).filter(r => JSON.stringify(r).includes(last.id) || (last.work && JSON.stringify(r).includes(last.work))).map(r => [r.time, r.level, r.msg, r.cause, r.outcome, r.decision].filter(Boolean).join(' | ')) };
      note('14 ' + name + ': what happened to it', seen);
      note('14 ' + name + ': in short', { endedAs: after.bad ?? after.ended, ranAgain: again.length, stillOpen: !ended(after) });
      await alerts();
      await shot('14-' + name.replaceAll(' ', '-') + '-alert');
      note('14 ' + name + ': the alert after the restart', await items.allInnerTexts());
      await page.getByRole('tab', { name: 'Chat', exact: true }).click();
      await sleep(1000);
      await shot('14-' + name.replaceAll(' ', '-') + '-chat');
      check('14 ' + name + ': the host records one end for it', ended(after) && after.ended.length <= 1 && after.warned <= 1, after);
      known = ids();
      before = asked.length;
      await setEnabled(true);
      run = await nextEnd(known);
      check('14 ' + name + ': the schedule goes on after it', run.ended[0]?.as === 'completed' && asked.length === before + 1, { run, asked: asked.length - before });
    };
    await cutOff('running', async () => {
      mode = 'hang';
      const n = asked.length;
      await untilTrue(() => asked.length > n, 60000, 'the hanging run reached the model');
    });
    await cutOff('queued', async () => {
      const list = ids();
      await page.getByRole('tab', { name: 'Chat', exact: true }).click();
      await sendPrompt(ctx, 'WBUSY keep this chat busy');
      await untilTrue(() => runs().some(r => !list.includes(r.id) && r.enrolled), 60000, 'a run queued behind the busy chat');
      await sleep(1000);
    });

    await setEnabled(false);
    await sleep(3000);
    const all = runs();
    note('all runs', all.map(r => ({ due: r.due, claimed: r.claimed, enrolled: r.enrolled, ended: r.ended.map(e => e.as), bad: r.bad?.as })));
    note('requests for the schedule', asked.length);
    check('no run was claimed or queued twice', all.every(r => r.claimed === 1 && r.enrolled <= 1), all);
    // The prompt names its run, so the two counts are joined run by run.
    const perRun = all.map(r => ({ due: r.due, enrolled: r.enrolled, asked: asked.filter(a => a.prompt.includes(r.id)).length }));
    check('every queued run reached the model once, and no request belongs to another run', perRun.every(r => r.asked === r.enrolled) && perRun.reduce((n, r) => n + r.asked, 0) === asked.length, perRun);
  } catch (err) {
    await shot('failure').catch(() => {});
    throw err;
  }
} finally {
  await browser?.close().catch(() => {});
  await app?.stop();
  mock?.close();
  xvfb?.stop();
  if (fs.existsSync(log.file)) fs.copyFileSync(log.file, path.join(evidence, 'gormlin.log.jsonl'));
  fs.writeFileSync(path.join(evidence, 'results.json'), JSON.stringify(results, null, 1));
  fs.writeFileSync(path.join(evidence, 'asked.json'), JSON.stringify(asked, null, 1));
  const checks = results.filter(r => !r.note);
  console.log(checks.filter(r => r.ok).length + ' of ' + checks.length + ' checks passed; evidence=' + evidence);
}
if (results.some(r => !r.ok)) process.exitCode = 1;
