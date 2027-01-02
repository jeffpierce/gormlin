// An agent set in Admin > Tools & Sandbox to run commands in a container really runs them in Docker:
// Alpine's /etc/alpine-release and Docker's /.dockerenv are there, /workspace is the chat's git
// project, and proof.txt the container writes appears on the host. Admin shows the container runtime
// Ready on its own check and after Refresh. The sandbox override is chosen by exact roster id
// (agent:prime:main), Container and the image, saved with Save sandbox override, confirmed from the
// panel's fresh readback (status, settings.json, list) and kept across leaving Admin and an app
// restart. The real agents tool Ask card (agent-sandbox-approval.mjs) then asks before any change
// and restores the row. Under Project access the host refuses the command (no host fallback) and
// the distinct marker is absent.
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { admin } from './local-model.mjs';
import { sandboxApproval } from './agent-sandbox-approval.mjs';
import { choose } from './send-after-access.mjs';
import { requireAll, sendPrompt, untilLine, untilTrue } from './scenarios.mjs';

const AGENT = 'agent:prime:main';
const IMAGE = 'alpine:3.21';
const PROOF_MARKER = 'AGENT_CONTAINER_PROOF';
const REFUSAL_MARKER = 'PROJECT_REFUSAL_MARKER_AGENT_CONTAINER';
const calls = (...list) => `WITNESS_CALLS ${JSON.stringify(list)}`;
const RUNTIME_SETTLED = /Ready:\s*docker\b|No container runtime:|engine is unavailable:|could not be checked\./;
const RUNTIME_READY = /Ready:\s*docker\b/;

