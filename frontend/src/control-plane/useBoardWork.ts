import { subscribePushedRead } from '../bridge/stateTopic';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ConversationCatalogEntry } from '../bridge/generated/conversation.gen';
import type { DAGRunSummary } from '../bridge/generated/dag.gen';
import type { ActiveWorkItem } from '../bridge/generated/globalWork.gen';
import type { HeartbeatOccurrence, HeartbeatSchedule } from '../bridge/generated/heartbeat.gen';
import type { JobRecord } from '../bridge/generated/jobs.gen';
import type { WorkerRosterRow } from '../bridge/workerRosterClient';
import type { OllamaSetupJob } from '../bridge/onboardingLocalClient';
import { setupAcknowledgmentBlocked } from './boardSetupStatus';
import { useArchivedJobs } from './useArchivedJobs';
import { readBoardGoals } from './boardGoals';
import { readBoardJobs, readBoardRoster } from './boardWorkReads';
import { useBoardRecentPages } from './useBoardRecentPages';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { controlDispositionText } from './controlDisposition';
import { readFailureCause, reportBoardReadFailure, reportBoardReadRecovered } from './boardReadFailure';
import { childStopNotice, conversationRows, dagRunRow, heartbeatRow, isAgentStepJob, jobRow, rosterRow, setupJobRow, splitRows, type BoardRow } from './boardWork';

// Reads every page of the setup list and shows what the host has. The host says "ask again" (nothing
// read yet, or its storage is releasing) with an empty, inexact page: that keeps the rows already shown.
async function readSetupJobs(client: HostClient): Promise<OllamaSetupJob[] | undefined> {
  const byId = new Map<string, OllamaSetupJob>();
  const cursors = new Set<string>();
  let cursor: string | undefined;
  do {
    const page = await client.listOllamaSetupJobs(cursor);
    if (page.setup_release_pending || page.configuration_error === 'setup_release_pending' || !page.total_exact) return undefined;
    for (const job of page.jobs) byId.set(job.job_id, job);
    cursor = page.next_cursor;
    if (cursor && cursors.has(cursor)) break;
    if (cursor) cursors.add(cursor);
  } while (cursor);
  return [...byId.values()];
}

// Pause, resume and stop name the goal only: the host acts on its current state, with no revision to match.
const goalCommand = (action: 'pause' | 'resume' | 'stop', goal: { readonly goalId: string }) =>
  ({ schema_version: 'gormlin.goals.apply.v1', command_id: crypto.randomUUID(), action, goal_id: goal.goalId }) as const;
