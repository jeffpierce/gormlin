// quota805: a foreground command that fills its job's output quota is moved to
// the background, and the waiting call ends with a bounded result that says so
// (gormlin_bugs:805). Before the fix a command that kept printing held the turn
// for 1 h 40 min while its quota filled and nothing was said (job 4491ee82...
// wrote 25 GB, kept 1 GB, dropped 24.4 GB, and the task just showed running).
//
// The mock model (tools/witness/mock-model.mjs, WITNESS_QUOTA805) runs one
// foreground exec that writes 128 KiB in one line and then sleeps 85 s, with no
// background flag. The scratch commit lowers the per-job quota to 64 KiB
// (internal/seam/jobs_output.go), so the quota fills at once. This scenario
// reads the mock's own record of the exec result (kind 'quota805') because that
// is exactly what the model was told, then the durable job file and the host
// log for the move, the cancellation the mock sends with the jobs tool, and the
// single wake that carries the cancelled job's result back into the chat.
//
// It is red on purpose before the production fix: no result inside 20 s means
// the call was still waiting on the command, not that the move happened.
import fs from 'node:fs';
import path from 'node:path';
import { mono } from './lib.mjs';
import { alive, untilTrue, reap, sendPrompt, report } from './scenarios.mjs';

const FIXTURE = 85;             // sleep seconds only this scenario uses (no other witness sleeps 85 s)
const RESULT_WITHIN_MS = 20000; // the result must come from the move, not from the command ending 85 s later
const WAKE_WITHIN_MS = 30000;   // the mock's jobs cancel, the terminal job, its one wake, and the chat message
const HEX_ID = /^[0-9a-f]{32}$/;
const MAX_PREVIEW = 48 * 1024;  // a stream this long would be the 64 KiB quota (or the bulk) in the result
const MAX_ROW = 64 * 1024;

const commandDir = (ctx) => path.join(ctx.dataRoot, 'jobs', 'command');
const envelopes = (dir) => (fs.existsSync(dir) ? fs.readdirSync(dir).filter((f) => f.endsWith('.json') && !f.startsWith('.')) : []);
const readEnvelope = (file) => { try { return JSON.parse(fs.readFileSync(file, 'utf8')); } catch { return null; } };
const clamp = (v, n = 240) => (typeof v === 'string' && v.length > n ? `${v.slice(0, n)}...(${v.length} chars)` : v);

// The command job file that appeared after `before` (the command's own envelope, written before it launches).
function newEnvelope(ctx, before) {
  const dir = commandDir(ctx);
  const name = envelopes(dir).find((f) => !before.has(f));
  if (!name) return null;
  const file = path.join(dir, name);
  const env = readEnvelope(file);
  return env ? { file, env } : null;
}

// Mock rows appended since the send. The mock log is one JSON object per line (mock-model.mjs).
const mockSize = (ctx) => (fs.existsSync(ctx.mockLog) ? fs.statSync(ctx.mockLog).size : 0);
function mockRowsSince(ctx, offset) {
  if (!fs.existsSync(ctx.mockLog)) return [];
  const buf = fs.readFileSync(ctx.mockLog);
  const from = buf.length < offset ? 0 : offset; // a truncated/replaced log reads from the start rather than never
  return buf.subarray(from).toString('utf8').split('\n').filter(Boolean).flatMap((line) => {
    try { return [JSON.parse(line)]; } catch { return []; }
  });
}
const quotaRow = (rows) => rows.find((r) => r.kind === 'quota805') || null;

// Every numeric (or string length) value under a key that names stdout or stderr: the mock logs lengths,
// not bytes, so a number here is the size of the preview the model actually received for that stream.
function streamLengths(value, out = {}, depth = 0) {
  if (!value || typeof value !== 'object' || depth > 3) return out;
  for (const [key, v] of Object.entries(value)) {
    if (/^std(out|err)/i.test(key)) {
      if (typeof v === 'number') out[key] = v;
      else if (typeof v === 'string') out[key] = v.length;
    }
    if (v && typeof v === 'object') streamLengths(v, out, depth + 1);
  }
  return out;
}
function lengthsOf(result) {
  const all = streamLengths(result);
  const pick = (stream) => {
    const values = Object.entries(all).filter(([k]) => k.toLowerCase().startsWith(stream)).map(([, v]) => v);
    return values.length ? Math.max(...values) : null;
  };
  return { stdout: pick('stdout'), stderr: pick('stderr'), keys: Object.keys(all) };
}

