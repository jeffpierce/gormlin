// Run under WSL: node tools/witness/permissions.mjs /absolute/package/Gormlin
// Permission rules and the Ask card, clicked in the real UI: rules are added in Admin, a scripted local
// model calls fs, the harness answers the card, and the files on disk and the saved rules are read back.
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { createRequire } from 'node:module';
import { freePort, startXvfb, startApp } from './lib.mjs';
import { sendPrompt, untilTrue } from './scenarios.mjs';
import { startProbeMock } from './r3-project-mock.mjs';

const pkg = process.argv[2];
if (process.platform !== 'linux' || !path.isAbsolute(pkg ?? '')) throw new Error('Run this witness in Linux with the absolute package path.');

const outRoot = path.join(os.homedir(), 'gormlin-witness-out');
fs.mkdirSync(outRoot, { recursive: true, mode: 0o700 });
const base = fs.mkdtempSync(path.join(outRoot, 'permission-witness-'));
const dataRoot = path.join(base, 'witness-data');
const project = path.join(base, 'project');
const evidence = path.join(base, 'evidence');
const mockLog = path.join(evidence, 'mock-model.jsonl');
const at = (...parts) => path.join(project, ...parts);
const put = (file, text = 'fixture') => { fs.mkdirSync(path.dirname(file), { recursive: true }); fs.writeFileSync(file, text + '\n'); };
const has = (...parts) => fs.existsSync(at(...parts));
fs.mkdirSync(dataRoot, { recursive: true });
fs.mkdirSync(evidence);
fs.writeFileSync(path.join(dataRoot, 'gormlin.json'), JSON.stringify({ tools: { workspace: project } }));
for (const f of ['ask-from/a.txt', 'ask-from/once.txt', 'ask-from/no.txt', 'ask-from/late.txt', 'ask-from/to-denied.txt',
  'tree/open.txt', 'tree/secret/s.txt']) put(at(f), 'needle ' + f);
for (const d of ['ask-to', 'denied']) fs.mkdirSync(at(d));

const move = (source, destination) => ({ tool: 'fs', args: { action: 'move', source: at(source), destination: at(destination) } });
const probes = new Map(Object.entries({
  always: move('ask-from/a.txt', 'ask-to/a.txt'),
  'always-again': move('ask-from/a.txt', 'ask-to/a.txt'),
  once: move('ask-from/once.txt', 'open/once.txt'),
  refuse: move('ask-from/no.txt', 'open/no.txt'),
  late: move('ask-from/late.txt', 'open/late.txt'),
  'to-denied': move('ask-from/to-denied.txt', 'denied/x.txt'),
  'delete-tree': { tool: 'fs', args: { action: 'delete', path: at('tree'), recursive: true } },
  'move-tree': move('tree', 'tree-moved'),
  search: { tool: 'fs', args: { action: 'search', directory: at('tree'), pattern: 'needle' } },
}));
fs.mkdirSync(at('open'));

const results = [];
const check = (name, ok, seen) => {
  results.push({ name, ok, seen });
  console.log((ok ? 'PASS ' : 'FAIL ') + name + (ok ? '' : ' ' + JSON.stringify(seen)));
};
// The saved rules, as the host wrote them; a missing list throws instead of reading as empty.
const rules = () => {
  const list = JSON.parse(fs.readFileSync(path.join(dataRoot, 'settings.json'), 'utf8')).config.Security.permissions;
  if (!Array.isArray(list)) throw new Error('settings.json has no permission rule list');
  return list;
};
const saved = (level) => rules().filter(r => r.level === level).map(r => r.scope).sort();
const modelSaw = (name) => fs.readFileSync(mockLog, 'utf8').trim().split('\n').map(JSON.parse).filter(r => r.lane === name && r.result).at(-1)?.result.text ?? '';

