import { pageHostClient } from './client';
import type { HostClient, HostReady } from './client';

// Scratch-only hosted pilot witness (host-3410 W6). It is not part of the
// product: main.tsx calls it once, after root render, on the disposable pilot
// profile, and it drives the page's own bridge client through the real UI event
// and query routes at the observed first-minute rates. Every lane is serial and
// bounded, receipts are ui events (ram.*), and a lane that reads something other
// than the seeded history fails visibly instead of reporting a pass.

type Lane = { readonly name: string; readonly started: number; readonly samples: number[]; count: number; finished: number };
type LaneOutcome = { readonly lane: Lane; readonly failure?: string };
type RosterPage = Awaited<ReturnType<HostClient['readWorkerRoster']>>;
type Observation = Awaited<ReturnType<HostClient['readChildResultObservation']>>;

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

// W1 ids: decimal n as 32 lowercase hex digits. Parent conversation id(2),
// hot child origin id(10000+i), result id(20000+i); command job id(100000+i),
// seeded oldest first so the newest is i=12752.
const hex = (value: number): string => value.toString(16).padStart(32, '0');
const PARENT = hex(2);
const OBSERVED_RESULT = hex(21_000);
const newestJobId = (index: number): string => hex(100_000 + 12_752 - index);

const SAFE_CAUSE_BYTES = 200;

function safeCause(cause: unknown): string {
  const text = cause instanceof Error ? cause.message : typeof cause === 'string' ? cause : 'the witness lane failed';
  return text.replace(/\s+/g, ' ').trim().slice(0, SAFE_CAUSE_BYTES) || 'the witness lane failed';
}

// The host logs the event name as the message with each field as ui.<key>
// (route_ui_event.go), so a refused or lost receipt is swallowed here and the
// lane evidence itself still decides the outcome.
async function emit(client: HostClient, event: string, fields: Readonly<Record<string, string | number>>, cause?: unknown): Promise<void> {
  try {
    await client.uiEvent({ level: cause === undefined ? 'info' : 'warn', surface: 'shell', event, fields: { ...fields },
      ...(cause === undefined ? {} : { cause: safeCause(cause) }) });
  } catch { /* a receipt must not become the failure it reports */ }
}

function newLane(name: string): Lane {
  const started = performance.now();
  return { name, started, samples: [], count: 0, finished: started };
}

function percentile(samples: readonly number[], fraction: number): number {
  if (samples.length === 0) return 0;
  const sorted = [...samples].sort((left, right) => left - right);
  return sorted[Math.min(sorted.length - 1, Math.max(0, Math.ceil(sorted.length * fraction) - 1))];
}

// One request at a time per lane; the deadline races each step so a stalled
// read cannot keep the pilot past its window.
async function step<T>(lane: Lane, expiry: Promise<never>, run: () => Promise<T>): Promise<T> {
  const begin = performance.now();
  try { return await Promise.race([run(), expiry]); }
  finally { lane.samples.push(performance.now() - begin); lane.count += 1; }
}

const sleep = (ms: number): Promise<void> => new Promise((resolve) => { setTimeout(resolve, ms); });

async function waitUntil(expiry: Promise<never>, at: number): Promise<void> {
  const remaining = at - performance.now();
  if (remaining > 0) await Promise.race([sleep(remaining), expiry]);
}