export async function quota805(ctx) {
  const before = new Set(envelopes(commandDir(ctx)));
  const mockAt = mockSize(ctx);
  const t0 = ctx.log.mark();
  const sent = mono();
  let job = null, row = null, firstState = null, stateAtModel = null, waiterAtModel = null;
  const statesSeen = [];
  try {
    await sendPrompt(ctx, 'witness quota805 WITNESS_QUOTA805');
    // The job file is written before the command launches, so it names the job the model is about to be told about.
    await untilTrue(() => (job = newEnvelope(ctx, before)) !== null, 15000, `a new command job file under ${commandDir(ctx)}`)
      .catch(() => {});
    // Watch the job's own state up to the moment the model is told: 'running' there is the proof the call
    // stopped waiting for a command still in flight, not one that had already ended.
    await untilTrue(() => {
      if (job) {
        const env = readEnvelope(job.file);
        if (env) job.env = env;
        const state = job.env?.state ?? 'unreadable';
        if (!firstState) firstState = state;
        if (statesSeen.at(-1)?.state !== state) statesSeen.push({ state, at: Math.round(mono() - sent) });
        if (!row && (row = quotaRow(mockRowsSince(ctx, mockAt)))) {
          stateAtModel = state;
          waiterAtModel = job.env?.body?.waiter?.state ?? null;
        }
      } else if (!row) {
        row = quotaRow(mockRowsSince(ctx, mockAt));
      }
      return row !== null;
    }, Math.max(1000, sent + RESULT_WITHIN_MS - 1000 - mono()), 'the mock recorded the exec result (kind quota805)')
      .catch(() => {});
    const elapsed = Math.round(mono() - sent);
    const aliveAtResult = alive(FIXTURE); // sampled now, while the model's result is the fresh one
    const lossLine = ctx.log.after(t0).find((r) => r.msg === 'job output loss' && r.reason === 'job_quota') || null;

    if (!row) {
      // Red on purpose before the fix: the call kept waiting on the command, so no result reached the model.
      await ctx.shot('quota805-no-result').catch(() => {});
      report(ctx, 'quota805', t0, {
        waited_ms: elapsed,
        job_file: job ? path.basename(job.file) : 'none appeared',
        job_states: statesSeen.map((s) => `${s.state}@${s.at}ms`).join(' -> ') || 'none observed',
        command_alive: alive(FIXTURE),
        quota_loss_line: lossLine ? `reason=${lossLine.reason} retained_bytes=${lossLine.retained_bytes} reserved_bytes=${lossLine.reserved_bytes}` : 'no job_quota loss line',
        mock_rows_after_send: mockRowsSince(ctx, mockAt).map((r) => r.kind).join(' ') || 'none',
        notice: 'the model was never told the command moved to the background',
      }, { 'the model was told within 20 s that the command moved to the background': false });
      return; // report threw; the finally reaps the fixture
    }

    const r = row.result && typeof row.result === 'object' ? row.result : null;
    const jobId = typeof r?.job_id === 'string' ? r.job_id : '';
    const attemptId = typeof r?.job_attempt_id === 'string' ? r.job_attempt_id : '';
    const lengths = r ? lengthsOf(r) : { stdout: null, stderr: null, keys: [] };
    const raw = JSON.stringify(row);
    const notice = typeof r?.notice === 'string' ? r.notice : '';
    const reasons = Array.isArray(r?.output_loss_reasons) ? r.output_loss_reasons : [];
    const envelope = job ? (readEnvelope(job.file) || job.env) : null;
    const fileId = envelope?.id || '';
    const fileAttempt = envelope?.body?.record?.job_attempt_id || '';
    const transferred = ctx.log.after(t0).find((x) => x.msg === 'foreground waiter transferred' && x.job_id === jobId) || null;
    // A diag unit's own fields ride under `fields` (internal/diag/unit_emit.go unitAttrs).
    const settle = ctx.log.after(t0).find((x) => x.msg === 'unit.end' && x.fields?.job_id === jobId && x.fields?.job_state === 'terminal') || null;
    const noticeOk = notice.includes('moved to the background') && notice.includes(jobId) &&
      /\b[1-9]\d* bytes\b/.test(notice) && notice.includes('were dropped') && notice.includes('cannot be read') &&
      !/full output|only the output so far/i.test(notice);
    const route = r?.output_read_action ?? '';
    const problems = [];
    if (r?.output_state !== 'lost' || !route.includes(`job_id="${jobId}"`) ||
        !route.includes(`job_attempt_id="${attemptId}"`) || !/cursor=0,/.test(route)) problems.push(`missing loss or cursor-zero route: ${route}`);
    if (lengths.stdout !== 0 || lengths.stderr !== 0) problems.push('expected two empty streams');
    if (row.error) problems.push(`the mock logged an explicit error instead of a result: ${clamp(String(row.error))}`);
    if (!r) problems.push('the mock logged no parsed result object');
    if (!HEX_ID.test(jobId)) problems.push(`job_id is not a real 32-hex job id: ${clamp(jobId)}`);
    if (!HEX_ID.test(attemptId)) problems.push(`job_attempt_id is not a real 32-hex attempt id: ${clamp(attemptId)}`);
    if (jobId && fileId !== jobId) problems.push(`the result's job_id ${jobId} is not the job file's ${fileId || 'missing file'}`);
    if (attemptId && fileAttempt && fileAttempt !== attemptId) problems.push(`the result's job_attempt_id ${attemptId} is not the job file's ${fileAttempt}`);
    // The mock cancels immediately. Settlement changes the state to terminal but keeps both transfer ids.
    const durable = envelope?.body?.waiter;
    if (!['transferred', 'terminal'].includes(durable?.state) || !HEX_ID.test(durable?.transfer_receipt_id) ||
        !transferred || durable.transfer_command_id !== transferred.command_id) problems.push('no matching durable transfer receipt and command');
    if (r?.waiter_state !== 'transferred') problems.push(`the result's waiter_state is ${clamp(String(r?.waiter_state))} (want transferred)`);
    if (r?.job_state !== 'running') problems.push(`the result's job_state is ${clamp(String(r?.job_state))} (want running: the command was still running when the model was told)`);
    if (!reasons.includes('job_quota')) problems.push(`output_loss_reasons ${clamp(JSON.stringify(reasons))} (want job_quota)`);
    if (r?.truncated !== true) problems.push(`truncated is ${clamp(String(r?.truncated))} (want true)`);
    if (!noticeOk) problems.push(`the notice does not say the command moved to the background, name the job, and identify permanent loss: ${clamp(notice)}`);
    if (lengths.stdout === null) problems.push('the mock logged no stdout length, so a bulk preview cannot be ruled out');
    if ((lengths.stdout ?? 0) > MAX_PREVIEW || (lengths.stderr ?? 0) > MAX_PREVIEW || raw.length > MAX_ROW || /0{4096,}/.test(raw)) {
      problems.push(`the result carries a bulk preview: stdout=${lengths.stdout} stderr=${lengths.stderr} row_bytes=${raw.length}`);
    }
    // No terminal status before the model got the result: the sampled envelope, or (if the cancel raced the
    // sample) the terminal unit's own time against the mock row's time.
    const terminalBeforeModel = settle && row.at ? Date.parse(settle.time) < Date.parse(row.at) : stateAtModel === 'cancelled';
    if (stateAtModel !== 'running' && terminalBeforeModel) problems.push(`the job was already terminal when the model got the result (envelope ${stateAtModel}, settle ${settle?.time || 'none'})`);
    await ctx.shot('quota805-result').catch(() => {});

    // The mock sent jobs cancel for this job itself. Wait for the terminal job, its one wake, and the chat turn
    // that carries "Message from job <id>" (the inbox line the model is sent, seam.InboxPart).
    let wake = [], chat = null, cancelled = false, after = null;
    await untilTrue(() => {
      after = readEnvelope(job.file) || after;
      cancelled = after?.state === 'cancelled';
      const records = ctx.log.after(t0);
      wake = records.filter((x) => x.msg === 'job result delivery recorded' && x.state === 'wake_enrolled' && x.job_id === jobId);
      chat = mockRowsSince(ctx, mockAt)
        .filter((x) => x.kind === 'chat' && typeof x.prompt === 'string' && x.prompt.includes(`Message from job ${jobId}`))
        .at(-1) || null;
      return cancelled && wake.length > 0 && chat !== null;
    }, WAKE_WITHIN_MS, `the cancelled job's one wake reached the chat (job ${jobId})`).catch(() => {});
    const published = ctx.log.after(t0).filter((x) => x.msg === 'conversation.job_result.published' && x.job_id === jobId);
    const cancelAdmitted = ctx.log.after(t0).find((x) => x.msg === 'job lifecycle' && x.event === 'cancel-admitted' && x.job_id === jobId) || null;
    await ctx.shot('quota805-wake').catch(() => {});

    report(ctx, 'quota805', t0, {
      result_within_ms: elapsed,
      job: `${jobId} attempt=${attemptId}`,
      job_file: job ? path.basename(job.file) : 'none',
      job_file_first_state: firstState,
      job_state_at_sample: stateAtModel,
      job_states_observed: statesSeen.map((s) => `${s.state}@${s.at}ms`).join(' -> '),
      durable_waiter_at_sample: waiterAtModel,
      transferred_line: transferred ? `job_id=${transferred.job_id} wait_ms=${transferred.wait_ms} command_id=${transferred.command_id}` : 'no foreground waiter transferred line',
      quota_loss_line: lossLine ? `reason=${lossLine.reason} retained_bytes=${lossLine.retained_bytes} reserved_bytes=${lossLine.reserved_bytes} limit_bytes=${lossLine.limit_bytes}` : 'no job_quota loss line',
      notice, route,
      stdout_length: lengths.stdout,
      stderr_length: lengths.stderr,
      length_keys: lengths.keys.join(',') || 'none logged',
      result_row_bytes: raw.length,
      command_alive_at_result: aliveAtResult,
      job_state_after_cancel: after?.state,
      cancel_admitted_line: cancelAdmitted ? `state=${cancelAdmitted.state} control_revision=${cancelAdmitted.control_revision}` : 'no cancel-admitted lifecycle line',
      wake_enrolled_lines: wake.length,
      published_lines: published.length,
      chat_carries_result: chat ? clamp(chat.prompt, 120) : 'no chat request carried the job result',
      problems: problems.join(' | ') || 'none',
    }, {
      'the model was told within 20 s that the command moved to the background': elapsed <= RESULT_WITHIN_MS,
      'the result names the real job and attempt in its own job file': !row.error && HEX_ID.test(jobId) && HEX_ID.test(attemptId) && fileId === jobId && (!fileAttempt || fileAttempt === attemptId),
      'the waiter was transferred while the command ran on': !row.error && r?.waiter_state === 'transferred' && r?.job_state === 'running' && firstState === 'running' && !terminalBeforeModel,
      'the quota loss and truncation are named': reasons.includes('job_quota') && r?.truncated === true,
      'the notice says the command moved to the background and the output shown is not all of it': noticeOk,
      'no bulk preview reached the model': lengths.stdout !== null && (lengths.stdout ?? 0) <= MAX_PREVIEW && (lengths.stderr ?? 0) <= MAX_PREVIEW && raw.length <= MAX_ROW && !/0{4096,}/.test(raw),
      'the mock cancelled the job and it is terminal': cancelled && after?.state === 'cancelled' && after?.body?.record?.outcome === 'cancelled',
      'exactly one wake and the chat carries the job result': wake.length === 1 && chat !== null && published.length >= 1,
      'the result is well formed (no malformed or empty fields)': problems.length === 0,
    });
  } finally {
    reap(FIXTURE); // this scenario's own command; a moved or cancelled job does not always leave it for us
  }
}
