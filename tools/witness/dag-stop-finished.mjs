// dag-stop-finished: two probes in one run for gormlin_bugs:804. One run, two tasks: the first starts
// `sleep 804` in the background and then finishes with task_complete; the second depends on it and holds a
// foreground `sleep 805`. The Board row's Stop is pressed only once both exact processes are alive, so the
// run is stopped while a completed task still owns a running command.
//
// First probe (#282, CI 52146321446): run_stop.go skips terminal attempts and cancel_delivery.go sweeps
// commands only on a child stop, so the finished task's command survived Stop on Linux and Mac while the
// active task's command died. That command was still running, so nothing terminal was recorded for it and the
// wake half had no evidence. This second probe keeps that setup and those exact command numbers and adds the
// missing step: after the Stop is saved and the active command is gone, the scenario ends the leftover itself
// with the runner's own exact `pkill -fx "sleep 804"` (reap). That simulates the command ending externally on
// the isolated runner; it is NOT a claim that Stop killed it, and the report labels the two events apart.
//
// The wake half is evidence, not a timer. Once the leftover has ended, its job result must be recorded for its
// own job id as wake_enrolled -- the publication is saved in the chat's inbox (a queued-only row reads
// pending, so the two are told apart) -- and the chat requests carrying its "Message from job <id>" text are
// counted. The count is anchored by a control: after the Stop the person's chat starts a background command of
// its own, and the harness waits until THAT result's text reaches the model, so a count for the leftover means
// more than a short wait. The assertion "no turn carried the leftover result" is kept and is EXPECTED RED on
// this build: the defect is that a stopped run's finished task keeps a command whose ending can start a paid
// turn in that worker's chat. A gate that refuses the wake without a record of the refusal would need a new
// product diagnostic; that belongs with the production fix, not here. No product change is made or claimed.
import fs from 'node:fs';
import { logClockMs } from './lib.mjs';
import { alive, reap, untilTrue, sendPrompt, untilLine, recordLine, report } from './scenarios.mjs';

const LEFTOVER = 804; // the finished task's background command (the bug's own number)
const RUNNING = 805; // the task that depends on it, still running when Stop is pressed
const TITLE = 'witness leftover';
const agent = process.env.WITNESS_AGENT || 'agent:prime:main';

const mockRows = (ctx) => fs.readFileSync(ctx.mockLog, 'utf8').split('\n').filter(Boolean)
  .map((l) => { try { return JSON.parse(l); } catch { return null; } }).filter(Boolean);
// The chat requests a job result's own text reached the model in: the inbox label names the job id.
const wakeTurns = (rows, jobId) => rows.filter((r) => r.kind === 'chat' && typeof r.prompt === 'string' && r.prompt.includes(`Message from job ${jobId}`));
// The job id of the worker's background command, from the host's own admission line; when that log line is
// missing, from the receipt the worker was sent as its exec tool result ({job_id, job_attempt_id, job_state}).
function leftoverJob(ctx, admission, upto) {
  if (admission?.job_id) return { id: admission.job_id, state: admission.job_state, source: 'background command admission returned' };
  for (const r of mockRows(ctx).slice(0, upto).filter((x) => x.kind === 'tool-result').reverse()) {
    // The mock keeps only the first 600 bytes of a tool result, so read the fields instead of parsing the JSON.
    const id = /"job_id"\s*:\s*"([^"]+)"/.exec(String(r.content))?.[1];
    if (id) return { id, state: /"job_state"\s*:\s*"([^"]+)"/.exec(String(r.content))?.[1], source: 'the exec receipt the worker was sent' };
  }
  return null;
}