let xvfb, mock, app, browser;
try {
  const { chromium } = createRequire((process.env.WITNESS_TOOLS ?? path.join(os.homedir(), 'gormlin-witness-tools')) + '/')('playwright-core');
  xvfb = await startXvfb();
  mock = await startProbeMock(probes, mockLog);
  const port = await freePort();
  app = await startApp({ pkg, dataRoot, port, display: xvfb.display, outDir: evidence, extraArgs: ['--log-level=info'] });
  browser = await chromium.launch();
  const open = async () => {
    const p = await browser.newPage({ viewport: { width: 1440, height: 900 } });
    p.setDefaultTimeout(15000);
    await p.goto('http://127.0.0.1:' + port + '/');
    return p;
  };
  const page = await open();
  const shot = (name) => page.screenshot({ path: path.join(evidence, name + '.png') });
  const ctx = { page, shot, log: app.log };
  const button = (p, name) => p.getByRole('button', { name, exact: true });
  try {
    await connect(page, shot);
    await security(page);
    for (const [scope, level] of [['ask-from', 'ask'], ['ask-to', 'ask'], ['denied', 'deny'], ['tree/secret', 'deny']]) await addRule(page, scope, level);
    await save(page);
    await shot('rules-saved');
    check('the four rules are saved', rules().length === 4, rules());

    await sendPrompt(ctx, 'R3 setup chat');
    await page.getByText('Run 3 witness ready.', { exact: true }).waitFor();
    await page.getByRole('button', { name: /^Permission tier:/ }).click();
    await page.getByRole('option', { name: /^Full/ }).click();
    await page.getByRole('button', { name: /^Permission tier: Full/ }).waitFor();

    const card = page.locator('.askUserDialog');
    const answer = async (label) => {
      await card.locator('label', { hasText: label }).first().click();
      await button(card, 'Send answer').click();
    };
    const replied = (name) => page.getByText(new RegExp('^P1 ' + name + ':')).last().waitFor({ timeout: 30000 });
    const asks = async (name) => { await sendPrompt(ctx, 'R3 P1 ' + name); await card.waitFor(); await shot(name + '-card'); return card.innerText(); };
    const quiet = async (name) => { // no card may appear: the reply arrives without an answer
      await sendPrompt(ctx, 'R3 P1 ' + name);
      await replied(name);
      await shot(name);
    };

    let text = await asks('always');
    check('one card names both ends of the move', text.includes(at('ask-from', 'a.txt')) && text.includes(at('ask-to', 'a.txt')), text);
    check('the card heads with the question and keeps the details on their own lines',
      (await card.locator('h2').innerText()).trim() === 'Allow this call?' && /\nTarget: /.test(text) && /\nCall: /.test(text), text);
    await answer('Always allow');
    await replied('always');
    await shot('always-done');
    check('Always allow runs the move it was asked for', !has('ask-from', 'a.txt') && has('ask-to', 'a.txt'), modelSaw('always'));
    check('it saves one rule per end and keeps the others', saved('always_allow').length === 2 && rules().length === 6, rules());

    fs.renameSync(at('ask-to/a.txt'), at('ask-from/a.txt'));
    await quiet('always-again');
    check('the same move does not ask again', has('ask-to', 'a.txt'), modelSaw('always-again'));

    let before = JSON.stringify(rules());
    await asks('once');
    await answer('Allow once');
    await replied('once');
    check('Allow once runs the call and saves nothing', has('open', 'once.txt') && JSON.stringify(rules()) === before, modelSaw('once'));

    await asks('refuse');
    await answer('Deny');
    await replied('refuse');
    check('Deny leaves the file and saves nothing', has('ask-from', 'no.txt') && !has('open', 'no.txt') && JSON.stringify(rules()) === before, modelSaw('refuse'));

    // A second window saves a Deny for the same file while the first window's card is open.
    const other = await open();
    await security(other);
    await addRule(other, 'ask-from/late.txt', 'deny');
    await asks('late');
    await other.evaluate(() => [...document.querySelectorAll('button')].find(b => b.textContent === 'Save security settings').click());
    await untilTrue(() => saved('deny').includes('path:' + at('ask-from/late.txt')), 15000, 'the late Deny saved');
    before = JSON.stringify(rules());
    await answer('Always allow');
    await replied('late');
    await shot('late-done');
    check('a Deny saved while the card was open wins', has('ask-from', 'late.txt') && !has('open', 'late.txt'), modelSaw('late'));
    check('and Always allow then saves nothing', JSON.stringify(rules()) === before, rules());
    await other.close();

    await quiet('to-denied');
    check('a move into a denied folder is refused without a card', has('ask-from', 'to-denied.txt') && !has('denied', 'x.txt'), modelSaw('to-denied'));
    await quiet('delete-tree');
    check('deleting a folder that holds a denied one deletes nothing', has('tree', 'open.txt') && has('tree', 'secret', 's.txt'), modelSaw('delete-tree'));
    await quiet('move-tree');
    check('moving that folder moves nothing', has('tree', 'secret', 's.txt') && !has('tree-moved'), modelSaw('move-tree'));
    await quiet('search');
    check('search shows the open file and not the denied one', modelSaw('search').includes('open.txt') && !modelSaw('search').includes('s.txt'), modelSaw('search'));

    await security(page);
    await shot('rules-after');
    await page.reload();
    await security(page);
    await shot('rules-after-reload');
    check('Admin shows the saved Always allow rules', await page.locator('.securityPanel__table').first().getByText(at('ask-to', 'a.txt')).count() > 0, 'rules-after-reload.png');
  } catch (err) {
    await shot('failure').catch(() => {});
    throw err;
  }

  async function security(p) {
    await p.getByRole('tab', { name: 'Admin', exact: true }).click();
    await p.getByText('Tools & Sandbox', { exact: true }).first().click();
    await p.getByRole('heading', { name: 'Permission rules' }).waitFor();
  }
  async function addRule(p, scope, level) {
    const form = p.getByRole('group', { name: 'Add a rule' });
    await form.getByLabel('Subject').fill('fs');
    await form.getByLabel('Scope').fill('path:' + at(scope));
    await form.getByLabel('Level').selectOption(level);
    await button(p, 'Add rule').click();
  }
  async function save(p) {
    await button(p, 'Save security settings').click();
    await p.getByText(/Security settings (saved and )?applied/).first().waitFor();
  }
} finally {
  await browser?.close().catch(() => {});
  mock?.close();
  await app?.stop();
  xvfb?.stop();
  if (app) fs.copyFileSync(app.log.file, path.join(evidence, 'gormlin.log.jsonl'));
  fs.writeFileSync(path.join(evidence, 'results.json'), JSON.stringify(results, null, 1));
  console.log(results.filter(r => r.ok).length + ' of ' + results.length + ' checks passed; evidence=' + evidence);
}
if (results.some(r => !r.ok)) process.exitCode = 1;

async function connect(page, shot) {
  await page.getByRole('tab', { name: 'Admin', exact: true }).click();
  await page.getByText('Providers', { exact: true }).first().click();
  await page.getByRole('button', { name: 'Add an OpenAI-compatible host', exact: true }).click();
  const form = page.getByRole('form', { name: 'Add an OpenAI-compatible host' });
  await form.getByLabel('Host', { exact: true }).selectOption('custom');
  await form.getByLabel('Base URL').fill('http://127.0.0.1:' + mock.port + '/v1');
  await form.getByLabel('Display name').fill('Permission witness mock');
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
  await shot('model-chosen');
}