// ready() answers chat-only readiness, which has no operator endpoint yet and
// would refuse the receipts. One 60s bound covers the initial ready() and the
// wait that follows: subscribe, recheck lastReady() (including right after
// subscribing, because the event can land in between), and stop waiting once a
// full ready state arrives.
async function awaitFullReady(client: HostClient): Promise<void> {
  const full = (): boolean => {
    const ready: HostReady | null = client.lastReady();
    return ready !== null && ready.chat_only !== true;
  };
  let chatOnly = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let stop: () => void = () => undefined;
  const bound = new Promise<never>((_resolve, reject) => {
    timer = setTimeout(() => reject(new Error(chatOnly
      ? 'the host stayed in chat-only readiness past 60s'
      : 'the host did not publish a full ready state within 60s')), READY_WAIT_MS);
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
  for (let index = 0; index < jobs.length; index++) {
    const expected = newestJobId(index);
    if (jobs[index].job_id !== expected) throw new Error(`jobs row ${index} is ${jobs[index].job_id}, expected ${expected} in newest-first order`);
  }
}

async function jobsLane(client: HostClient, lane: Lane, base: number, expiry: Promise<never>): Promise<void> {
  for (let call = 0; call < CALLS; call++) {
    const offset = call < FAST_CALLS ? call * 1_000 : FAST_CALLS * 1_000 + (call - FAST_CALLS) * 3_000;
    await waitUntil(expiry, base + offset);
    if (call % 2 === 0) {
      const page = await step(lane, expiry, () => client.jobsList({ limit: PAGE_LIMIT }));
      expectNewestJobs(page.jobs);
    } else {
      const page = await step(lane, expiry, () => client.jobsList({ limit: PAGE_LIMIT, state: 'unfinished' }));
      // The seeded history is finished; anything unfinished means the host
      // invented or resumed work the pilot did not ask for.
      if (page.jobs.length !== 0) throw new Error(`the unfinished jobs list returned ${page.jobs.length} rows, not none`);
    }
  }
}

async function usageLane(client: HostClient, lane: Lane, base: number, expiry: Promise<never>): Promise<void> {
  for (let call = 0; call < CALLS; call++) {
    const offset = call < FAST_CALLS ? call * 1_000 : FAST_CALLS * 1_000 + (call - FAST_CALLS) * 3_000;
    await waitUntil(expiry, base + offset);
    const reply = await step(lane, expiry, () => client.usageSummary({ calendar_date: 'today', calendar_timezone: 'UTC', filter: {}, limit: 25 }));
    if (reply.totals.attempts !== TODAY_ATTEMPTS) throw new Error(`today's usage totals ${reply.totals.attempts} attempts, not ${TODAY_ATTEMPTS}`);
    if (reply.attempts.length !== 25) throw new Error(`the usage summary returned ${reply.attempts.length} attempt rows, not 25`);
  }
}

// One walk over every roster page: the lane's sample is the whole walk, so its
// count stays the number of walks a person's Board would have made.
async function walkRoster(client: HostClient, expiry: Promise<never>): Promise<void> {
  const states = new Map<string, string>();
  let rows = 0;
  let pages = 0;
  let cursor: string | undefined;
  let loadingSince: number | undefined;
  for (;;) {
    const page: RosterPage = await client.readWorkerRoster(cursor);
    if (page.loading === true) {
      // A loading page is the host's progress note while its inventory read
      // runs (worker_roster_budget.go): the same cursor joins that read, so it
      // is retried here instead of starting another page.
      if (loadingSince === undefined) loadingSince = performance.now();
      if (performance.now() - loadingSince > LOADING_LIMIT_MS) throw new Error('the worker roster stayed loading past 90s');
      await waitUntil(expiry, performance.now() + LOADING_RETRY_MS);
      continue;
    }
    loadingSince = undefined;
    pages += 1;
    if (pages > 200) throw new Error('the worker roster walk did not end');
    rows += page.rows.length;
    for (const row of page.rows) states.set(row.work_origin_id, row.state);
    if (!page.next_cursor) break;
    cursor = page.next_cursor;
  }
  if (pages !== ROSTER_PAGES) throw new Error(`the roster walk read ${pages} pages, not ${ROSTER_PAGES}`);
  if (rows !== ROSTER_ROWS || states.size !== ROSTER_ROWS) throw new Error(`the roster walk read ${rows} rows (${states.size} unique), not ${ROSTER_ROWS}`);
  for (let index = 1; index <= ROSTER_ROWS; index++) {
    const origin = hex(10_000 + index);
    const state = states.get(origin);
    if (state !== 'completed') throw new Error(`child ${origin} reads ${state ?? 'missing'}, not completed`);
  }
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
    page.refusals.forEach((refusal, index) => {
      if (refusal.sequence !== index + 1) throw new Error(`refusal ${index} is sequence ${refusal.sequence}, not ${index + 1}`);
      if (refusal.parent_conversation_id !== PARENT) throw new Error(`refusal ${refusal.sequence} names parent ${refusal.parent_conversation_id}, not ${PARENT}`);
    });
  }
}

function expectObservation(observation: Observation): void {
  if (observation.result_id !== OBSERVED_RESULT) throw new Error(`the observation names result ${observation.result_id}, not ${OBSERVED_RESULT}`);
  const response = observation.response;
  const blocks = response === undefined ? [] : response.blocks;
  if (blocks.length === 0) throw new Error(`result ${OBSERVED_RESULT} read no response blocks`);
  if (!blocks.some((block) => block.type === 'tool_result')) throw new Error(`result ${OBSERVED_RESULT} read no tool_result block`);
  const lastText = [...blocks].reverse().find((block) => block.type === 'text' && typeof block.text === 'string');
  if (lastText === undefined || lastText.text !== `ram-final-${OBSERVED_RESULT}`) {
    throw new Error(`result ${OBSERVED_RESULT} ends in ${JSON.stringify(lastText?.text)}, not its ram-final text`);
  }
  // W2 keeps this child's response over 16KiB; a small block set would mean the
  // host cut the retained response and the read is not the one observed.
  if (JSON.stringify(response ?? null).length <= 16 * 1_024) throw new Error(`result ${OBSERVED_RESULT} read a response under 16KiB`);
}

async function observationLane(client: HostClient, lane: Lane, base: number, expiry: Promise<never>): Promise<void> {
  for (const offset of [65_000, 125_000, 190_000]) {
    await waitUntil(expiry, base + offset);
    const full = await step(lane, expiry, () => client.readChildResultObservation(OBSERVED_RESULT, true));
    const final = await step(lane, expiry, () => client.readChildResultObservation(OBSERVED_RESULT, false));
    expectObservation(full);
    expectObservation(final);
    if (JSON.stringify(full.response) !== JSON.stringify(final.response)) {
      throw new Error(`result ${OBSERVED_RESULT} reads differently with and without its run`);
    }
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
    const outcomes = await Promise.all(plan.map(async (entry): Promise<LaneOutcome> => {
      const lane = newLane(entry.name);
      try { await entry.work(lane); return { lane }; }
      catch (cause) { return { lane, failure: `${entry.name}: ${safeCause(cause)}` }; }
      finally { lane.finished = performance.now(); }
    }));
    const ended = performance.now();
    for (const outcome of outcomes) {
      await emit(client, 'ram.lane', { name: outcome.lane.name, count: outcome.lane.count,
        max_ms: Math.round(percentile(outcome.lane.samples, 1)), p95_ms: Math.round(percentile(outcome.lane.samples, 0.95)),
        elapsed_ms: Math.round(outcome.lane.finished - outcome.lane.started) });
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
    await client.ready();
    await awaitFullReady(client);
    await emit(client, 'ram.start', { lanes: LANE_COUNT, deadline_ms: DEADLINE_MS });
    await runLanes(client);
  } catch (cause) {
    // Start never completed (no host, chat-only readiness, or a bug before the
    // lanes ran): the pilot must see the cause rather than a silent nothing.
    await emit(client, 'ram.failed', { stage: 'witness', lanes_failed: LANE_COUNT }, cause);
    await emit(client, 'ram.done', { lanes: LANE_COUNT, lanes_ok: 0, elapsed_ms: Math.round(performance.now() - witnessStart) });
  }
}
