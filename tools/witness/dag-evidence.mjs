// dag-evidence: a finished DAG run's Jobs view lists the output of the command its worker ran (gormlin_bugs:274).
// The worker's exec job is stamped with its run at admission, the run's evidence export copies its output, and the
// run's ARTIFACTS list shows it under LOGS & TRANSCRIPTS as job-output-<job>-<attempt>.json with its exit code.
// The host log must say the same: 'run output evidence exported' for this run, after the run ended.
import { sleep, mono } from './lib.mjs';
import { alive, untilTrue, sendPrompt, untilLine, report } from './scenarios.mjs';

const SECS = 3; // the worker runs `sleep 3`; the run is titled 'witness run 3'

export async function dagEvidence(ctx) {
  const { page } = ctx;
  const t0 = ctx.log.mark();
  await sendPrompt(ctx, `witness dagevidence WITNESS_DAG ${SECS}`);
  await untilTrue(() => alive(SECS) > 0, 60000, `worker sleep ${SECS} started`);
  await untilTrue(() => alive(SECS) === 0, 30000, `worker sleep ${SECS} ended`);
  // This run's worker command: the stamp names its job and run (DEBUG, with jobs in --debug); without it, the first
  // export after the prompt. Earlier scenarios' cancelled runs export their own output too, so match the run.
  const stamp = await untilLine(ctx, t0, (r) => r.msg === 'command job stamped with its DAG run', 5000);
  const exported = await untilLine(ctx, t0, (r) => r.msg === 'run output evidence exported' && (!stamp || (r.run_id === stamp.run_id && r.resource_id === stamp.job_id)), 60000);
  await page.getByRole('tab', { name: 'Jobs' }).first().click();
  await page.locator('button:visible', { hasText: `witness run ${SECS}` }).first().click();
  const evidence = page.getByRole('region', { name: 'LOGS & TRANSCRIPTS' });
  const name = exported ? `job-output-${String(exported.resource_id).slice(0, 8)}-${String(exported.attempt_id).slice(0, 8)}.json` : 'job-output-';
  const row = evidence.getByRole('listitem').filter({ hasText: name }).first();
  const shown = await row.waitFor({ state: 'visible', timeout: 30000 }).then(() => true).catch(() => false);
  const rowText = shown ? (await row.innerText()).replace(/\s+/g, ' ').trim() : '';
  const shownAt = mono();
  await ctx.shot('dagevidence-jobs-artifacts');
  await sleep(300);
  const unknownTask = ctx.log.after(t0).filter((r) => r.msg === 'command job DAG task not known');
  report(ctx, 'dag-evidence', t0, {
    stamp_line: stamp ? `job_id=${stamp.job_id} run_id=${stamp.run_id} task_id=${stamp.task_id} attempt_id=${stamp.attempt_id}` : 'none (shown only with jobs in --debug)',
    output_exported_line: exported ? `run_id=${exported.run_id} resource_id=${exported.resource_id} attempt_id=${exported.attempt_id} bytes=${exported.bytes}` : 'NO run output evidence exported line for this run within 60 s',
    jobs_view_row: shown ? rowText : `NO ${name} row under LOGS & TRANSCRIPTS within 30 s`,
    prompt_to_row_ms: Math.round(shownAt - t0.mono),
    task_not_known_warns: unknownTask.length,
    exported_again_warns: ctx.log.after(t0).filter((r) => r.msg === 'run evidence exported again').map((r) => `${r.run_id}:${r.cause}`).join(',') || 'none',
  });
  if (!exported || !shown) throw new Error('dag-evidence: the finished run does not list its command output; see lines above');
}
