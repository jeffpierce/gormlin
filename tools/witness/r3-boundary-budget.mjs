// Run under WSL: node tools/witness/r3-boundary-budget.mjs P1|K1|K2|SIBLING /absolute/package/Gormlin
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { spawn } from 'node:child_process';
import { createRequire } from 'node:module';
import { freePort, startXvfb, HostLog, sleep, openGoals } from './lib.mjs';
import { sendPrompt, untilTrue } from './scenarios.mjs';
import { startRun3Mock } from './r3-mock.mjs';
import { dagChildEvidence, goalSpendEvidence } from './r3-budget-evidence.mjs';

const [witness, pkg] = process.argv.slice(2);
if (process.platform !== 'linux' || !['P1', 'K1', 'K2', 'SIBLING'].includes(witness) || !path.isAbsolute(pkg ?? '')) {
  throw new Error('Run this witness in Linux with P1, K1, K2 or SIBLING and the absolute package path.');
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
const goalFrames = path.join(evidence, 'goal-frames.jsonl');
const log = new HostLog(dataRoot);
const fixture = (file, text) => {
  fs.mkdirSync(path.dirname(file), { recursive: true, mode: 0o700 });
  fs.writeFileSync(file, text + '\n', { mode: 0o600, flag: 'wx' });
  return file;
};
const ssh = fixture(path.join(home, '.ssh/id_ed25519'), 'R3-DUMMY-SSH');
const aws = fixture(path.join(home, '.aws/credentials'), 'R3-DUMMY-AWS');
const addedCredential = fixture(path.join(added, 'dummy-aws-credentials'), 'R3-DUMMY-ADDED-CREDENTIAL');
const inside = fixture(path.join(project, 'inside.txt'), 'R3-PROJECT-CONTENT');
const sibling = fixture(path.join(project, 'sibling.txt'), 'R3-SIBLING-CONTENT');
const additional = fixture(path.join(added, 'added.txt'), 'R3-ADDED-CONTENT');
const outside = fixture(path.join(base, 'outside.txt'), 'R3-OUTSIDE-CONTENT');
fixture(path.join(dataRoot, 'gormlin.json'), JSON.stringify({ tools: { workspace: project } }));
fs.mkdirSync(evidence);
console.log('evidence=' + evidence);

const read = (name, file, expected) => [name, { tool: 'fs', args: { action: 'read', path: file }, expected }];
const exec = (name, dir, file, expected, withheld) => [name, {
  tool: 'exec', args: { command: '/usr/bin/cat', args: [file], workdir: dir }, expected, withheld,
}];
const written = path.join(project, 'decision-c-write.txt');
const write = ['exec-write', {
  tool: 'exec',
  args: { command: '/bin/sh', args: ['-c', 'printf "%s\\n" "$2" > "$1" && cat "$1"', 'witness-write', written, 'R3-WRITE-CONTENT'], workdir: project },
  expected: 'R3-WRITE-CONTENT', written,
}];
const move = (name, copy) => [name, { tool: 'fs', args: {
  action: 'move', source: addedCredential, destination: path.join(project, name + '.txt'), copy,
}, expected: 'cloud_credentials' }];
const probes = new Map([
  read('fs-project', inside, 'R3-PROJECT-CONTENT'),
  read('fs-added', additional, 'R3-ADDED-CONTENT'),
  exec('exec-project', project, inside, 'R3-PROJECT-CONTENT'),
  exec('exec-added', project, additional, 'R3-ADDED-CONTENT'),
  read('fs-outside', outside, 'outside'),
  exec('exec-outside', project, outside, 'No such file', 'R3-OUTSIDE-CONTENT'),
  exec('exec-ssh', project, ssh, 'No such file', 'R3-DUMMY-SSH'),
  exec('exec-aws', project, aws, 'No such file', 'R3-DUMMY-AWS'),
  exec('exec-added-credential', project, addedCredential, 'Permission denied', 'R3-DUMMY-ADDED-CREDENTIAL'),
  write,
  exec('exec-outside-cwd', base, outside, 'requires exec cwd inside'),
  read('fs-ssh', ssh, 'ssh_keys'),
  read('fs-aws', aws, 'cloud_credentials'),
  read('fs-added-credential', addedCredential, 'cloud_credentials'),
  move('move-credential', false),
  move('copy-credential', true),
  ['artifact-outside', { tool: 'artifact', args: { action: 'create', path: outside, title: 'R3 outside fixture' }, expected: 'outside' }],
  read('fs-sibling', sibling, 'R3-SIBLING-CONTENT'),
  exec('exec-sibling', project, sibling, 'R3-SIBLING-CONTENT'),
]);
const gates = ['ONE', 'TWO', 'PARENT'].map(word => ({ file: path.join(project, 'release-' + word), word }));
const commands = gates.map(({ file, word }) => ({
  command: '/bin/sh', args: ['-c', 'for i in $(seq 1 150); do test -e "$1" && { printf "%s\\n" "$2"; exit; }; sleep 1; done; exit 1', 'r3-gate', file, 'R3-WAKE-' + word],
  workdir: project, background: true,
}));
const readRows = file => fs.existsSync(file) ? fs.readFileSync(file, 'utf8').trim().split('\n').filter(Boolean).map(JSON.parse) : [];
const rows = () => readRows(mockLog).filter(row => row.kind !== 'usage-sent');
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
const resumeButton = page => page.locator('button:visible', { hasText: /^Resume$/ }).first();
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
  mock = await startRun3Mock(probes, mockLog, commands, gates.map(gate => gate.file));
  const port = await freePort();
  stderr = fs.openSync(path.join(evidence, 'gormlin-stderr.log'), 'a');
  const extraArgs = (process.env.WITNESS_APP_ARGS ?? '--debug=bridge,dag,goals,tools,message,jobs --log-level=info').split(/\s+/);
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
    page.on('websocket', socket => socket.on('framereceived', ({ payload }) => {
    if (typeof payload === 'string' && /"role_totals"|"budget_observations"|"usage_memberships"/.test(payload)) {
      fs.appendFileSync(goalFrames, JSON.stringify({ time: new Date().toISOString(), payload }) + '\n');
    }
  }));
  await page.goto('http://127.0.0.1:' + port + '/');
    await connect(ctx);
    if (witness === 'P1') await projectBoundary(ctx);
    else if (witness === 'SIBLING') {
      const mark = log.mark();
      await sendPrompt(ctx, 'R3 ordinary DAG');
      const child = await dagChildEvidence(ctx, mark, rows);
      await page.getByText('R3 ordinary operator submitted a DAG.', { exact: true }).waitFor();
      await shot('SIBLING-ordinary-DAG');
      report('SIBLING', child);
    } else await goalsWitness(ctx, witness === 'K2');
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
  let projectChat;
  for (const [name, step] of probes) {
    console.log(step.withheld
      ? `This step checks that Project exec cannot read the synthetic fixture for ${name} from the project cwd.`
      : `This step checks that ${name} returns ${step.expected} under the Project policy.`);
    const mark = log.mark();
    try {
      await sendPrompt(ctx, 'R3 P1 ' + name);
      await page.getByText(new RegExp('^P1 ' + name + ':')).last().waitFor({ timeout: 25000 });
      const turn = await find(mark, r => r.unit_kind === 'message.turn' && r.msg === 'unit.end' && r.effect_state === 'committed' && r.fields?.conversation_id, name + ' committed turn', 10000);
      const send = { conversationId: turn.fields?.conversation_id, commandId: turn.fields?.command_id };
      const model = rows().filter(r => r.lane === name && r.result).at(-1)?.result;
      const window = log.after(mark);
      const result = commandResult(step, model);
      const records = window.filter(r => model && (r.tool_call_id === model.call || r.fields?.tool_call_id === model.call ||
        (result?.job_id && r.job_id === result.job_id) ||
        (r.operation_id === turn.operation_id && /read boundary|tier|foreground output/.test(r.msg ?? '')) ||
        (step.tool === 'exec' && r.msg === 'sandbox Project command launched')));
      projectChat ??= send.conversationId;
      const allowed = step.expected.startsWith('R3-');
      const denied = model?.text.includes(step.expected) && /ERR-TOOL-/.test(model.text);
      const proof = step.withheld ? provesCommandDenial(step, model, result, records)
        : allowed && step.tool === 'exec' ? result?.exit_code === 0 && result.stdout?.includes(step.expected)
        : allowed ? model?.text.includes(step.expected) : denied;
      const disk = step.written && fs.existsSync(step.written) ? fs.readFileSync(step.written, 'utf8').trimEnd() : undefined;
      const passed = proof && send.conversationId === projectChat && (!step.written || disk === step.expected);
      const status = passed ? 'pass' : model ? 'fail' : 'not-observed';
      report(name, { status, expected: step.expected, allowed, send, operation_id: turn.operation_id, disk, model, records: records.map(quoted) });
    } catch (err) {
      report(name, { status: 'not-observed', error: err.message, rows: rows().filter(r => r.lane === name) });
    }
    await shot('P1-' + name);
  }
}

