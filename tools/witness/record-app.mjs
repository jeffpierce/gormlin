// The scratch app, page and results file that goal-text.mjs and summary-cut.mjs share.
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { createRequire } from 'node:module';
import { freePort, startXvfb, startApp, sleep, HostLog } from './lib.mjs';
import { untilTrue } from './scenarios.mjs';

export const button = (p, name) => p.getByRole('button', { name, exact: true });

// Folders of one run: its own data root, a project folder and the evidence.
export function scratch(name) {
  const pkg = process.argv[2];
  if (process.platform !== 'linux' || !path.isAbsolute(pkg ?? '')) throw new Error('Run this witness in Linux with the absolute package path.');
  const outRoot = path.join(os.homedir(), 'gormlin-witness-out');
  fs.mkdirSync(outRoot, { recursive: true, mode: 0o700 });
  const base = fs.mkdtempSync(path.join(outRoot, name + '-witness-'));
  const run = { pkg, base, dataRoot: path.join(base, 'witness-data'), project: path.join(base, 'project'), evidence: path.join(base, 'evidence'), results: [] };
  for (const d of [run.dataRoot, run.project, run.evidence]) fs.mkdirSync(d, { recursive: true });
  run.requests = path.join(run.evidence, 'requests');
  fs.writeFileSync(path.join(run.dataRoot, 'gormlin.json'), JSON.stringify({ tools: { workspace: run.project } }));
  run.check = (check, ok, seen) => {
    run.results.push({ name: check, ok, seen });
    console.log((ok ? 'PASS ' : 'FAIL ') + check + ' | ' + JSON.stringify(seen).slice(0, 700));
  };
  return run;
}

// Runs body(ui) with the app, a browser page and the mock, and stops all of them whatever happens.
export async function withApp(run, mock, body) {
  let xvfb, app, browser;
  const ui = { mock, log: new HostLog(run.dataRoot) };
  try {
    const { chromium } = createRequire((process.env.WITNESS_TOOLS ?? path.join(os.homedir(), 'gormlin-witness-tools')) + '/')('playwright-core');
    xvfb = await startXvfb();
    const port = await freePort();
    const start = async () => {
      const m = ui.log.mark();
      app = await startApp({ pkg: run.pkg, dataRoot: run.dataRoot, port, display: xvfb.display, outDir: run.evidence, extraArgs: ['--log-level=info'] });
      // startApp also accepts the ready lines of an earlier boot; wait for this one's.
      await untilTrue(() => ui.log.after(m).some((r) => r.msg === 'remote listener serving'), 90000, 'this boot is serving');
    };
    await start();
    browser = await chromium.launch();
    ui.page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
    ui.page.setDefaultTimeout(20000);
    ui.shot = (name) => ui.page.screenshot({ path: path.join(run.evidence, name + '.png') });
    const load = () => ui.page.goto('http://127.0.0.1:' + port + '/');
    ui.restart = async () => {
      await app.stop();
      await start();
      await load();
      await ui.page.getByLabel('Message', { exact: true }).waitFor({ timeout: 60000 });
      await sleep(2000);
    };
    // Quiet: the mock owes no answer and got no request for a while, and no turn is running on the page.
    ui.quiet = async (ms = 3000, limit = 120000) => {
      await untilTrue(async () => mock.busy === 0 && Date.now() - mock.last > ms && !await button(ui.page, 'Stop current chat').isVisible(), limit, 'the chat is quiet');
    };
    await load();
    try { await body(ui); } catch (err) { await ui.shot('failure').catch(() => {}); throw err; }
  } catch (err) {
    run.check('the script ran to its end', false, String(err.stack ?? err).slice(0, 600));
  } finally {
    await browser?.close().catch(() => {});
    await app?.stop();
    mock.close();
    xvfb?.stop();
    if (fs.existsSync(ui.log.file)) fs.copyFileSync(ui.log.file, path.join(run.evidence, 'gormlin.log.jsonl'));
    if (mock.strays.length) console.log('mock strays: ' + JSON.stringify(mock.strays).slice(0, 600));
    fs.writeFileSync(path.join(run.evidence, 'results.json'), JSON.stringify(run.results, null, 1));
    console.log(run.results.filter((r) => r.ok).length + ' of ' + run.results.length + ' checks passed; evidence=' + run.evidence);
  }
  if (run.results.some((r) => !r.ok)) process.exitCode = 1;
}

// Admin > Providers > Add an OpenAI-compatible host, then the model picker.
export async function connectCompat(ui, model) {
  const { page } = ui;
  await page.getByRole('tab', { name: 'Admin', exact: true }).click();
  await page.getByText('Providers', { exact: true }).first().click();
  await button(page, 'Add an OpenAI-compatible host').click();
  const form = page.getByRole('form', { name: 'Add an OpenAI-compatible host' });
  await form.getByLabel('Host', { exact: true }).selectOption('custom');
  await form.getByLabel('Base URL').fill('http://127.0.0.1:' + ui.mock.port + '/v1');
  await form.getByLabel('Display name').fill('Recording mock');
  await form.getByLabel('API key').fill('witness-not-a-secret');
  await form.locator('input[type=radio][value=operator]').check();
  await form.getByLabel('Input dollars per million tokens').fill('1');
  await form.getByLabel('Output dollars per million tokens').fill('1');
  await button(form, 'Connect').click();
  await form.getByText(/Connected\. 1 model found/).waitFor({ timeout: 30000 });
  await button(form, 'Done').click();
  await pickModel(ui, model);
}

// Admin > Providers > Add account with a pasted OpenAI key: the real OpenAI route, which only calls https://api.openai.com.
export async function connectOpenAI(ui, model) {
  const { page } = ui;
  await page.getByRole('tab', { name: 'Admin', exact: true }).click();
  await page.getByText('Providers', { exact: true }).first().click();
  await button(page, 'Add account').click();
  const form = page.getByRole('form', { name: 'Add account' });
  await form.getByLabel('Provider').selectOption('openai-api');
  await form.getByLabel('OpenAI API key').fill('sk-witness-not-a-secret-0000000000000000');
  await button(form, 'Connect').click();
  await ui.shot('openai-connecting');
  await form.getByRole('button', { name: /^Connect/ }).waitFor({ state: 'detached', timeout: 30000 }).catch(() => {});
  await ui.shot('openai-connected');
  await pickModel(ui, model);
}

export async function pickModel(ui, model) {
  const { page } = ui;
  await page.getByRole('tab', { name: 'Chat', exact: true }).click();
  await page.getByLabel('Message', { exact: true }).waitFor({ timeout: 30000 });
  const picker = page.getByRole('button', { name: /Message model/ });
  const row = page.getByRole('button', { name: new RegExp(model) }).first();
  await picker.click();
  if (!await row.isVisible()) { await page.reload(); await picker.click(); }
  await row.click({ timeout: 25000 });
  await ui.shot('model-chosen');
}