const messageOf = (cause: unknown, fallback: string): string => {
  if (typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string' && cause.message) return cause.message;
  return fallback;
};
const notActive = 'That work is no longer active.';
export type BoardPendingAction = 'stop' | 'pause' | 'resume';

export interface BoardWorkInput {
  readonly client: HostClient;
  readonly active: boolean;
  readonly operations: readonly ActiveWorkItem[];
  readonly catalog: readonly ConversationCatalogEntry[];
  readonly runs: readonly DAGRunSummary[];
  readonly refreshRuns: () => void;
}

/** Everything working or recently finished, from the reads the frontend already has.
 * Each source fails on its own: one unreadable source never hides the others. */
export function useBoardWork({ client, active, operations, catalog, runs, refreshRuns }: BoardWorkInput) {
  const [roster, setRoster] = useState<readonly WorkerRosterRow[]>([]);
  // The host's plain-words note while it is still loading the child agents after start; empty once it has them.
  const [rosterLoading, setRosterLoading] = useState('');
  const [jobs, setJobs] = useState<readonly JobRecord[]>([]);
  const [setupSnapshot, setSetupSnapshot] = useState<{ client: HostClient; jobs: readonly OllamaSetupJob[]; staleIds: readonly string[] }>();
  const setupSnapshotRef = useRef(setupSnapshot);
  const setupJobs = setupSnapshot?.client === client ? setupSnapshot.jobs : [];
  const setupStaleIds = setupSnapshot?.client === client ? setupSnapshot.staleIds : [];
  const setupIsCurrent = useCallback((job: OllamaSetupJob) => {
    const current = setupSnapshotRef.current;
    return current?.client === client && !current.staleIds.includes(job.job_id) && current.jobs.some((item) => item === job);
  }, [client]);
  const [beats, setBeats] = useState<readonly { readonly schedule: HeartbeatSchedule; readonly occurrence: HeartbeatOccurrence }[]>([]);
  const [goalRows, setGoalRows] = useState<readonly BoardRow[]>([]);
  const [readClient, setReadClient] = useState<HostClient>();
  const [busy, setBusy] = useState<ReadonlyMap<string, BoardPendingAction>>(new Map());
  const [stopErrors, setStopErrors] = useState<Readonly<Record<string, string>>>({});
  const [fileBusy, setFileBusy] = useState<ReadonlySet<string>>(new Set());
  const failedFiles = useRef(new Map<string, { row: BoardRow; verb: 'Archive' | 'Delete' }>());
  const [fileErrors, setFileErrors] = useState<Readonly<Record<string, string>>>({});
  const catalogRef = useRef(catalog);
  const readSequence = useRef(0);
  const setupStopCommands = useRef(new Map<string, string>());
  // True while the host's first setup-history read is still running (it answered empty, not an error): the Board says so and asks again.
  const [setupReading, setSetupReading] = useState(false);
  catalogRef.current = catalog;
  const recentPages = useBoardRecentPages(client);
  const { noteNewest, forget: forgetOlder } = recentPages;

  const read = useCallback(async () => {
    const sequence = ++readSequence.current;
    // A failed source keeps its last good rows on the Board; the failure is logged once per cause and the read repeats on the next push.
    const guard = <T,>(source: string, promise: Promise<T>, apply: (value: T) => void) =>
      promise.then((value) => { if (sequence === readSequence.current) { apply(value); reportBoardReadRecovered(source); } }, (cause) => {
        if (sequence === readSequence.current) reportBoardReadFailure(source, readFailureCause(cause));
      });
    const jobs1 = guard('jobs', readBoardJobs(client), (read) => { setJobs(read.rows); noteNewest(read.rows, read.nextCursor); });
    const setup1 = readSetupJobs(client).then((value) => {
      if (sequence !== readSequence.current) return;
      if (value) { const next = { client, jobs: value, staleIds: [] as string[] }; setupSnapshotRef.current = next; setSetupSnapshot(next); setSetupReading(false); }
      else if (setupSnapshotRef.current?.client !== client) {
        // Nothing read yet: the host's first read is still running. Show that; the host pushes onboarding.local when it finishes.
        setSetupReading(true);
      }
      reportBoardReadRecovered('setup');
    }, (cause) => {
      if (sequence !== readSequence.current) return;
      const current = setupSnapshotRef.current;
      if (current?.client === client) { const next = { ...current, staleIds: current.jobs.map((job) => job.job_id) }; setupSnapshotRef.current = next; setSetupSnapshot(next); }
      reportBoardReadFailure('setup', readFailureCause(cause));
    });
    // Goals refresh in this same loop as every other kind (the Board has no goal event to follow).
    const goals1 = guard('goals', readBoardGoals(client, catalogRef.current), setGoalRows);
    const roster1 = guard('roster', readBoardRoster(client), (read) => {
      setRosterLoading(read.loadingNote);
      // A loading answer carries what the host already had: it never replaces rows the Board already shows. The host pushes when the read finishes.
      setRoster((shown) => (read.loadingNote && shown.length > 0 ? shown : read.rows));
    });
    const beat1 = guard('heartbeat', (async () => {
      const schedules = (await client.heartbeatList()).filter((item) => item.last_occurrence_id);
      const found: { schedule: HeartbeatSchedule; occurrence: HeartbeatOccurrence }[] = [];
      // Limit concurrent host requests, not the number of schedules observed.
      for (let at = 0; at < schedules.length; at += 8) {
        const batch = await Promise.all(schedules.slice(at, at + 8).map(async (schedule) => {
          const page = await client.heartbeatOccurrences(schedule.schedule_id);
          const occurrence = page.occurrences.find((item) => item.occurrence_id === schedule.last_occurrence_id);
          if (!occurrence) throw new Error(`The latest occurrence for schedule ${schedule.schedule_id} was not found.`);
          return { schedule, occurrence };
        }));
        found.push(...batch);
      }
      return found;
    })(), setBeats);
    await Promise.all([jobs1, setup1, roster1, beat1, goals1]);
    if (sequence === readSequence.current) setReadClient(client);
  }, [client, noteNewest]);

  useEffect(() => {
    if (!active) return undefined;
    // Jobs, goals and spawned workers are job files plus the work they drive; heartbeats have their own owner.
    return subscribePushedRead(client, ['jobs', 'global_work', 'heartbeat', 'onboarding.local'], read, { minGapMs: 1000 });
  }, [active, client, read]);

  const { withOlder } = recentPages;
  const allJobs = useMemo(() => withOlder(jobs), [withOlder, jobs]);
  const boardJobs = useMemo(() => allJobs.filter((job) => !isAgentStepJob(job)), [allJobs]);
  const agentStepJobs = allJobs.length - boardJobs.length;
  useEffect(() => {
    if (agentStepJobs > 0) reportActiveUIEvent({ level: 'info', event: 'board.agent_step_jobs.omitted', surface: 'board',
      fields: { omitted: agentStepJobs, listed: boardJobs.length, cause: 'producer.tool_call_id set: an agent exec tool step, not an agent', effect: 'left out of Active agents and Recent jobs; still listed in Jobs' } });
  }, [agentStepJobs, boardJobs.length]);

  const rows = useMemo<BoardRow[]>(() => {
    const beatRows = beats.map((item) => heartbeatRow(item.schedule, item.occurrence)).filter((row): row is BoardRow => row !== undefined);
    const claimed = new Set<string>();
    for (const row of roster) if (row.operation_id) claimed.add(row.operation_id);
    for (const item of beats) if (item.occurrence.execution?.operation_id) claimed.add(item.occurrence.execution.operation_id);
    return [...conversationRows(operations, catalog, claimed), ...roster.map(rosterRow), ...runs.map(dagRunRow), ...boardJobs.map(jobRow), ...setupJobs.filter((job) => !job.archived).map(setupJobRow), ...goalRows, ...beatRows];
  }, [operations, catalog, roster, runs, boardJobs, setupJobs, goalRows, beats]);

  const archived = useArchivedJobs(client, useCallback(() => { void read(); refreshRuns(); }, [read, refreshRuns]));

  const stop = useCallback(async (row: BoardRow) => {
    const request = row.stop;
    if (request.kind === 'none') return;
    setBusy((current) => new Map(current).set(row.key, 'stop'));
    setStopErrors((current) => { const next = { ...current }; delete next[row.key]; return next; });
    try {
      // A settled request can still carry news: the work had already ended, or the stop saved but its follow-up failed.
      let notice = '';
      if (request.kind === 'conversation') {
        if ((await client.cancel(request.operationId)).outcome === 'not_found') notice = notActive;
      } else if (request.kind === 'child') {
        notice = childStopNotice(await client.stopChild(request.row.work_origin_id, request.row.operation_id));
      } else if (request.kind === 'dag-run') {
        // A repeat is a success said in plain words: already stopping, already stopped.
        const reply = await client.stopDAGRun({ command_id: crypto.randomUUID(), action: 'stop_run', run_id: request.run.run_id });
        if (reply.disposition?.startsWith('already_')) notice = controlDispositionText(reply.disposition);
      }
      else if (request.kind === 'embedding-setup') {
        let command = setupStopCommands.current.get(row.key);
        if (!command) { command = crypto.randomUUID(); setupStopCommands.current.set(row.key, command); }
        await client.cancelOllamaEmbeddingSetup(request.job.operation_id, command);
      }
      else if (request.kind === 'goal') {
        const outcome = await client.applyGoal(request.goal.scope, goalCommand('stop', request.goal));
        if (outcome.follow_up_failure) notice = `Stop saved; follow-up failed: ${outcome.follow_up_failure.cause}`;
      } else {
        // The Stop was saved; what it did is seen by the job stopping. The host's notes on its replay bookkeeping are not news.
        const reply = await client.jobsCancel({ job_id: request.job.job_id, job_attempt_id: request.job.job_attempt_id, command_id: crypto.randomUUID() });
        if (reply.disposition?.startsWith('already_')) notice = controlDispositionText(reply.disposition);
      }
      if (notice) setStopErrors((current) => ({ ...current, [row.key]: notice }));
      await read(); refreshRuns();
    } catch (cause) {
      setStopErrors((current) => ({ ...current, [row.key]: `Stop failed: ${messageOf(cause, 'it did not go through')}` }));
    } finally {
      setBusy((current) => { const next = new Map(current); next.delete(row.key); return next; });
    }
  }, [client, read, refreshRuns]);

  const acknowledgeSetup = useCallback(async (job: OllamaSetupJob) => {
    if (!setupIsCurrent(job) || setupAcknowledgmentBlocked(job)) return;
    const key = `setup:${job.job_id}`;
    setFileBusy((current) => new Set(current).add(key));
    setFileErrors((current) => { const next = { ...current }; delete next[key]; return next; });
    try {
      await client.acknowledgeOllamaSetupJob(job.job_id, job.version);
      await read(); archived.changed();
    } catch (cause) {
      setFileErrors((current) => ({ ...current, [key]: `Could not mark it as reviewed: ${messageOf(cause, 'it did not go through')}` }));
    } finally {
      setFileBusy((current) => { const next = new Set(current); next.delete(key); return next; });
    }
  }, [client, read, archived, setupIsCurrent]);

  /** Pause or resume the goal behind a Board row through the goal owner's own commands. */
  const goalAction = useCallback(async (row: BoardRow, action: 'pause' | 'resume') => {
    if (!row.goal) return;
    setBusy((current) => new Map(current).set(row.key, action));
    setStopErrors((current) => { const next = { ...current }; delete next[row.key]; return next; });
    try {
      const outcome = await client.applyGoal(row.goal.scope, goalCommand(action, row.goal));
      const followUpFailure = outcome.follow_up_failure;
      if (followUpFailure) setStopErrors((current) => ({ ...current,
        [row.key]: `${action === 'pause' ? 'Pause' : 'Resume'} saved for ${row.name}. ${followUpFailure.cause}` }));
      await read();
    } catch (cause) {
      setStopErrors((current) => ({ ...current, [row.key]: `${action === 'pause' ? 'Pause' : 'Resume'} failed: ${messageOf(cause, 'it did not go through')}` }));
    } finally {
      setBusy((current) => { const next = new Map(current); next.delete(row.key); return next; });
    }
  }, [client, read]);

  /** Archive or delete the job file behind a Recent row, then refresh every list that showed it. */
  const fileAction = useCallback(async (row: BoardRow, verb: 'Archive' | 'Delete') => {
    if (row.setupJob && !setupIsCurrent(row.setupJob)) return;
    if (!row.jobId) return;
    setFileBusy((current) => new Set(current).add(row.key));
    setFileErrors((current) => { const next = { ...current }; delete next[row.key]; return next; });
    try {
      if (verb === 'Archive') await client.jobsArchive(row.jobId); else await client.jobsDelete(row.jobId);
      failedFiles.current.delete(row.key); forgetOlder(row.jobId);
    } catch (cause) {
      failedFiles.current.set(row.key, { row, verb });
      setFileErrors((current) => ({ ...current, [row.key]: `${verb} failed: ${messageOf(cause, 'the host gave no reason')}` }));
    } finally {
      await read(); refreshRuns(); archived.changed();
      setFileBusy((current) => { const next = new Set(current); next.delete(row.key); return next; });
    }
  }, [client, read, refreshRuns, archived, setupIsCurrent, forgetOlder]);

  const split = useMemo(() => splitRows(rows, recentPages.limit), [rows, recentPages.limit]);
  const { olderLeft, reading: readingOlder, error: olderError, showMore } = recentPages;
  const recentMore = { more: split.recentTotal > split.recent.length || olderLeft, reading: readingOlder, error: olderError,
    showMore: () => showMore(split.recentTotal) };
  return { ...split, recentMore, loading: readClient !== client, busy, stopErrors, stop, goalAction, fileBusy, fileErrors, archived, setupJobs, setupReading, rosterLoading, setupStaleIds, setupIsCurrent, acknowledgeSetup,
    retryFile: (key: string) => { const failed = failedFiles.current.get(key); if (failed) void fileAction(failed.row, failed.verb); },
    archive: (row: BoardRow) => fileAction(row, 'Archive'), remove: (row: BoardRow) => fileAction(row, 'Delete') };
}
