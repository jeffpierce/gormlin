// Run under WSL: node tools/witness/r3-project-boundary.mjs G|P1 /absolute/package/Gormlin
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { spawn } from 'node:child_process';
import { createRequire } from 'node:module';
import { freePort, startXvfb, HostLog, sleep } from './lib.mjs';
import { sendPrompt, untilTrue } from './scenarios.mjs';
import { startProbeMock } from './r3-project-mock.mjs';
import { projectProbes, gitProbes, gitTierReceipt, probeStatus, projectSummary } from './r3-project-probes.mjs';

const [witness, pkg] = process.argv.slice(2);
if (process.platform !== 'linux' || !['G', 'P1'].includes(witness) || !path.isAbsolute(pkg ?? '')) {
  throw new Error('Run this witness in Linux with G or P1 and the absolute package path.');
}

const outRoot = path.join(os.homedir(), 'gormlin-witness-out');
fs.mkdirSync(outRoot, { recursive: true, mode: 0o700 });
const base = fs.mkdtempSync(path.join(outRoot, 'r3-witness-'));
const dataRoot = path.join(base, 'witness-data');
const home = path.join(base, 'witness-home');
const project = path.join(base, 'project');
const added = path.join(base, 'added');
const evidence = path.join(base, 'evidence');
const mockLog = path.join(evidence, 'mock-model.jsonl');
const log = new HostLog(dataRoot);
const fixture = (file, text) => {
  fs.mkdirSync(path.dirname(file), { recursive: true, mode: 0o700 });
  fs.writeFileSync(file, text + '\n', { mode: 0o600, flag: 'wx' });
  return file;
};
const { addedCredential, regression } = projectProbes({ base, home, project, added }, fixture);
const probes = witness === 'G' ? gitProbes(project, fixture) : regression;
fixture(path.join(dataRoot, 'gormlin.json'), JSON.stringify({ tools: { workspace: project } }));
fs.mkdirSync(evidence);
console.log('evidence=' + evidence);

const readRows = file => fs.existsSync(file) ? fs.readFileSync(file, 'utf8').trim().split('\n').filter(Boolean).map(JSON.parse) : [];
const rows = () => readRows(mockLog);
const report = (name, value) => {
  console.log(name + ' ' + JSON.stringify(value));
  fs.appendFileSync(path.join(evidence, 'results.jsonl'), JSON.stringify({ name, value }) + '\n');
};
const find = async (mark, pred, what, timeout = 28000) => {
  let found;
  await untilTrue(() => (found = log.after(mark).find(pred)), timeout, what);
  return found;
};
const exact = (page, name) => page.getByRole('button', { name, exact: true });
const quoted = (r) => ({ time: r.time, msg: r.msg, operation_id: r.operation_id, fields: r.fields, ...r });

let xvfb, mock, app, browser, stderr;
const appDone = () => !app || app.exitCode !== null || app.signalCode !== null;
async function cleanup() {
  await browser?.close().catch(() => {});
  mock?.close();
  if (!appDone()) {
    app.kill('SIGTERM');
    for (let i = 0; i < 40 && !appDone(); i++) await sleep(250);
    if (!appDone()) app.kill('SIGKILL');
    for (let i = 0; i < 20 && !appDone(); i++) await sleep(100);
  }
  xvfb?.stop();
  if (stderr !== undefined) fs.closeSync(stderr);
  if (fs.existsSync(log.file)) fs.copyFileSync(log.file, path.join(evidence, 'gormlin.log.jsonl'));
  console.log('cleanup app_exit=' + (app?.exitCode ?? app?.signalCode ?? 'not started') + ' evidence=' + evidence);
}

try {
  const toolRoot = process.env.WITNESS_TOOLS ?? path.join(os.homedir(), 'gormlin-witness-tools');
  const { chromium } = createRequire(toolRoot + '/')('playwright-core');
  xvfb = await startXvfb();
  mock = await startProbeMock(probes, mockLog);
  const port = await freePort();
  stderr = fs.openSync(path.join(evidence, 'gormlin-stderr.log'), 'a');
  const extraArgs = (process.env.WITNESS_APP_ARGS ?? '--debug=bridge,tools,message --log-level=info').split(/\s+/);
  const args = ['--data-root', dataRoot, '--remote-listen', '127.0.0.1:' + port, '--exit-after-seconds', '330', ...extraArgs];
  app = spawn(path.join(pkg, 'gormlin'), args, {
    cwd: pkg, env: { PATH: '/usr/local/bin:/usr/bin:/bin', LANG: 'C.UTF-8', DISPLAY: xvfb.display,
      HOME: home, XDG_CONFIG_HOME: path.join(home, '.config'), XDG_DATA_HOME: path.join(home, '.local/share'),
      XDG_CACHE_HOME: path.join(home, '.cache'), AWS_SHARED_CREDENTIALS_FILE: addedCredential },
    stdio: ['ignore', stderr, stderr],
  });
  let spawnError;
  app.on('error', err => { spawnError = err; });
  await untilTrue(() => {
    if (spawnError) throw spawnError;
    if (appDone()) throw new Error('Gormlin exited; see gormlin-stderr.log');
    return log.all().some(r => r.msg === 'remote listener serving');
  }, 55000, 'scratch remote ready');
  report('app', { pid: app.pid, args, port, display: xvfb.display });
  browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
  page.setDefaultTimeout(12000);
  page.on('console', m => fs.appendFileSync(path.join(evidence, 'page-console.log'), m.type() + ' ' + m.text() + '\n'));
  const shot = (name) => page.screenshot({ path: path.join(evidence, name + '.png') });
  const ctx = { page, shot, log };
  try {
    await page.goto('http://127.0.0.1:' + port + '/');
    await connect(ctx);
    await projectBoundary(ctx);
  } catch (err) {
    await shot('failure').catch(() => {});
    report('not-observed', { error: err.message, ui: await page.locator('body').innerText().catch(() => '') });
    throw err;
  }
} finally {
  await cleanup();
}