export async function agentContainer(ctx) {
  let { page } = ctx;
  const project = path.join(path.dirname(ctx.mockLog), 'container-project');
  fs.rmSync(project, { recursive: true, force: true });
  execFileSync('git', ['init', '-q', project]); // a git project outside the data root, like work-folder
  await ctx.restartApp(undefined, { cwd: project });
  ({ page } = ctx);

  const mockRows = () => fs.readFileSync(ctx.mockLog, 'utf8').split('\n').filter(Boolean)
    .map((l) => { try { return JSON.parse(l); } catch { return {}; } });
  const answers = () => mockRows()
    .filter((r) => r.kind === 'tool-result' && !/^call_wit_tool_search/.test(r.for || ''))
    .map((r) => r.content || '');
  const stage = (name, fields, required = {}) => {
    const shown = Object.entries(fields).map(([k, v]) => `${k}=${typeof v === 'string' ? v : JSON.stringify(v)}`).join(' | ');
    console.log(`agent-container ${name}: ${shown}`);
    ctx.results.push({ name: `agent-container:${name}`, ...fields });
    requireAll(`agent-container ${name}`, required);
  };

  const openTools = async () => {
    await admin(page, 'Tools & Sandbox');
    await page.getByRole('heading', { name: 'Agent sandboxes', exact: true }).waitFor({ timeout: 30000 });
  };
  await openTools();

  // Container runtime: the panel's own check on open, then its Refresh button, must each show Ready.
  const runtimeCard = page.locator('.adminRuntime__card')
    .filter({ has: page.getByRole('heading', { name: 'Container runtime', exact: true }) });
  await runtimeCard.waitFor({ timeout: 30000 });
  const runtimeText = async () => (await runtimeCard.innerText()).replace(/\s+/g, ' ').trim();
  await untilTrue(async () => RUNTIME_SETTLED.test(await runtimeText()), 30000, 'the runtime card left its checking line').catch(() => {});
  const initialRuntime = await runtimeText();
  const bootReceipt = ctx.log.all().filter((r) => r.msg === 'sandbox.container.detected' || r.msg === 'sandbox.container.unavailable').pop() || null;
  const bootCheck = ctx.log.all().filter((r) => r.msg === 'container runtime refresh requested from Admin').pop() || null;
  const receiptWords = (r) => (r ? [r.msg, r.runtime && `runtime=${r.runtime}`, r.version && `version=${r.version}`,
    r.path && `path=${r.path}`, r.available !== undefined && `available=${r.available}`, r.cause && `cause=${r.cause}`].filter(Boolean).join(' ') : 'none');
  const checkWords = (r) => (r ? `available=${r.available} runtime=${r.runtime || ''} cause=${r.cause || ''}` : 'none');
  stage('runtime-initial', { card: initialRuntime, detection_receipt: receiptWords(bootReceipt), admin_check_line: checkWords(bootCheck) }, {
    'the initial runtime check shows Ready with docker': RUNTIME_READY.test(initialRuntime),
    'the host log records the initial check detecting docker': bootReceipt?.msg === 'sandbox.container.detected' && bootReceipt.runtime === 'docker',
  });
  await ctx.shot('runtime-initial');

  const tRefresh = ctx.log.mark();
  await runtimeCard.getByRole('button', { name: 'Refresh', exact: true }).click();
  const refreshReceipt = await untilLine(ctx, tRefresh,
    (r) => r.msg === 'sandbox.container.detected' || r.msg === 'sandbox.container.unavailable', 30000);
  const adminRefresh = ctx.log.after(tRefresh).find((r) => r.msg === 'container runtime refresh requested from Admin') || null;
  await untilTrue(async () => RUNTIME_READY.test(await runtimeText()), 30000, 'the runtime card showed Ready after Refresh').catch(() => {});
  const refreshedRuntime = await runtimeText();
  stage('runtime-refresh', {
    card: refreshedRuntime,
    detection_receipt: receiptWords(refreshReceipt),
    admin_refresh_line: checkWords(adminRefresh),
  }, {
    'Refresh sent a new check to the host': Boolean(adminRefresh) && adminRefresh.available === true && adminRefresh.runtime === 'docker',
    'Refresh detected Docker': refreshReceipt?.msg === 'sandbox.container.detected' && refreshReceipt.runtime === 'docker',
    'the runtime card shows Ready with docker after Refresh': RUNTIME_READY.test(refreshedRuntime),
  });
  await ctx.shot('runtime-refreshed');

  const settingsFile = path.join(ctx.dataRoot, 'settings.json');
  const storedRaw = () => {
    if (!fs.existsSync(settingsFile)) return undefined;
    try { return JSON.parse(fs.readFileSync(settingsFile, 'utf8'))?.config?.Security?.sandboxes; } catch { return 'unreadable'; }
  };
  const storedSummary = () => { const raw = storedRaw(); return raw === undefined ? 'config.Security.sandboxes is absent' : raw; };
  const hasStoredRow = () => {
    const raw = storedRaw();
    return Array.isArray(raw) && raw.some((r) => r.agent === AGENT && r.mode === 'container' && r.image === IMAGE);
  };

  // Built from the current page each time: a restart replaces the page, so none of these is kept.
  // The form's own fields are found by their label words inside the fieldset (its Mode select is
  // not the egress card's), not by exact wording.
  const sandboxCard = () => page.locator('.adminRuntime__card')
    .filter({ has: page.getByRole('heading', { name: 'Agent sandboxes', exact: true }) });
  const boxForm = () => sandboxCard().getByRole('group', { name: /sandbox override/i });
  const boxAgent = () => boxForm().getByLabel(/agent/i);
  const boxMode = () => boxForm().getByLabel(/mode/i);
  const boxImage = () => boxForm().getByLabel(/image/i);
  const boxSave = () => boxForm().getByRole('button', { name: /save sandbox override/i });
  const uiRows = async () => {
    const list = sandboxCard().locator('ul.adminRuntime__list li');
    const rows = [];
    for (let i = 0; i < await list.count(); i++) rows.push((await list.nth(i).innerText()).replace(/\s+/g, ' ').trim());
    return rows;
  };
  const hasUiRow = (rows) => rows.some((t) => t.includes(AGENT) && t.includes('Container') && t.includes(IMAGE));

  // Choose the exact roster agent id, Container and the image, then Save sandbox override (no
  // draft row and no separate Save security settings: this save applies and reads back itself).
  const agentOptions = await boxAgent().locator('option').evaluateAll((els) => els.map((e) => e.value));
  await boxAgent().selectOption(AGENT);
  await boxMode().selectOption('container');
  await boxImage().fill(IMAGE);
  const chosen = { agent: await boxAgent().inputValue(), mode: await boxMode().inputValue(), image: await boxImage().inputValue() };
  const tSave = ctx.log.mark();
  await boxSave().click();
  const statusLoc = boxForm().getByRole('status');
  const statusShown = await statusLoc.waitFor({ timeout: 30000 }).then(() => true, () => false);
  const saveText = statusShown ? (await statusLoc.innerText()).trim() : 'NO saved and read back status within 30s';
  const problemTexts = await sandboxCard().getByRole('alert').allInnerTexts().catch(() => []);
  const published = await untilLine(ctx, tSave, (r) => r.msg === 'configuration published', 30000);
  const committed = await untilLine(ctx, tSave, (r) => r.msg === 'configuration action committed', 5000);
  const securityCommitted = await untilLine(ctx, tSave, (r) => r.msg === 'security settings committed', 5000);
  const savedUi = await uiRows();
  stage('sandbox-override-save', {
    agent_options: agentOptions,
    chosen: `agent=${chosen.agent} mode=${chosen.mode} image=${chosen.image}`,
    save_status: saveText,
    alerts: problemTexts,
    published: published ? `${published.previous_revision}->${published.revision} source=${published.source}` : 'NO configuration published line within 30s',
    committed: committed ? `outcome=${committed.outcome} resulting_revision=${committed.resulting_revision} error_code=${committed.error_code || ''}` : 'NO configuration action committed line',
    security_committed: securityCommitted ? `source=${securityCommitted.source} resulting_revision=${securityCommitted.resulting_revision} sandboxes=${securityCommitted.sandboxes}` : 'NO security settings committed line',
    ui_rows: savedUi,
    stored_sandboxes: storedSummary(),
  }, {
    'the exact roster agent id is an option': agentOptions.includes(AGENT),
    'the form held the exact agent id, container mode and image': chosen.agent === AGENT && chosen.mode === 'container' && chosen.image === IMAGE,
    'Save sandbox override reports it saved and read back': /saved/i.test(saveText) && /read back/i.test(saveText) && !/not saved|nothing was saved|applied, but|could not/i.test(saveText),
    'no problem alert is shown': !problemTexts.some((t) => /not saved|could not|Choose|roster|needs the image|whitespace|dash/i.test(t)),
    'the configuration was published': Boolean(published),
    'the commit receipt, when logged, says applied': !committed || committed.outcome === 'applied',
    'settings.json config.Security.sandboxes holds the exact row': hasStoredRow(),
    'Admin lists the saved row': hasUiRow(savedUi),
  });
  await ctx.shot('sandbox-override-save');

  // Leave Admin for Chat and come back: the saved row must still be stored and listed.
  await page.getByRole('tab', { name: 'Chat', exact: true }).click();
  await openTools();
  const backUi = await uiRows();
  const backStored = hasStoredRow();
  const backUiHas = hasUiRow(backUi);
  stage('after-navigate-away-back', {
    ui_rows: backUi,
    stored_sandboxes: storedSummary(),
    stored_has_row: backStored,
    ui_has_row: backUiHas,
  }, {
    'settings.json still holds the exact sandbox row after leaving Admin': backStored,
    'Admin lists the saved sandbox row again': backUiHas,
  });
  await ctx.shot('after-navigate-away-back');

  // Reload the same app profile (same data root and project) and require the saved row still there.
  await ctx.restartApp(undefined, { cwd: project });
  ({ page } = ctx); // reacquire the page reloaded by the restart
  await openTools();
  const restartUi = await uiRows();
  stage('after-restart', { ui_rows: restartUi, stored_sandboxes: storedSummary() }, {
    'settings.json still holds the exact sandbox row after restart': hasStoredRow(),
    'Admin lists the sandbox row after restart': hasUiRow(restartUi),
  });
  await ctx.shot('after-restart');

  // Full access in Chat: the real agents tool approval card (getter, Deny os, Allow os, Allow
  // restore container) must leave the Admin-saved container row in place for the proof below.
  await page.getByRole('tab', { name: 'Chat', exact: true }).click();
  await page.getByRole('button', { name: /^Permission tier:/ }).waitFor({ timeout: 30000 });
  await choose(page, /^Full/);
  await page.getByRole('button', { name: /^Permission tier: Full/ }).waitFor({ timeout: 30000 });
  await sandboxApproval(ctx);
  ({ page } = ctx);
  await page.getByRole('button', { name: /^Permission tier: Full/ }).waitFor({ timeout: 30000 });

  // Full access: the agent's exec runs inside alpine with the host project at /workspace.
  const proofPath = path.join(project, 'proof.txt');
  fs.rmSync(proofPath, { force: true });
  const command = [
    'd=$(test -f /.dockerenv && echo yes || echo no)',
    'a=$(cat /etc/alpine-release 2>/dev/null || echo missing)',
    'w=$(test -d /workspace && echo yes || echo no)',
    "printf 'DOCKERENV=%s\\nALPINE=%s\\nWORKSPACE=%s\\n' \"$d\" \"$a\" \"$w\"",
    `printf '${PROOF_MARKER} dockerenv=%s alpine=%s workspace=%s\\n' "$d" "$a" "$w" > /workspace/proof.txt`,
  ].join('; ');
  const proofBefore = answers().length;
  const proofDoneBefore = await page.getByText('calls-done', { exact: true }).count();
  const tProof = ctx.log.mark();
  await sendPrompt(ctx, calls({ name: 'exec', args: { command } }));
  const gotProof = await untilTrue(() => answers().length >= proofBefore + 1, 60000, 'the Full exec tool result reached the model').then(() => true, () => false);
  await untilTrue(async () => (await page.getByText('calls-done', { exact: true }).count()) > proofDoneBefore, 30000, 'the proof turn ended').catch(() => {});
  const proofAnswer = answers().slice(proofBefore)[0] || '';
  const proofText = fs.existsSync(proofPath) ? fs.readFileSync(proofPath, 'utf8') : null;
  const launch = ctx.log.after(tProof).find((r) => r.msg === 'sandbox.container.launch') || null;
  const terminalSuccess = proofAnswer.includes('"status":"terminal"') && proofAnswer.includes('"exit_code":0') && proofAnswer.includes('"outcome":"succeeded"');
  stage('full-container-exec', {
    tool_result: proofAnswer,
    tool_result_chars: `${proofAnswer.length} (the mock keeps at most 600)`,
    checks: `DOCKERENV=yes:${proofAnswer.includes('DOCKERENV=yes')} ALPINE=3.21:${/ALPINE=3\.21/.test(proofAnswer)} WORKSPACE=yes:${proofAnswer.includes('WORKSPACE=yes')} terminal_success:${terminalSuccess}`,
    container_launch: launch ? `runtime=${launch.runtime} image=${launch.image} agent=${launch.agent} network=${launch.network} workdir=${launch.workdir} container=${launch.container}` : 'NO sandbox.container.launch line',
    host_proof: proofText === null ? 'proof.txt absent on host' : proofText.trim(),
  }, {
    'the exec result reached the model': gotProof,
    'exec reported terminal success with exit code 0': terminalSuccess,
    'inside the container /.dockerenv exists': proofAnswer.includes('DOCKERENV=yes'),
    'inside the container /etc/alpine-release is alpine 3.21': /ALPINE=3\.21/.test(proofAnswer),
    'inside the container /workspace is mounted': proofAnswer.includes('WORKSPACE=yes'),
    'the host project has the proof the container wrote': proofText !== null && proofText.includes(PROOF_MARKER)
      && proofText.includes('dockerenv=yes') && /alpine=3\.21\./.test(proofText) && proofText.includes('workspace=yes'),
    'the host log records the alpine container launch for the agent': launch?.image === IMAGE && launch?.agent === AGENT && launch?.workdir === '/workspace',
  });
  await ctx.shot('full-container-proof');

  // Project access: the host refuses the container command; no container or host command runs.
  await choose(page, /^Project/);
  await page.getByRole('button', { name: /^Permission tier: Project/ }).waitFor({ timeout: 30000 });
  const refusalPath = path.join(project, 'project-refusal.txt');
  const refusalBefore = answers().length;
  const refusalDoneBefore = await page.getByText('calls-done', { exact: true }).count();
  const tRefuse = ctx.log.mark();
  await sendPrompt(ctx, calls({ name: 'exec', args: { command: `printf '%s\\n' ${REFUSAL_MARKER} > /workspace/project-refusal.txt` } }));
  const gotRefusal = await untilTrue(() => answers().length >= refusalBefore + 1, 60000, 'the Project exec tool result reached the model').then(() => true, () => false);
  await untilTrue(async () => (await page.getByText('calls-done', { exact: true }).count()) > refusalDoneBefore, 30000, 'the refusal turn ended').catch(() => {});
  const refusalAnswer = answers().slice(refusalBefore)[0] || '';
  const refused = ctx.log.after(tRefuse).find((r) => r.msg === 'sandbox Project command refused') || null;
  const launchedInProject = ctx.log.after(tRefuse).find((r) => r.msg === 'sandbox.container.launch') || null;
  const markerOnDisk = fs.existsSync(refusalPath);
  const markerFiles = [];
  const walk = (dir) => {
    for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
      if (e.name === '.git') continue;
      const p = path.join(dir, e.name);
      if (e.isDirectory()) walk(p);
      else { try { if (fs.readFileSync(p, 'utf8').includes(REFUSAL_MARKER)) markerFiles.push(p); } catch { /* binary or unreadable */ } }
    }
  };
  walk(project);
  const proofStill = fs.existsSync(proofPath) ? fs.readFileSync(proofPath, 'utf8') : null;
  stage('project-refusal', {
    tool_result: refusalAnswer,
    refusal_receipt: refused ? `agent=${refused.agent} cause_type=${refused.cause_type} code=${refused.code} effect=${refused.effect} cause=${refused.cause}` : 'NO sandbox Project command refused line',
    container_launch_during_project: launchedInProject ? `image=${launchedInProject.image}` : 'none',
    marker_file_on_host: markerOnDisk,
    marker_found_in_project_files: markerFiles,
    marker_in_tool_result: refusalAnswer.includes(REFUSAL_MARKER),
  }, {
    'the Project command result reached the model': gotRefusal,
    'the host refused the container agent command in Project mode': refused?.cause_type === 'container_boundary_unavailable' && refused?.agent === AGENT && refused?.effect === 'none',
    'the tool result explains the refusal and is not a terminal success': refusalAnswer.includes('ERR-TOOL-PROJECT-READ-BOUNDARY-UNAVAILABLE')
      && refusalAnswer.includes('command was not run') && !refusalAnswer.includes('"status":"terminal"'),
    'no container was launched in Project mode': !launchedInProject,
    'the distinct marker is absent from the host project and the tool result': !markerOnDisk && markerFiles.length === 0 && !refusalAnswer.includes(REFUSAL_MARKER),
    'the earlier proof is untouched': proofStill === proofText,
  });
  await ctx.shot('project-refusal');
}
