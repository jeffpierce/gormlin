// dag-evidence: a finished DAG run's Jobs view lists the output of the command its worker ran (gormlin_bugs:274).
// The worker's exec job is stamped with its run at admission, the run's evidence export copies its output, and the
// run's ARTIFACTS list shows it under LOGS & TRANSCRIPTS as job-output-<job>-<attempt>.json with its exit code.
// The host log must say the same: 'run output evidence exported' for this run, after the run ended.
import { sleep, mono } from './lib.mjs';
import { alive, untilTrue, sendPrompt, recordLine, report } from './scenarios.mjs';

const SECS = 3; // the worker runs `sleep 3`; the run is titled 'witness run 3'

export async function dagEvidence(ctx) {
  const { page } = ctx;
  const t0 = ctx.log.mark();
  await sendPrompt(ctx, `witness dagevidence WITNESS_DAG ${SECS}`);
  await untilTrue(() => alive(SECS) > 0, 60000, `worker sleep ${SECS} started`);
  await untilTrue(() => alive(SECS) === 0, 30000, `worker sleep ${SECS} ended`);
  const exported = await recordLine(ctx, t0, /^run output evidence exported$/, 60000);
  await page.getByRole('tab', { name: 'Jobs' }).first().click();
  await page.locator('button:visible', { hasText: `witness run ${SECS}` }).first().click();
  const evidence = page.getByRole('region', { name: 'LOGS & TRANSCRIPTS' });
  const row = evidence.getByRole('listitem').filter({ hasText: /job-output-/ }).first();
  const shown = await row.waitFor({ state: 'visible', timeout: 30000 }).then(() => true).catch(() => false);
  const rowText = shown ? (await row.innerText()).replace(/\s+/g, ' ').trim() : '';
  const shownAt = mono();
  await ctx.shot('dagevidence-jobs-artifacts');
  await sleep(300);
  const stamped = ctx.log.after(t0).filter((r) => r.msg === 'command job stamped with its DAG run');
  const unknownTask = ctx.log.after(t0).filter((r) => r.msg === 'command job DAG task not known');
  report(ctx, 'dag-evidence', t0, {
    output_exported_line: exported ? `run_id=${exported.run_id} resource_id=${exported.resource_id} bytes=${exported.bytes}` : 'NO run output evidence exported line within 60 s',
    jobs_view_row: shown ? rowText : 'NO job-output row under LOGS & TRANSCRIPTS within 30 s',
    prompt_to_row_ms: Math.round(shownAt - t0.mono),
    stamp_debug_lines: `${stamped.length} (shown only with jobs in --debug)`,
    task_not_known_warns: unknownTask.length,
  });
  if (!exported || !shown) throw new Error('dag-evidence: the finished run does not list its command output; see lines above');
}
