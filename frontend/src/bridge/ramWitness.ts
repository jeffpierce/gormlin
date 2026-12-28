import { pageHostClient } from './client';
import type { HostClient, HostReady } from './client';

// Scratch-only hosted pilot witness (host-3410 W6): main.tsx calls it once, after
// root render, on the disposable pilot profile, and it drives the page's own
// bridge client at the observed first-minute rates. Lanes are serial and bounded,
// receipts are ui events (ram.*), and a wrong read fails visibly.

type Lane = { readonly name: string; readonly started: number; readonly samples: number[]; count: number; finished: number };
type RosterPage = Awaited<ReturnType<HostClient['readWorkerRoster']>>;
type Observation = Awaited<ReturnType<HostClient['readChildResultObservation']>>;
type UsageReply = Awaited<ReturnType<HostClient['usageSummary']>>;
type Reading = Readonly<Record<string, string | number>>;

const LANE_COUNT = 5;
const DEADLINE_MS = 320_000;
const READY_WAIT_MS = 60_000;
const LOADING_RETRY_MS = 1_000;
const LOADING_LIMIT_MS = 90_000;
const CALLS = 120;
const FAST_CALLS = 60;
const WALKS = 20;
const ROSTER_PAGES = 32;
const ROSTER_ROWS = 1_578;
const TODAY_ATTEMPTS = 9_951;
const PAGE_LIMIT = 100;
// Calibration (host-3410 A/B/C): one seeded Ollama Max plan over today and the ten
// days before it, 3 vendors / 7 agents / 368 conversations today. W1 refuses a run
// near midnight, so the plan period starts at UTC midnight ten days back.
const PLAN_ATTEMPTS = 8_921;
const SESSIONS_TODAY = 368;
const PROVIDERS_TODAY = 3;
const AGENTS_TODAY = 7;
const SEEDED_DAYS = 10;
const DAY_MS = 86_400_000;

// W1 ids: decimal n as 32 lowercase hex digits. Parent id(2), hot child id(10000+i),
// result id(20000+i), command job id(100000+i) newest first; plan account id(4000004).
const hex = (value: number): string => value.toString(16).padStart(32, '0');
const PARENT = hex(2);
const OBSERVED_RESULT = hex(21_000);
const PLAN_ACCOUNT = hex(4_000_004);
const newestJobId = (index: number): string => hex(100_000 + 12_752 - index);

function safeCause(cause: unknown): string {
  const text = cause instanceof Error ? cause.message : typeof cause === 'string' ? cause : 'the witness lane failed';
  return text.replace(/\s+/g, ' ').trim().slice(0, 200) || 'the witness lane failed';
}

// The host logs the event name as the message with each field as ui.<key>
// (route_ui_event.go), so a lost receipt is swallowed and the lane evidence decides.
async function emit(client: HostClient, event: string, fields: Readonly<Record<string, string | number>>, cause?: unknown): Promise<void> {
  try {
    await client.uiEvent({ level: cause === undefined ? 'info' : 'warn', surface: 'shell', event, fields: { ...fields },
      ...(cause === undefined ? {} : { cause: safeCause(cause) }) });
  } catch { /* a receipt must not become the failure it reports */ }
}

function percentile(samples: readonly number[], fraction: number): number {
  if (samples.length === 0) return 0;
  const sorted = [...samples].sort((left, right) => left - right);
  return sorted[Math.min(sorted.length - 1, Math.max(0, Math.ceil(sorted.length * fraction) - 1))];
}

// One request at a time per lane; the deadline races each step so a stalled read
// cannot keep the pilot past its window.
async function step<T>(lane: Lane, expiry: Promise<never>, run: () => Promise<T>): Promise<T> {
  const begin = performance.now();
  try { return await Promise.race([run(), expiry]); }
  finally { lane.samples.push(performance.now() - begin); lane.count += 1; }
}

// The observed first-minute request rate, then the calmer rate after it.
const spread = (call: number): number => call < FAST_CALLS ? call * 1_000 : FAST_CALLS * 1_000 + (call - FAST_CALLS) * 3_000;

