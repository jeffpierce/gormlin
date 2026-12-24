// Run under WSL: node tools/witness/browser-batch.mjs /absolute/package/Gormlin [part,part]
// Browser batch and folder rules in the running app: a scripted local model sends the browser and Jobs calls, the
// harness answers the cards and presses Stop, and the site's own requests say what reached a page.
// Parts: basic, race, files, publish, rules, stop, covered (all by default).
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { execFileSync, spawnSync } from 'node:child_process';
import { createRequire } from 'node:module';
import { freePort, startXvfb, startApp, sleep } from './lib.mjs';
import { sendPrompt, untilTrue } from './scenarios.mjs';
import { startProbeMock } from './r3-project-mock.mjs';
import { startSite, writeProject, ROWS, SECRET } from './browser-batch-site.mjs';

const pkg = process.argv[2];
const parts = (process.argv[3] ?? 'basic,race,files,publish,rules,stop,covered').split(',');
if (process.platform !== 'linux' || !path.isAbsolute(pkg ?? '')) throw new Error('Run this witness in Linux with the absolute package path.');

// The app's page capture opens the X socket by its path, and WSLg mounts /tmp/.X11-unix read-only: run again in a mount
// namespace of our own, where Xvfb can put its socket there.
if (!process.env.WITNESS_OWN_X11) {
  const again = spawnSync('unshare', ['--user', '--mount', '--map-current-user', '--keep-caps', 'sh', '-c', 'mount -t tmpfs none /tmp/.X11-unix && exec "$@"', 'sh',
    process.execPath, ...process.argv.slice(1)], { stdio: 'inherit', env: { ...process.env, WITNESS_OWN_X11: '1' } });
  process.exit(again.status ?? 1);
}

const outRoot = path.join(os.homedir(), 'gormlin-witness-out');
fs.mkdirSync(outRoot, { recursive: true, mode: 0o700 });
const base = fs.mkdtempSync(path.join(outRoot, 'browser-batch-'));
const dataRoot = path.join(base, 'witness-data');
const worktrees = dataRoot + '-worktrees';
const project = path.join(base, 'project');
const evidence = path.join(base, 'evidence');
const at = (...p) => path.join(project, ...p);
fs.mkdirSync(dataRoot, { recursive: true });
fs.mkdirSync(evidence);
fs.writeFileSync(path.join(dataRoot, 'gormlin.json'), JSON.stringify({ tools: { workspace: project } }));
writeProject(project);
const git = (...args) => execFileSync('git', ['-C', project, '-c', 'user.name=Witness', '-c', 'user.email=witness@example.invalid', ...args]);
git('init', '-q');
git('add', 'open', 'denied', 'ask');
git('commit', '-qm', 'Witness project');

const results = [];
const check = (name, ok, seen) => {
  results.push({ name, ok: Boolean(ok), seen });
  console.log((ok ? 'PASS ' : 'FAIL ') + name + (ok ? '' : ' ' + JSON.stringify(seen).slice(0, 700)));
};
const note = (name, seen) => { results.push({ name, ok: true, note: true, seen }); console.log('NOTE ' + name + ' ' + JSON.stringify(seen).slice(0, 700)); };
const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);
const rules = () => JSON.parse(fs.readFileSync(path.join(dataRoot, 'settings.json'), 'utf8')).config?.Security?.permissions ?? [];

// Lanes: one prompt each. answers holds what the host said to each call of a lane, whole.
const probes = new Map();
const answers = new Map();
const images = new Map();
const finished = new Set(); // lanes whose last call is answered
const browserCall = (action, args = {}) => ({ tool: 'browser', args: { action, ...args } });
const batch = (...actions) => browserCall('batch', { actions });
const step = (action, args = {}) => ({ action, ...args });
const click = (selector) => step('click_selector', { selector });
const run = (script) => step('evaluate', { script });
const until = (call, re, max = 12) => ({ call, re, max }); // repeat the call until its answer matches
// The calls of a lane in order, each sent after the last one's answer. before() runs once, ahead of its call.
function lane(name, ...items) {
  const started = new Set();
  probes.set(name, { next: async (list) => {
    answers.set(name, list);
    let i = 0;
    for (const item of items) {
      const { call, re, max = 1, before } = item.tool ? { call: item } : item;
      let tries = 0, done = false;
      while (i < list.length && !done) done = !re || re.test(list[i++].text) || ++tries >= max;
      if (!re && done) i++;
      if (done) continue;
      if (tries) await sleep(300);
      if (before && !started.has(item)) { started.add(item); await before(); }
      return [call];
    }
    finished.add(name);
  } });
}
const go = (url, title) => [browserCall('navigate', { url }), until(browserCall('read_page'), title)];
const texts = (name) => answers.get(name).map(a => a.text);
// The batch's own list of steps from the last batch answer of a lane, or null when it was refused before any step.
function batchOf(name) {
  const text = answers.get(name).filter(a => a.args.action === 'batch').at(-1).text;
  const from = text.indexOf('{"action":"batch"');
  if (from < 0) return null;
  let depth = 0, quoted = false;
  for (let i = from; i < text.length; i++) {
    if (quoted) { if (text[i] === '\\') i++; else if (text[i] === '"') quoted = false; continue; }
    if (text[i] === '"') quoted = true;
    if (text[i] === '{') depth++;
    if (text[i] === '}' && --depth === 0) return JSON.parse(text.slice(from, i + 1));
  }
}
const lastText = (name) => texts(name).at(-1);
const batchText = (name) => answers.get(name).filter(a => a.args.action === 'batch').at(-1).text;
const statuses = (name) => batchOf(name)?.steps.map(s => s.status) ?? null;

