// An agent set in Admin > Tools & Sandbox to run commands in a container really runs them in Docker:
// Alpine's /etc/alpine-release and Docker's /.dockerenv are there, /workspace is the chat's git
// project, and proof.txt the container writes appears on the host. A sandbox row added without Save
// is gone after leaving Admin; repeated and Saved it survives an app restart. Under Project access
// the host refuses the command (no host fallback) and the distinct marker is absent.
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { admin } from './local-model.mjs';
import { choose } from './send-after-access.mjs';
import { requireAll, sendPrompt, untilLine, untilTrue } from './scenarios.mjs';

const AGENT = 'agent:prime:main';
const IMAGE = 'alpine:3.21';
const PROOF_MARKER = 'AGENT_CONTAINER_PROOF';
const REFUSAL_MARKER = 'PROJECT_REFUSAL_MARKER_AGENT_CONTAINER';
const calls = (...list) => `WITNESS_CALLS ${JSON.stringify(list)}`;

export async function agentContainer(ctx) {
  const { page } = ctx;
  const project = path.join(path.dirname(ctx.mockLog), 'container-project');
  fs.rmSync(project, { recursive: true, force: true });
  execFileSync('git', ['init', '-q', project]); // a git project outside the data root, like work-folder
  await ctx.restartApp(undefined, { cwd: project });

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

  // Container runtime: what Admin first read, then its own Refresh, which must find Docker.
  const runtimeCard = page.locator('.adminRuntime__card')
    .filter({ has: page.getByRole('heading', { name: 'Container runtime', exact: true }) });
  await runtimeCard.waitFor({ timeout: 30000 });
  const runtimeText = async () => (await runtimeCard.innerText()).replace(/\s+/g, ' ').trim();
  await untilTrue(async () => /Detected |No container runtime:/.test(await runtimeText()), 15000, 'the runtime card left its loading line').catch(() => {});
  const initialRuntime = await runtimeText();
  const bootReceipt = ctx.log.all().filter((r) => r.msg === 'sandbox.container.detected' || r.msg === 'sandbox.container.unavailable').pop() || null;
  const receiptWords = (r) => (r ? [r.msg, r.runtime && `runtime=${r.runtime}`, r.version && `version=${r.version}`,
    r.path && `path=${r.path}`, r.available !== undefined && `available=${r.available}`, r.cause && `cause=${r.cause}`].filter(Boolean).join(' ') : 'none');
  stage('runtime-initial', { card: initialRuntime, boot_receipt: receiptWords(bootReceipt) },
    { 'the runtime card reported a status': /Detected |No container runtime:/.test(initialRuntime) });
  await ctx.shot('runtime-initial');

  const tRefresh = ctx.log.mark();
  await runtimeCard.getByRole('button', { name: 'Refresh', exact: true }).click();
  const refreshReceipt = await untilLine(ctx, tRefresh,
    (r) => r.msg === 'sandbox.container.detected' || r.msg === 'sandbox.container.unavailable', 30000);
  const adminRefresh = ctx.log.after(tRefresh).find((r) => r.msg === 'container runtime refresh requested from Admin') || null;
  await runtimeCard.getByText('Detection re-run.').waitFor({ timeout: 10000 }).catch(() => {});
  const refreshedRuntime = await runtimeText();
  stage('runtime-refresh', {
    card: refreshedRuntime,
    detection_receipt: receiptWords(refreshReceipt),
    admin_refresh_line: adminRefresh ? `available=${adminRefresh.available} runtime=${adminRefresh.runtime || ''} cause=${adminRefresh.cause || ''}` : 'none',
  }, {
    'Refresh detected Docker': refreshReceipt?.msg === 'sandbox.container.detected' && refreshReceipt.runtime === 'docker',
    'the runtime card shows Docker after Refresh': /Detected\s+docker/.test(refreshedRuntime),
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

  const sandboxCard = page.locator('.adminRuntime__card')
    .filter({ has: page.getByRole('heading', { name: 'Agent sandboxes', exact: true }) });
  const boxForm = sandboxCard.getByRole('group', { name: 'Add a sandbox row' });
  const uiRows = async () => {
    const list = sandboxCard.locator('ul.adminRuntime__list li');
    const rows = [];
    for (let i = 0; i < await list.count(); i++) rows.push((await list.nth(i).innerText()).replace(/\s+/g, ' ').trim());
    return rows;
  };
  const hasUiRow = (rows) => rows.some((t) => t.includes(AGENT) && t.includes('Container') && t.includes(IMAGE));
  const addBox = async () => {
    await boxForm.getByLabel('Agent', { exact: true }).fill(AGENT);
    // The Mode label's text includes its option names, so it has no exact 'Mode' name; the form's only select is the mode.
    await boxForm.locator('select').selectOption('container');
    await boxForm.getByLabel('Image', { exact: true }).fill(IMAGE);
    await boxForm.getByRole('button', { name: 'Add sandbox row', exact: true }).click();
    await untilTrue(async () => hasUiRow(await uiRows()), 10000, 'the draft sandbox row is listed');
  };

  // Add the row without Save, then leave Admin and come back to see what was stored or kept on screen.
  await addBox();
  const draftUi = await uiRows();
  stage('add-without-save', {
    ui_rows: draftUi,
    stored_sandboxes: storedSummary(),
    stored_has_row: hasStoredRow(),
  }, { 'Add sandbox row shows the row in the draft list': hasUiRow(draftUi) });
  await ctx.shot('add-without-save');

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
  });

  if (!(backStored && backUiHas)) {
    if (!backUiHas) await addBox();
    const tSave = ctx.log.mark();
    await page.getByRole('button', { name: 'Save security settings', exact: true }).click();
    const statusLoc = page.getByText(/Security settings (saved and )?applied/).first();
    const statusShown = await statusLoc.waitFor({ timeout: 30000 }).then(() => true, () => false);
    const saveText = statusShown ? (await statusLoc.innerText()).trim() : 'NO saved/applied status within 30s';
    const published = await untilLine(ctx, tSave, (r) => r.msg === 'configuration published', 30000);
    const committed = await untilLine(ctx, tSave, (r) => r.msg === 'configuration action committed', 5000);
    const savedUi = await uiRows();
    stage('explicit-save', {
      save_status: saveText,
      published: published ? `${published.previous_revision}->${published.revision} source=${published.source}` : 'NO configuration published line within 30s',
      committed: committed ? `outcome=${committed.outcome} resulting_revision=${committed.resulting_revision} error_code=${committed.error_code || ''}` : 'NO configuration action committed line',
      ui_rows: savedUi,
      stored_sandboxes: storedSummary(),
    }, {
      'Save security settings reports the save': /Security settings (saved and )?applied/.test(saveText),
      'the configuration was published': Boolean(published),
      'the commit receipt says applied': committed?.outcome === 'applied',
      'settings.json config.Security.sandboxes holds the exact row': hasStoredRow(),
      'Admin lists the saved row': hasUiRow(savedUi),
    });
    await ctx.shot('explicit-save');
  } else {
    console.log('agent-container: Add without Save survived leaving Admin and returning; no explicit Save needed');
  }

  const settledUi = await uiRows();
  stage('saved-row', { ui_rows: settledUi, stored_sandboxes: storedSummary() }, {
    'settings.json config.Security.sandboxes holds the exact row': hasStoredRow(),
    'Admin lists the saved row': hasUiRow(settledUi),
  });

  // Reload the same app profile (same data root and project) and require the saved row still there.
  await ctx.restartApp(undefined, { cwd: project });
  await openTools();
  const restartUi = await uiRows();
  stage('after-restart', { ui_rows: restartUi, stored_sandboxes: storedSummary() }, {
    'settings.json still holds the exact sandbox row after restart': hasStoredRow(),
    'Admin lists the sandbox row after restart': hasUiRow(restartUi),
  });
  await ctx.shot('after-restart');

  // Full access: the agent's exec runs inside alpine with the host project at /workspace.
  await page.getByRole('tab', { name: 'Chat', exact: true }).click();
  await page.getByRole('button', { name: /^Permission tier:/ }).waitFor({ timeout: 30000 });
  await choose(page, /^Full/);
  await page.getByRole('button', { name: /^Permission tier: Full/ }).waitFor({ timeout: 30000 });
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