async function waitUntil(expiry: Promise<never>, at: number): Promise<void> {
  const remaining = at - performance.now();
  if (remaining > 0) await Promise.race([new Promise((resolve) => { setTimeout(resolve, remaining); }), expiry]);
}

// ready() answers chat-only readiness, which has no operator endpoint yet and would
// refuse the receipts. One 60s bound covers the initial ready() and the wait after it:
// subscribe, recheck lastReady() (the event can land in between), stop once full.
async function awaitFullReady(client: HostClient): Promise<void> {
  const full = (): boolean => { const ready: HostReady | null = client.lastReady(); return ready !== null && ready.chat_only !== true; };
  let chatOnly = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let stop: () => void = () => undefined;
  const bound = new Promise<never>((_resolve, reject) => {
    timer = setTimeout(() => reject(new Error(chatOnly ? 'the host stayed in chat-only readiness past 60s' : 'the host did not publish a full ready state within 60s')), READY_WAIT_MS);
  });
  void bound.catch(() => undefined);
  try {
    const first = await Promise.race([client.ready(), bound]);
    chatOnly = first.chat_only === true;
    if (full()) return;
    await Promise.race([new Promise<void>((resolve) => {
      stop = client.subscribeHostReady(() => { if (full()) resolve(); });
      if (full()) resolve();
    }), bound]);
  } finally {
    stop();
    if (timer !== undefined) clearTimeout(timer);
  }
}

function expectNewestJobs(jobs: readonly { readonly job_id: string }[]): void {
  if (jobs.length !== PAGE_LIMIT) throw new Error(`the jobs list returned ${jobs.length} rows, not the newest 100`);
  jobs.forEach((job, index) => { if (job.job_id !== newestJobId(index)) throw new Error(`jobs row ${index} is ${job.job_id}, expected ${newestJobId(index)} in newest-first order`); });
}

async function jobsLane(client: HostClient, lane: Lane, base: number, expiry: Promise<never>): Promise<void> {
  for (let call = 0; call < CALLS; call++) {
    await waitUntil(expiry, base + spread(call));
    if (call % 2 === 0) {
      const page = await step(lane, expiry, () => client.jobsList({ limit: PAGE_LIMIT }));
      expectNewestJobs(page.jobs);
    } else {
      // The seeded history is finished; unfinished work was never asked for.
      const page = await step(lane, expiry, () => client.jobsList({ limit: PAGE_LIMIT, state: 'unfinished' }));
      if (page.jobs.length !== 0) throw new Error(`the unfinished jobs list returned ${page.jobs.length} rows, not none`);
    }
  }
}

// A missing or unpriced-out amount is a calibration failure, not a small number.
function positiveAmount(text: string | undefined, what: string): string {
  const value = text === undefined ? Number.NaN : Number(text);
  if (!(value > 0)) throw new Error(`${what} reads ${JSON.stringify(text)}, not a positive amount`);
  return text ?? '';
}