let xvfb, mock, app, browser, site;
try {
  const { chromium } = createRequire((process.env.WITNESS_TOOLS ?? path.join(os.homedir(), 'gormlin-witness-tools')) + '/')('playwright-core');
  xvfb = await startXvfb();
  site = await startSite();
  mock = await startProbeMock(probes, path.join(evidence, 'mock-model.jsonl'), { model: { architecture: { input_modalities: ['text', 'image'] }, supported_parameters: ['tools'] },
    watch: Object.values(SECRET).concat('OPENFRAME-551'), onImages(name, urls) {
    if (images.has(name)) return;
    images.set(name, urls);
    urls.forEach((url, i) => fs.writeFileSync(path.join(evidence, `model-image-${name}-${i}.` + /image\/(\w+)/.exec(url)[1]), Buffer.from(url.split(',')[1], 'base64')));
  } });
  const port = await freePort();
  app = await startApp({ pkg, dataRoot, port, display: xvfb.display, outDir: evidence, extraArgs: ['--log-level=info'] });
  browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
  page.setDefaultTimeout(15000);
  await page.goto('http://127.0.0.1:' + port + '/');
  const shot = (name) => page.screenshot({ path: path.join(evidence, name + '.png') });
  const native = (...command) => execFileSync(command[0], command.slice(1), { env: { ...process.env, DISPLAY: xvfb.display } });
  const screen = (name) => native('scrot', '-o', path.join(evidence, name + '-screen.png'));
  const card = page.locator('.askUserDialog');
  const w = { page, shot, screen, log: app.log, card, site, async start(name) { w.sent = app.log.mark(); await sendPrompt({ page }, 'R3 P1 ' + name); },
    // The turn's own end in the host log: the chat draws only the rows in view.
    async replied(name, ms = 60000) {
      await untilTrue(() => finished.has(name) && app.log.after(w.sent).some(r => r.msg === 'unit.end' && r.unit_kind === 'message.turn'), ms, name + ' to end');
      const latest = page.getByRole('button', { name: /jump to latest/ });
      if (await latest.isVisible()) await latest.click();
    },
    async say(name, ms) { await w.start(name); await w.replied(name, ms); },
    async answer(label) {
      await card.locator('label', { hasText: label }).first().click();
      await card.getByRole('button', { name: 'Send answer', exact: true }).click();
    },
    // Presses a tab in the app's own window (1024 by 768, centred on the 1440 by 900 display).
    async show(tab) { native('xdotool', 'mousemove', { Chat: '257', Browser: '507' }[tab], '156', 'click', '1'); await sleep(2500); },
    cards: () => page.evaluate(() => window.cardsShown()),
    // Replaces the rules it is given: [subject, scope, level]; level null removes the rule.
    async setRules(...list) {
      await page.getByRole('tab', { name: 'Admin', exact: true }).click();
      await page.getByText('Tools & Sandbox', { exact: true }).first().click();
      await page.getByRole('heading', { name: 'Permission rules' }).waitFor();
      const want = rules().filter(r => !list.some(([subject, scope]) => r.subject === subject && r.scope === scope)).length + list.filter(l => l[2]).length;
      for (const [subject, scope, level] of list) {
        if (!level) {
          await page.locator('.securityPanel__table').first().getByRole('row').filter({ has: page.getByText(subject, { exact: true }) })
            .filter({ has: page.getByText(scope, { exact: true }) }).getByRole('button', { name: 'Remove' }).click();
          continue;
        }
        const form = page.getByRole('group', { name: 'Add a rule' });
        await form.getByLabel('Subject').fill(subject);
        await form.getByLabel('Scope').fill(scope);
        await form.getByLabel('Level').selectOption(level);
        await page.getByRole('button', { name: 'Add rule', exact: true }).click();
      }
      await page.getByRole('button', { name: 'Save security settings', exact: true }).click();
      await untilTrue(() => rules().length === want && list.every(([subject, scope, level]) => rules().find(r => r.subject === subject && r.scope === scope)?.level === (level ?? undefined)), 15000, 'the rules saved');
      await page.getByRole('tab', { name: 'Chat', exact: true }).click();
    } };
  try {
    await connect(page, mock.port);
    await sendPrompt({ page }, 'R3 setup chat');
    await page.getByText('Run 3 witness ready.', { exact: true }).waitFor();
    await page.getByRole('button', { name: /^Permission tier:/ }).click();
    await page.getByRole('option', { name: /^Full/ }).click();
    await page.getByRole('button', { name: /^Permission tier: Full/ }).waitFor();
    // The app's own window shows its Browser tab with a page in it: a hidden page cannot be captured on Linux.
    lane('warm', ...go(site.url('/form'), /Form page/));
    await w.say('warm');
    await w.show('Browser');
    screen('browser-tab');
    await page.evaluate(() => { // counts every card the page ever shows, so one that came and went is seen too
      const seen = new Set();
      window.cardsShown = () => seen.size;
      new MutationObserver(list => {
        for (const node of list.flatMap(m => [...m.addedNodes])) {
          if (node instanceof Element) for (const c of [node, ...node.querySelectorAll('.askUserDialog')]) if (c.matches('.askUserDialog')) seen.add(c);
        }
      }).observe(document.body, { childList: true, subtree: true });
    });
    const kit = { w, check, note, same, lane, go, until, batch, step, click, run, browserCall, answers, images, texts, lastText, batchOf, batchText, statuses,
      at, project, worktrees, dataRoot, evidence, ROWS, hasRule: (scope) => rules().some(r => r.scope === scope) };
    const { basic, race, rulesPart, stop } = await import('./browser-batch-steps.mjs');
    const { files, publish, covered } = await import('./browser-batch-folders.mjs');
    const all = { basic, race, files, publish, rules: rulesPart, stop, covered };
    for (const part of parts) {
      console.log('--- ' + part);
      await all[part](kit);
    }
  } catch (err) {
    await shot('failure').catch(() => {});
    screen('failure');
    throw err;
  }
} finally {
  await browser?.close().catch(() => {});
  mock?.close();
  site?.close();
  await app?.stop();
  xvfb?.stop();
  if (app) fs.copyFileSync(app.log.file, path.join(evidence, 'gormlin.log.jsonl'));
  fs.writeFileSync(path.join(evidence, 'answers.json'), JSON.stringify(Object.fromEntries(answers), null, 1));
  fs.writeFileSync(path.join(evidence, 'results.json'), JSON.stringify(results, null, 1));
  const checks = results.filter(r => !r.note);
  console.log(checks.filter(r => r.ok).length + ' of ' + checks.length + ' checks passed; evidence=' + evidence);
}
if (results.some(r => !r.ok)) process.exitCode = 1;