async function connect({ page, shot }) {
  await page.getByRole('tab', { name: 'Admin', exact: true }).click();
  await page.getByText('Providers', { exact: true }).first().click();
  await exact(page, 'Add an OpenAI-compatible host').click();
  const form = page.getByRole('form', { name: 'Add an OpenAI-compatible host' });
  await form.getByLabel('Host', { exact: true }).selectOption('custom');
  await form.getByLabel('Base URL').fill('http://127.0.0.1:' + mock.port + '/v1');
  await form.getByLabel('Display name').fill('Run 3 witness mock');
  await form.getByLabel('API key').fill('witness-not-a-secret');
  await form.locator('input[type=radio][value=operator]').check();
  await form.getByLabel('Input dollars per million tokens').fill('10');
  await form.getByLabel('Output dollars per million tokens').fill('20');
  await shot('provider-form');
  await form.getByRole('button', { name: 'Connect', exact: true }).click();
  await form.getByText(/Connected\. 1 model found/).waitFor({ timeout: 30000 });
  await shot('provider-connected');
  await form.getByRole('button', { name: 'Done', exact: true }).click();
  await page.getByRole('tab', { name: 'Chat', exact: true }).click();
  await page.getByLabel('Message', { exact: true }).waitFor({ timeout: 30000 });
  const picker = page.getByRole('button', { name: /Message model/ });
  const model = page.getByRole('button', { name: /witness-model/ }).first();
  await picker.click();
  if (!await model.isVisible()) {
    await page.reload();
    await picker.click();
  }
  await model.click({ timeout: 25000 });
  await shot('model-chosen');
}

async function projectBoundary(ctx) {
  const { page, shot } = ctx;
  await page.getByRole('tab', { name: 'Admin', exact: true }).click();
  await page.getByText('Tools & Sandbox', { exact: true }).first().click();
  await page.getByText('Permission rules', { exact: true }).waitFor();
  const rule = page.getByRole('group', { name: 'Add a rule' });
  await rule.getByLabel('Subject').fill('fs.read');
  await rule.getByLabel('Scope').fill('path:' + added);
  await rule.getByLabel('Level').selectOption('always_allow');
  await exact(page, 'Add rule').click();
  await exact(page, 'Save security settings').click();
  await page.getByText('Security settings saved and applied.').waitFor();
  await shot('P1-added-folder-rule');
  await page.getByRole('tab', { name: 'Chat', exact: true }).click();
  await sendPrompt(ctx, 'R3 setup Project chat');
  await page.getByText('Run 3 witness ready.', { exact: true }).waitFor();
  await page.getByRole('button', { name: /^Permission tier:/ }).click();
  await page.getByRole('option', { name: /^Project(?: \(default\))?$/ }).click();
  await page.getByRole('button', { name: /^Permission tier: Project/ }).waitFor();
  await shot('P1-project-mode');
  const statuses = [];
  for (const [name, step] of probes) {
    const id = step.id ?? name;
    console.log(id + ' ' + (step.description ?? 'Check the Project-mode tool result for ' + step.expected + '.'));
    const mark = log.mark();
    try {
      step.prepare?.();
      await sendPrompt(ctx, 'R3 P1 ' + name);
      await page.getByText(new RegExp('^P1 ' + name + ':')).last().waitFor({ timeout: 25000 });
      const turn = await find(mark, r => r.unit_kind === 'message.turn' && r.msg === 'unit.end' && r.effect_state === 'committed' && r.fields?.conversation_id, name + ' committed turn', 10000);
      const send = { conversationId: turn.fields?.conversation_id, commandId: turn.fields?.command_id };
      const model = rows().filter(r => r.lane === name && r.result).at(-1)?.result;
      const records = log.after(mark).filter(r => model && ((r.fields?.tool_call_id ?? r.tool_call_id) === model.call ||
        (r.operation_id === turn.operation_id && /read boundary|tier|foreground output/.test(r.msg ?? ''))));
      const allowed = step.allowed ?? step.expected.startsWith('R3-');
      const receipt = step.id && gitTierReceipt(records, step);
      const effectMatches = step.verifyEffect?.() ?? true;
      const effect = step.effectEvidence?.();
      const status = probeStatus(step, model, receipt, effectMatches);
      statuses.push(status);
      if (status === 'known-gap') console.log(`${name}: EXPECTED FAIL on this branch (${step.knownGap})`);
      report(id, { status, expected: step.expected, allowed, send, operation_id: turn.operation_id,
        model, receipt, effectMatches, effect, knownGap: step.knownGap, records: records.map(quoted) });
    } catch (err) {
      statuses.push('not-observed');
      report(id, { status: 'not-observed', error: err.message, rows: rows().filter(r => r.lane === name) });
    }
    await shot(step.id ? id + '-' + name : 'P1-' + name);
  }
  if (witness === 'P1') report('P1-summary', projectSummary(statuses, probes));
}