// The usage lane's one seeded reading: today's groups, the plan credit over its
// billing period, and a window valuation that priced all of today's attempts.
function expectUsage(reply: UsageReply): Reading {
  const valuation = reply.window_valuation;
  const estimated = valuation?.estimated_api_cost;
  const equivalent = valuation?.api_equivalent;
  if (reply.plan_credits.length !== 1) throw new Error(`today's plan credits name ${reply.plan_credits.length} accounts, not the one seeded plan`);
  const plan = reply.plan_credits[0].plan_credit;
  const refused = [reply.error?.message, reply.window_valuation_reason, reply.plan_credit_reason, plan.reason].filter((reason) => (reason ?? '') !== '');
  if (refused.length > 0) throw new Error(`the usage summary refused its pricing: ${refused.join(', ')}`);
  if (valuation === undefined || estimated === undefined || equivalent === undefined) throw new Error('the usage summary carried no priced window valuation');
  const day = reply.calendar_date;
  const periodStart = Date.UTC(Number(day.slice(0, 4)), Number(day.slice(5, 7)) - 1, Number(day.slice(8, 10))) - SEEDED_DAYS * DAY_MS;
  const counts: ReadonlyArray<readonly [string, number, number]> = [
    ['today attempts', reply.totals.attempts, TODAY_ATTEMPTS], ['sessions', reply.sessions.length, SESSIONS_TODAY],
    ['providers', reply.providers.length, PROVIDERS_TODAY], ['agents', reply.agents.length, AGENTS_TODAY], ['plan period attempts', plan.attempt_count, PLAN_ATTEMPTS],
    ['window valuation attempts', estimated.attempt_count + equivalent.attempt_count, TODAY_ATTEMPTS],
  ];
  for (const [what, read, expected] of counts) if (read !== expected) throw new Error(`the usage summary reads ${what} ${read}, not ${expected}`);
  if (reply.plan_credits[0].account_id !== PLAN_ACCOUNT || plan.plan !== 'max') throw new Error(`the plan credit names ${reply.plan_credits[0].account_id} on plan ${plan.plan}, not ${PLAN_ACCOUNT} on max`);
  if (plan.coverage !== 'complete' || plan.unpriced_attempts !== 0) throw new Error(`the plan credit priced ${plan.attempt_count - plan.unpriced_attempts} of ${plan.attempt_count} attempts (${plan.coverage}), not all from the published table`);
  for (const total of [estimated, equivalent]) if (total.coverage === 'unavailable' || (total.attempt_count > 0 && total.unpriced_attempts === total.attempt_count)) throw new Error(`the window valuation left ${total.attempt_count} attempts ${total.coverage}`);
  if (!/^\d{4}-\d{2}-\d{2}$/.test(day) || plan.period_start === undefined || Date.parse(plan.period_start) !== periodStart) throw new Error(`the plan period starts ${JSON.stringify(plan.period_start)}, not midnight UTC ${SEEDED_DAYS} days before ${day}`);
  if (!valuation.models.some((model) => model.account_id === PLAN_ACCOUNT && model.valued_attempts > 0 && model.unpriced_attempts === 0)) throw new Error(`the window valuation priced none of plan account ${PLAN_ACCOUNT}'s today attempts from its published table`);
  return {
    today_attempts: reply.totals.attempts, sessions: reply.sessions.length, providers: reply.providers.length, agents: reply.agents.length,
    plan_attempts: plan.attempt_count, plan_unpriced: plan.unpriced_attempts, plan_coverage: plan.coverage,
    plan_spend: positiveAmount(plan.estimated_spend, "the plan credit's estimated spend"),
    estimated_attempts: estimated.attempt_count, estimated_spend: positiveAmount(estimated.amount ?? estimated.valued_subtotal, "today's estimated API cost"),
    api_equivalent_attempts: equivalent.attempt_count, api_equivalent_spend: equivalent.amount ?? equivalent.valued_subtotal,
    unpriced_attempts: estimated.unpriced_attempts + equivalent.unpriced_attempts, valued_attempts: estimated.valued_attempts + equivalent.valued_attempts,
  };
}

// The seeded history does not move under the pilot, so every later success must read
// exactly the numbers of the first one; the first success is the receipt.
function expectSameUsage(first: Reading, call: number, next: Reading): void {
  for (const [key, value] of Object.entries(next)) if (first[key] !== value) throw new Error(`usage call ${call} reads ${key}=${JSON.stringify(value)}, not ${JSON.stringify(first[key])} from the first success`);
}

async function usageLane(client: HostClient, lane: Lane, base: number, expiry: Promise<never>): Promise<void> {
  let first: Reading | undefined;
  for (let call = 0; call < CALLS; call++) {
    await waitUntil(expiry, base + spread(call));
    const reply = await step(lane, expiry, () => client.usageSummary({ calendar_date: 'today', calendar_timezone: 'UTC', filter: {}, limit: 25 }));
    if (reply.attempts.length !== 25) throw new Error(`the usage summary returned ${reply.attempts.length} attempt rows, not 25`);
    const reading = expectUsage(reply);
    if (first !== undefined) { expectSameUsage(first, call, reading); continue; }
    first = reading;
    await emit(client, 'ram.usage', reading);
  }
}