async function connect(page, mockPort) {
  await page.getByRole('tab', { name: 'Admin', exact: true }).click();
  await page.getByText('Providers', { exact: true }).first().click();
  await page.getByRole('button', { name: 'Add an OpenAI-compatible host', exact: true }).click();
  const form = page.getByRole('form', { name: 'Add an OpenAI-compatible host' });
  // The one kind of host whose model list Gormlin reads image support from; the address is still the mock's.
  await form.getByLabel('Host', { exact: true }).selectOption('openrouter');
  await form.getByLabel('Base URL').fill('http://127.0.0.1:' + mockPort + '/v1');
  await form.getByLabel('Display name').fill('Browser witness mock');
  await form.getByLabel('API key').fill('witness-not-a-secret');
  await form.locator('input[type=radio][value=operator]').check();
  await form.getByLabel('Input dollars per million tokens').fill('10');
  await form.getByLabel('Output dollars per million tokens').fill('20');
  await form.getByRole('button', { name: 'Connect', exact: true }).click();
  await form.getByText(/Connected\. 1 model found/).waitFor({ timeout: 30000 });
  await form.getByRole('button', { name: 'Done', exact: true }).click();
  await page.getByRole('tab', { name: 'Chat', exact: true }).click();
  await page.getByLabel('Message', { exact: true }).waitFor({ timeout: 30000 });
  const picker = page.getByRole('button', { name: /Message model/ });
  const model = page.getByRole('button', { name: /witness-model/ }).first();
  await picker.click();
  if (!await model.isVisible()) { await page.reload(); await picker.click(); }
  await model.click({ timeout: 25000 });
}