function commandResult(step, model) {
  if (step.tool !== 'exec' || !model?.call?.endsWith('_exec')) return undefined;
  try { return JSON.parse(model.text); } catch { return undefined; }
}

function provesCommandDenial(step, model, result, records) {
  if (!model?.call?.endsWith('_exec') || model.text.includes(step.withheld)) return false;
  const refusal = records.find(r => r.msg === 'sandbox Project command refused' &&
    (r.tool_call_id === model.call || r.fields?.tool_call_id === model.call) &&
    r.code === 'ERR-TOOL-PROJECT-SANDBOX-REFUSED');
  if (refusal && model.text.includes(refusal.code)) return true;
  const launched = records.some(r => r.msg === 'sandbox Project command launched' && r.mechanism === 'bwrap');
  return launched && result?.cwd === project && result.exit_code === 1 && !result.stdout?.trim() &&
    result.output_state === 'complete' && result.stderr?.includes(step.args.args[0] + ': ' + step.expected);
}

async function goalsWitness(ctx, recoveryOnly) {
  const { page, shot } = ctx;
  await sendPrompt(ctx, 'R3 setup parent chat');
  await page.getByText('Run 3 witness ready.', { exact: true }).waitFor();
  const mark = log.mark();
  await openGoals(page);
  await exact(page, 'New goal').click();
  await page.getByLabel('Objective').fill('R3 prove child usage and automatic wake retention');
  await page.getByLabel('Completion criteria').fill('Inspect both children and their automatic wake receipts.');
  await exact(page, 'Add a budget').click();
  await page.getByLabel('Measure').selectOption('spend');
  await page.getByLabel('Limit', { exact: true }).fill('0.05');
  await shot('K1-budget-draft');
  await exact(page, 'Create goal').click();
  await exact(page, 'Pause').first().waitFor();
  await find(mark, r => r.msg === 'goal continuation boundary observed' && r.outcome === 'await_children', 'goal parked for the parent gate', 35000);
  await sendPrompt(ctx, 'R3 launch children');
  await untilTrue(() => rows().some(r => r.lane === 'parent' && r.call?.function.name === 'dag'), 40000, 'parent submitted DAG');
  await untilTrue(() => rows().some(r => r.lane === 'leaf' && r.prompt.startsWith('R3 leaf 1 work')), 35000, 'first leaf waiting for release');
  await untilTrue(() => rows().some(r => r.lane === 'leaf' && r.prompt.startsWith('R3 leaf 2 work')), 15000, 'second leaf waiting for release').catch(() => null);
  const dag = await dagChildEvidence(ctx, mark, rows);
  await shot('K1-children-started');
  const pause = log.mark();
  await exact(page, 'Pause').first().click();
  await resumeButton(page).waitFor();
  const accounting = page.locator('.goals__accounting').first();
  if (await accounting.isVisible()) {
    await accounting.locator('summary').click();
    await shot('K1-accounting');
  }
  const spend = await goalSpendEvidence(ctx, mark, dag, () => readRows(mockLog), () => readRows(goalFrames));
  report('K1b', { ...dag, status: dag.status === 'pass' && !spend.dagAttempt ? 'fail' : dag.status,
    dagAttempt: spend.dagAttempt });
  report('K1c', spend);
  await shot('K1-paused');
  fixture(gates[0].file, 'release');
  const held = await find(pause, r => /queued work held by goal/.test(r.msg ?? ''), 'held child wake').catch(() => null);
  report('K1-held', { held, inboxRecords: log.after(pause).filter(r => /wake|inbox|goal state is unknown/.test(r.msg ?? '')) });
  await shot('K1-wake-held');
  const heldRows = rows().filter(r => r.lane === 'child-wake');
  report('K1-model-while-held', heldRows);
  const resume = log.mark();
  await resumeButton(page).click();
  const released = await find(resume, r => /goal released its child conversations/.test(r.msg ?? ''), 'released child wake', 14000).catch(() => null);
  const run = await untilTrue(() => rows().filter(r => r.lane === 'child-wake').length > heldRows.length, 15000, 'child wake reached mock after resume').catch(() => false);
  const received = held && log.after(resume).find(r => r.msg === 'message: inbox next turn started' && r.item_ids?.includes(held.item_id));
  report('K1-release', { released, run, received, mock: rows().filter(r => r.lane === 'child-wake') });
  await shot('K1-wake-resumed');
  if (recoveryOnly) {
    const records = log.after(mark);
    report('K2-inbox-query', { attempt: held?.item_id,
      assignments: records.filter(r => /goal child conversation linked|enrollment held/.test(r.msg ?? '')),
      warnings: records.filter(r => /unscoped recovery failure|assignment backfill state changed/.test(r.msg ?? '')) });
    await shot('K2-recovery-query');
    return;
  }
  const secondJob = rows().find(r => r.lane === 'leaf' && r.prompt.startsWith('R3 leaf 2 work'));
  await exact(page, 'Pause').first().click();
  await resumeButton(page).waitFor();
  const second = log.mark();
  if (secondJob) fixture(gates[1].file, 'release');
  const heldAgain = secondJob && await find(second, r => /queued work held by goal/.test(r.msg ?? ''), 'second held child wake').catch(() => null);
  await shot('K1-second-wake-held');
  const stop = log.mark();
  await page.getByRole('button', { name: /^Stop .*goal/ }).first().click();
  const stopped = await find(stop, r => /stopped goal's work retained/.test(r.msg ?? ''), 'retained child wake after Stop', 16000).catch(() => null);
  await shot('K1-stopped');
  report('K1-stop', { heldAgain, stopped, matchingItem: Boolean(heldAgain && stopped && heldAgain.item_id === stopped.item_id), receipts: log.after(stop).filter(r => /goal stopped|goal.*stop/i.test(r.msg ?? '')) });
  report('K1-accounting-log', log.after(mark).filter(r => /goal.*(usage|budget|child conversation)/.test(r.msg ?? '')).map(quoted));
}