// One walk over every roster page: the lane's sample is the whole walk, so its count
// stays the number of walks a person's Board would have made.
async function walkRoster(client: HostClient, expiry: Promise<never>): Promise<void> {
  const states = new Map<string, string>();
  let rows = 0, pages = 0;
  let cursor: string | undefined, loadingSince: number | undefined;
  for (;;) {
    const page: RosterPage = await client.readWorkerRoster(cursor);
    if (page.loading === true) {
      // A loading page is the host's progress note while its inventory read runs
      // (worker_roster_budget.go): the same cursor joins that read, so retry it.
      if (loadingSince === undefined) loadingSince = performance.now();
      if (performance.now() - loadingSince > LOADING_LIMIT_MS) throw new Error('the worker roster stayed loading past 90s');
      await waitUntil(expiry, performance.now() + LOADING_RETRY_MS);
      continue;
    }
    loadingSince = undefined; pages += 1;
    if (pages > 200) throw new Error('the worker roster walk did not end');
    rows += page.rows.length;
    for (const row of page.rows) states.set(row.work_origin_id, row.state);
    if (!page.next_cursor) break;
    cursor = page.next_cursor;
  }
  if (pages !== ROSTER_PAGES) throw new Error(`the roster walk read ${pages} pages, not ${ROSTER_PAGES}`);
  if (rows !== ROSTER_ROWS || states.size !== ROSTER_ROWS) throw new Error(`the roster walk read ${rows} rows (${states.size} unique), not ${ROSTER_ROWS}`);
  for (let index = 1; index <= ROSTER_ROWS; index++) if (states.get(hex(10_000 + index)) !== 'completed') throw new Error(`child ${hex(10_000 + index)} reads ${states.get(hex(10_000 + index)) ?? 'missing'}, not completed`);
}

async function rosterLane(client: HostClient, lane: Lane, base: number, expiry: Promise<never>): Promise<void> {
  for (let walk = 0; walk < WALKS; walk++) {
    const offset = walk < 10 ? walk * 6_000 : 10 * 6_000 + (walk - 10) * 18_000;
    await waitUntil(expiry, base + offset);
    await step(lane, expiry, () => walkRoster(client, expiry));
  }
}

async function refusalLane(client: HostClient, lane: Lane, base: number, expiry: Promise<never>): Promise<void> {
  for (const offset of [1_000, 22_000]) {
    await waitUntil(expiry, base + offset);
    const page = await step(lane, expiry, () => client.readChildResultCaptureRefusals(PARENT));
    if (page.refusals.length !== 2) throw new Error(`the refusal page held ${page.refusals.length} refusals, not 2 for ${PARENT}`);
    page.refusals.forEach((refusal, index) => { if (refusal.sequence !== index + 1 || refusal.parent_conversation_id !== PARENT) throw new Error(`refusal ${index} reads sequence ${refusal.sequence} of parent ${refusal.parent_conversation_id}, not ${index + 1} of ${PARENT}`); });
  }
}

function expectObservation(observation: Observation): void {
  if (observation.result_id !== OBSERVED_RESULT) throw new Error(`the observation names result ${observation.result_id}, not ${OBSERVED_RESULT}`);
  const response = observation.response;
  const blocks = response === undefined ? [] : response.blocks;
  if (blocks.length === 0) throw new Error(`result ${OBSERVED_RESULT} read no response blocks`);
  if (!blocks.some((block) => block.type === 'tool_result')) throw new Error(`result ${OBSERVED_RESULT} read no tool_result block`);
  const lastText = [...blocks].reverse().find((block) => block.type === 'text' && typeof block.text === 'string');
  if (lastText?.text !== `ram-final-${OBSERVED_RESULT}`) throw new Error(`result ${OBSERVED_RESULT} ends in ${JSON.stringify(lastText?.text)}, not its ram-final text`);
  // W2 keeps this response over 16KiB; a smaller one was cut, not observed.
  if (JSON.stringify(response ?? null).length <= 16 * 1_024) throw new Error(`result ${OBSERVED_RESULT} read a response under 16KiB`);
}