export async function dagStopFinished(ctx) {
  const { page } = ctx;
  // A guard process would be someone else's: count it and stop here rather than kill it later.
  const guard = { leftover: alive(LEFTOVER), running: alive(RUNNING) };
  if (guard.leftover || guard.running) throw new Error(`dag-stop-finished: sleep ${LEFTOVER}=${guard.leftover} sleep ${RUNNING}=${guard.running} already running before this scenario; not touching them`);

  // The first task's brief: the WITNESS_CALLS script on ONE line with nothing after it, so the mock's
  // /WITNESS_CALLS (\[.*\])$/m matches the worker's own brief: exec `sleep 804` in the background, then finish
  // the task. No WITNESS_EXEC marker here: the script branch wins, but if it ever missed, a marker would make the
  // worker run the same `sleep 804` in the foreground and the count would prove the wrong thing.
  const script = JSON.stringify([
    { name: 'exec', args: { command: `sleep ${LEFTOVER}`, background: true } },
    { name: 'task_complete', args: { report: 'leftover finished' } },
  ]);
  try {
    const t0 = ctx.log.mark();
    await sendPrompt(ctx, `witness leftover WITNESS_CALLS ${JSON.stringify([{ name: 'dag', args: { action: 'spec_submit', title: TITLE, tasks: [
      { key: 'leftover', title: 'witness leftover task', standing_agent_id: agent, instructions: `witness leftover task\nWITNESS_CALLS ${script}\n`, depends_on: [] },
      { key: 'after', title: 'witness after task', standing_agent_id: agent, instructions: `witness task WITNESS_EXEC ${RUNNING}`, depends_on: ['leftover'] },
    ] } }])}`);
    await untilTrue(() => alive(LEFTOVER) > 0, 60000, `the finished task's background sleep ${LEFTOVER} started`);
    const admission = await untilLine(ctx, t0, (r) => r.msg === 'background command admission returned', 5000);
    // The dependent task is admitted only after the first task's task_complete, so its sleep is the proof the
    // first task is finished while its command still runs.
    await untilTrue(() => alive(RUNNING) > 0, 60000, `the dependent worker's foreground sleep ${RUNNING} started`);

    await page.getByRole('button', { name: 'Board' }).first().click();
    const stop = page.getByRole('button', { name: `Stop ${TITLE}`, exact: true });
    await stop.waitFor({ state: 'visible', timeout: 15000 });
    await ctx.shot('dagstopfinished-board-running');
    const counts = { leftover: alive(LEFTOVER), running: alive(RUNNING) };
    if (!counts.leftover || !counts.running) throw new Error(`dag-stop-finished: before Stop sleep ${LEFTOVER}=${counts.leftover} sleep ${RUNNING}=${counts.running}; the scenario needs both commands alive`);
    const rowsAtStop = mockRows(ctx).length; // the wake counts below only cover what happens after the press
    const job = leftoverJob(ctx, admission, rowsAtStop);
    const jobId = job?.id || '';

    // EVENT 1 -- the Board Stop. Its two effects are the saved fence and the active task's command ending. The
    // finished task's command is expected to survive them; that survival is the defect under witness here, so
    // losing it is a broken probe and stops the scenario instead of being reported as a result.
    const t1 = ctx.log.mark();
    await stop.click();
    const stopRecord = await recordLine(ctx, t1, /^DAG run Stop admitted$/, 8000);
    const bridge = await recordLine(ctx, t1, /^DAG control served$/, 1000);
    const activeGone = await untilTrue(() => alive(RUNNING) === 0, 25000,
      `the active task's sleep ${RUNNING} gone after Stop`).catch(() => null);
    const afterStop = { leftover: alive(LEFTOVER), running: alive(RUNNING) };
    await ctx.shot('dagstopfinished-after-stop');
    if (!afterStop.leftover) {
      throw new Error(`dag-stop-finished: after Stop sleep ${LEFTOVER}=${afterStop.leftover} sleep ${RUNNING}=${afterStop.running}; this probe needs the finished task's command still alive, or the wake half cannot be observed`);
    }

    // The gate before EVENT 2: the external end is simulated only after Stop is saved as a NEW fence (run_stop.go:25
    // initializes disposition stop_requested; already_stopping/already_terminal/none are not it) AND the active
    // task's command is gone. Otherwise the wake half would run on a run that was never stopped, and prove nothing.
    if (stopRecord?.disposition !== 'stop_requested' || afterStop.running !== 0) {
      throw new Error(`dag-stop-finished: before the external end the Stop must be saved with disposition stop_requested and sleep ${RUNNING} gone; got disposition=${stopRecord ? JSON.stringify(stopRecord.disposition) : 'no DAG run Stop admitted record'} sleep ${RUNNING}=${afterStop.running}; not ending sleep ${LEFTOVER}`);
    }

    // EVENT 2 -- the leftover command ends, ended by the runner the way CI ends a command: the same exact
    // `pkill -fx "sleep 804"` this harness already uses (reap). Stop did not kill it; that was recorded above.
    const t2 = ctx.log.mark();
    reap(LEFTOVER);
    const leftoverGone = await untilTrue(() => alive(LEFTOVER) === 0, 10000,
      `sleep ${LEFTOVER} gone after the external end`).catch(() => null);
    // No result can be published for a command that never ended; say that instead of waiting for one.
    const delivery = leftoverGone && jobId
      ? await untilLine(ctx, t2, (r) => r.msg === 'job result delivery recorded' && String(r.job_id) === String(jobId), 20000)
      : null;
    await ctx.shot('dagstopfinished-after-external-end');

    // The control: the person's chat runs a background command of its own; its result must start a turn whose
    // request carries the job-result text, or a zero count of leftover turns would prove nothing about the app.
    const t3 = ctx.log.mark();
    await sendPrompt(ctx, `witness leftover control WITNESS_CALLS ${JSON.stringify([{ name: 'exec', args: { command: 'sleep 2', background: true } }])}`);
    const controlJob = await untilLine(ctx, t3, (r) => r.msg === 'background command admission returned', 20000);
    const controlDelivery = controlJob ? await untilLine(ctx, t3, (r) => r.msg === 'job result delivery recorded' && String(r.job_id) === String(controlJob.job_id), 20000) : null;
    const controlTurn = controlJob
      ? await untilTrue(() => wakeTurns(mockRows(ctx).slice(rowsAtStop), controlJob.job_id).length > 0, 20000, 'the control job result started a turn in the person\'s chat').catch(() => null)
      : null;
    // Counted only now, after the control's own wake turn has started: the leftover's result was published
    // before the control command was even started, so it had at least as long to reach a model.
    const leftoverTurns = jobId ? wakeTurns(mockRows(ctx).slice(rowsAtStop), jobId) : [];

    report(ctx, 'dag-stop-finished', t1, {
      event1_stop_before: `sleep ${LEFTOVER}=${counts.leftover} sleep ${RUNNING}=${counts.running} alive before the press`,
      event1_stop_saved: stopRecord
        ? `run_id=${stopRecord.run_id} command_id=${stopRecord.command_id} disposition=${stopRecord.disposition} tasks_cancelled=${stopRecord.tasks_cancelled} run_state=${stopRecord.run_state} log_clock=${logClockMs(t1, stopRecord)}ms`
        : 'NO "DAG run Stop admitted" record within 8 s',
      event1_press_served: bridge ? 'DAG control served (the press reached the host)' : 'no DAG control served line within 1 s',
      event1_commands_after_stop: `sleep ${LEFTOVER}=${afterStop.leftover} sleep ${RUNNING}=${afterStop.running}; the active command went in ${activeGone ? `${Math.round(activeGone - t1.mono)} ms` : 'NO bounded wait (25 s)'}`,
      event2_external_end: `reap(pkill -fx "sleep ${LEFTOVER}") ${Math.round(t2.mono - t1.mono)} ms (monotonic) after the Stop press: the runner ends it, Stop did not`,
      event2_command_gone: leftoverGone ? `sleep ${LEFTOVER}=0 ${Math.round(leftoverGone - t2.mono)} ms after the external end` : 'NO: still alive 10 s after the external end',
      event2_leftover_job: job ? `job_id=${jobId} state=${job.state} (from ${job.source})` : 'NO background command admission line and no exec receipt: the job id is unknown',
      event2_result: delivery
        ? `result_id=${delivery.result_id} state=${delivery.state} reason=${delivery.reason || ''} (wake_enrolled = published into the chat's inbox; pending would be only queued)`
        : leftoverGone ? 'NO delivery record for that job within 20 s of its command ending' : 'none: the command never ended, so it published no result',
      event2_wake_turns: jobId
        ? `${leftoverTurns.length} chat request(s) carried "Message from job ${jobId}"${leftoverTurns.length ? `: ${JSON.stringify(leftoverTurns[0].prompt).slice(0, 200)}` : ''}`
        : 'not counted: no job id',
      control_wake: controlJob
        ? `job_id=${controlJob.job_id} delivery=${controlDelivery ? controlDelivery.state : 'NO delivery record within 20 s'} turn=${controlTurn ? `a chat request carried its text ${Math.round(controlTurn - t3.mono)} ms after it was started` : 'NO turn within 20 s'}`
        : 'NO control background command admission within 20 s',
    }, {
      'the Stop was saved as a new fence (DAG run Stop admitted, disposition stop_requested)': stopRecord?.disposition === 'stop_requested',
      "the active task's command ended": afterStop.running === 0,
      'the leftover ended when the runner ended it': leftoverGone !== null,
      "the finished task's result was published (wake_enrolled)": delivery?.state === 'wake_enrolled',
      // Kept as the defect's own witness, and expected RED on this build: a stopped run's finished task can still
      // start a paid turn from its leftover command's result (gormlin_bugs:804).
      'no turn carried the leftover result (and the control wake did start one)': leftoverTurns.length === 0 && controlTurn !== null,
    });
  } finally {
    // Only this scenario's two exact commands: a failing run must not leave them behind, and no other
    // scenario's process (or an unrelated `sleep`) is touched.
    reap(LEFTOVER);
    reap(RUNNING);
  }
}