async function observationLane(client: HostClient, lane: Lane, base: number, expiry: Promise<never>): Promise<void> {
  for (const offset of [65_000, 125_000, 190_000]) {
    await waitUntil(expiry, base + offset);
    const full = await step(lane, expiry, () => client.readChildResultObservation(OBSERVED_RESULT, true));
    const final = await step(lane, expiry, () => client.readChildResultObservation(OBSERVED_RESULT, false));
    expectObservation(full);
    expectObservation(final);
    if (JSON.stringify(full.response) !== JSON.stringify(final.response)) throw new Error(`result ${OBSERVED_RESULT} reads differently with and without its run`);
  }
}

async function runLanes(client: HostClient): Promise<void> {
  const base = performance.now();
  let expire: (cause: Error) => void = () => undefined;
  const expiry = new Promise<never>((_resolve, reject) => { expire = reject; });
  void expiry.catch(() => undefined);
  const deadline = setTimeout(() => expire(new Error(`the witness deadline of ${Math.round(DEADLINE_MS / 1_000)}s passed`)), DEADLINE_MS);
  try {
    const plan: ReadonlyArray<{ readonly name: string; readonly work: (lane: Lane) => Promise<void> }> = [
      { name: 'jobs', work: (lane) => jobsLane(client, lane, base, expiry) },
      { name: 'usage', work: (lane) => usageLane(client, lane, base, expiry) },
      { name: 'roster', work: (lane) => rosterLane(client, lane, base, expiry) },
      { name: 'refusal', work: (lane) => refusalLane(client, lane, base, expiry) },
      { name: 'observation', work: (lane) => observationLane(client, lane, base, expiry) },
    ];
    const outcomes = await Promise.all(plan.map(async (entry): Promise<{ readonly lane: Lane; readonly failure?: string }> => {
      const lane: Lane = { name: entry.name, started: performance.now(), samples: [], count: 0, finished: 0 };
      try { await entry.work(lane); return { lane }; }
      catch (cause) { return { lane, failure: `${entry.name}: ${safeCause(cause)}` }; }
      finally { lane.finished = performance.now(); }
    }));
    const ended = performance.now();
    for (const { lane } of outcomes) {
      await emit(client, 'ram.lane', { name: lane.name, count: lane.count, max_ms: Math.round(percentile(lane.samples, 1)), p95_ms: Math.round(percentile(lane.samples, 0.95)), elapsed_ms: Math.round(lane.finished - lane.started) });
    }
    const failed = outcomes.filter((outcome) => outcome.failure !== undefined);
    if (failed.length > 0) await emit(client, 'ram.failed', { stage: 'lane', lanes_failed: failed.length }, failed[0].failure);
    await emit(client, 'ram.done', { lanes: LANE_COUNT, lanes_ok: outcomes.length - failed.length, elapsed_ms: Math.round(ended - base) });
  } finally {
    clearTimeout(deadline);
  }
}

export async function ramWitness(): Promise<void> {
  const client = pageHostClient();
  const witnessStart = performance.now();
  try {
    // One bounded ready wait: awaitFullReady issues ready() itself, so no second
    // unbounded call may hang the witness past its deadline.
    await awaitFullReady(client);
    await emit(client, 'ram.start', { lanes: LANE_COUNT, deadline_ms: DEADLINE_MS });
    await runLanes(client);
  } catch (cause) {
    // Start never completed (no host, chat-only readiness, an early bug): show why.
    await emit(client, 'ram.failed', { stage: 'witness', lanes_failed: LANE_COUNT }, cause);
    await emit(client, 'ram.done', { lanes: LANE_COUNT, lanes_ok: 0, elapsed_ms: Math.round(performance.now() - witnessStart) });
  }
}
