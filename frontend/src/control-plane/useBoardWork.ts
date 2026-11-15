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
import { actionObservationNotice } from '../jobs/jobActionText';
import { mergePartialSetupJobs } from '../onboarding/ollamaSetupPartial';
import { setupAcknowledgmentBlocked } from './boardSetupStatus';
import { useArchivedJobs } from './useArchivedJobs';
import { readBoardGoals } from './boardGoals';
import { readBoardJobs, readBoardRoster } from './boardWorkReads';
import { conversationRows, dagRunRow, heartbeatRow, jobRow, rosterRow, setupJobRow, splitRows, type BoardRow } from './boardWork';

async function readSetupJobs(client: HostClient): Promise<{ jobs: OllamaSetupJob[]; partial: boolean }> {
  const rows: OllamaSetupJob[] = [];
  const cursors = new Set<string>();
  const ids = new Set<string>();
  let cursor: string | undefined;
  do {
    const page = await client.listOllamaSetupJobs(cursor);
    if (page.setup_release_pending || page.configuration_error === 'setup_release_pending') {
      throw new Error('Setup history is temporarily unavailable while local coordination finishes');
    }
    if (page.configuration_error === 'setup_history_unconfirmed') {
      if (page.next_cursor || new Set(page.jobs.map((job) => job.job_id)).size !== page.jobs.length) throw new Error('Setup recovery items could not be confirmed');
      return { jobs: [...page.jobs], partial: true };
    }
    if (page.configuration_error) throw new Error('Current settings are unavailable, so setup history cannot be checked against the target');
    if (!page.total_exact) throw new Error('The setup job list is incomplete.');
    for (const job of page.jobs) {
      if (ids.has(job.job_id)) throw new Error('The setup job list changed. Refresh to reconcile.');
      ids.add(job.job_id); rows.push(job);
    }
    cursor = page.next_cursor;
    if (cursor && cursors.has(cursor)) throw new Error('The setup job cursor did not advance.');
    if (cursor) cursors.add(cursor);
  } while (cursor);
  return { jobs: rows, partial: false };
}

const goalCommand = (action: 'pause' | 'resume' | 'stop', goal: { readonly goalId: string; readonly revision: number }) =>
  ({ schema_version: 'gormlin.goals.apply.v1', command_id: crypto.randomUUID(), action, goal_id: goal.goalId, goal_revision: goal.revision }) as const;
const messageOf = (cause: unknown, fallback: string): string => {
  if (typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string' && cause.message) return cause.message;
  return fallback;
};
const notActive = 'That operation is no longer active; refreshed state will show its retained outcome.';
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
  const [jobs, setJobs] = useState<readonly JobRecord[]>([]);
  const [setupSnapshot, setSetupSnapshot] = useState<{ client: HostClient; jobs: readonly OllamaSetupJob[]; staleIds: readonly string[] }>();
  const setupSnapshotRef = useRef(setupSnapshot);
  const [setupChecking, setSetupChecking] = useState(false);
  const setupJobs = setupSnapshot?.client === client ? setupSnapshot.jobs : [];
  const setupStaleIds = setupSnapshot?.client === client ? setupSnapshot.staleIds : [];
  const setupIsCurrent = useCallback((job: OllamaSetupJob) => {
    const current = setupSnapshotRef.current;
    return current?.client === client && !current.staleIds.includes(job.job_id) && current.jobs.some((item) => item === job);
  }, [client]);
  const [beats, setBeats] = useState<readonly { readonly schedule: HeartbeatSchedule; readonly occurrence: HeartbeatOccurrence }[]>([]);
  const [goalRows, setGoalRows] = useState<readonly BoardRow[]>([]);
  const [readClient, setReadClient] = useState<HostClient>();
  const [errors, setErrors] = useState<Readonly<Record<string, string>>>({});
  const [busy, setBusy] = useState<ReadonlyMap<string, BoardPendingAction>>(new Map());
  const [stopErrors, setStopErrors] = useState<Readonly<Record<string, string>>>({});
  const [fileBusy, setFileBusy] = useState<ReadonlySet<string>>(new Set());
  const failedFiles = useRef(new Map<string, { row: BoardRow; verb: 'Archive' | 'Delete' }>());
  const [fileErrors, setFileErrors] = useState<Readonly<Record<string, string>>>({});
  const catalogRef = useRef(catalog);
  const readSequence = useRef(0);
  const setupStopCommands = useRef(new Map<string, string>());
  catalogRef.current = catalog;
  const note = useCallback((source: string, message: string) => setErrors((current) => {
    if ((current[source] ?? '') === message) return current;
    const next = { ...current }; if (message) next[source] = message; else delete next[source]; return next;
  }), []);

  const read = useCallback(async () => {
    const sequence = ++readSequence.current;
    setSetupChecking(true);
    const guard = <T,>(source: string, label: string, promise: Promise<T>, apply: (value: T) => void) =>
      promise.then((value) => { if (sequence === readSequence.current) { apply(value); note(source, ''); } }, (cause) => {
        if (sequence === readSequence.current) note(source, `${label}: ${messageOf(cause, 'unreadable')}. Previously shown results may be incomplete or out of date.`);
      });
    const jobs1 = guard('jobs', 'Command jobs', readBoardJobs(client), setJobs);
    const setup1 = readSetupJobs(client).then((value) => {
      if (sequence !== readSequence.current) return;
      const previous = setupSnapshotRef.current?.client === client ? setupSnapshotRef.current.jobs : [];
      const result = value.partial ? mergePartialSetupJobs(previous, value.jobs) : { jobs: value.jobs, staleIds: [] };
      const next = { client, ...result }; setupSnapshotRef.current = next; setSetupSnapshot(next);
      note('setup', value.partial ? 'Setup history could not be fully confirmed. Review the current recovery items, then check again. Earlier observations are not actionable.' : '');
    }, (cause) => {
      if (sequence !== readSequence.current) return;
      const current = setupSnapshotRef.current;
      if (current?.client === client) { const next = { ...current, staleIds: current.jobs.map((job) => job.job_id) }; setupSnapshotRef.current = next; setSetupSnapshot(next); }
      note('setup', `Ollama setup jobs: ${messageOf(cause, 'unreadable')}. Previously shown results may be incomplete or out of date.`);
    })
      .finally(() => { if (sequence === readSequence.current) setSetupChecking(false); });
    // Goals refresh in this same loop as every other kind (the Board has no goal event to follow).
    const goals1 = guard('goals', 'Goals', readBoardGoals(client, catalogRef.current), (result) => { setGoalRows(result.rows); if (result.note) note('goals-scope', result.note); else note('goals-scope', ''); });
    const roster1 = guard('roster', 'Child agents', readBoardRoster(client), setRoster);
    const beat1 = guard('heartbeat', 'Heartbeats', (async () => {
      const schedules = (await client.heartbeatList()).filter((item) => item.last_occurrence_id);
      const found: { schedule: HeartbeatSchedule; occurrence: HeartbeatOccurrence }[] = [];
      // Limit concurrent host requests, not the number of schedules observed.
      for (let at = 0; at < schedules.length; at += 8) {
        const batch = await Promise.all(schedules.slice(at, at + 8).map(async (schedule) => {
          const page = await client.heartbeatOccurrences(schedule.schedule_id);
          const occurrence = page.occurrences.find((item) => item.occurrence_id === schedule.last_occurrence_id);
          if (!occurrence) throw new Error(`The latest occurrence for schedule ${schedule.schedule_id} was not found; refresh to reconcile.`);
          return { schedule, occurrence };
        }));
        found.push(...batch);
      }
      return found;
    })(), setBeats);
    await Promise.all([jobs1, setup1, roster1, beat1, goals1]);
    if (sequence === readSequence.current) setReadClient(client);
  }, [client, note]);

  useEffect(() => {
    if (!active) return undefined;
    // Jobs, goals and spawned workers are job files plus the work they drive; heartbeats have their own owner.
    return subscribePushedRead(client, ['jobs', 'global_work', 'heartbeat'], read, { minGapMs: 1000 });
  }, [active, client, read]);

  const rows = useMemo<BoardRow[]>(() => {
    const beatRows = beats.map((item) => heartbeatRow(item.schedule, item.occurrence)).filter((row): row is BoardRow => row !== undefined);
    const claimed = new Set<string>();
    for (const row of roster) if (row.operation_id) claimed.add(row.operation_id);
    for (const item of beats) if (item.occurrence.execution?.operation_id) claimed.add(item.occurrence.execution.operation_id);
    return [...conversationRows(operations, catalog, claimed), ...roster.map(rosterRow), ...runs.map(dagRunRow), ...jobs.map(jobRow), ...setupJobs.filter((job) => !job.archived).map(setupJobRow), ...goalRows, ...beatRows];
  }, [operations, catalog, roster, runs, jobs, setupJobs, goalRows, beats]);

  const archived = useArchivedJobs(client, useCallback(() => { void read(); refreshRuns(); }, [read, refreshRuns]));

  const stop = useCallback(async (row: BoardRow) => {
    if (row.setupJob && !setupIsCurrent(row.setupJob)) return;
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
        const reply = await client.stopChild(request.row.work_origin_id, request.row.operation_id);
        if (reply.disposition === 'cancel_requested' && reply.cancel_outcome === 'not_found') notice = notActive;
      } else if (request.kind === 'dag-run') await client.stopDAGRun({ command_id: crypto.randomUUID(), action: 'stop_run', run_id: request.run.run_id, expected_run_revision: request.run.revision });
      else if (request.kind === 'embedding-setup') {
        let command = setupStopCommands.current.get(row.key);
        if (!command) { command = crypto.randomUUID(); setupStopCommands.current.set(row.key, command); }
        await client.cancelOllamaEmbeddingSetup(request.job.operation_id, command);
      }
      else if (request.kind === 'goal') {
        const outcome = await client.applyGoal(request.goal.scope, goalCommand('stop', request.goal));
        if (outcome.follow_up_failure) notice = `Stop saved; follow-up failed: ${outcome.follow_up_failure.cause}`;
      } else {
        const result = await client.jobsCancel({ job_id: request.job.job_id, job_attempt_id: request.job.job_attempt_id, command_id: crypto.randomUUID(), expected_revision: request.job.control_revision });
        const actionNotice = actionObservationNotice(result.action);
        if (actionNotice) notice = `Stop request saved. ${actionNotice}`;
      }
      if (notice) setStopErrors((current) => ({ ...current, [row.key]: notice }));
      await read(); refreshRuns();
    } catch (cause) {
      setStopErrors((current) => ({ ...current, [row.key]: `Stop failed: ${messageOf(cause, 'the host did not settle the request')}` }));
    } finally {
      setBusy((current) => { const next = new Map(current); next.delete(row.key); return next; });
    }
  }, [client, read, refreshRuns, setupIsCurrent]);

  const acknowledgeSetup = useCallback(async (job: OllamaSetupJob) => {
    if (!setupIsCurrent(job) || setupAcknowledgmentBlocked(job)) return;
    const key = `setup:${job.job_id}`;
    setFileBusy((current) => new Set(current).add(key));
    setFileErrors((current) => { const next = { ...current }; delete next[key]; return next; });
    try {
      await client.acknowledgeOllamaSetupJob(job.job_id, job.version);
      await read(); archived.changed();
    } catch (cause) {
      setFileErrors((current) => ({ ...current, [key]: `Acknowledgment failed: ${messageOf(cause, 'the host did not confirm it')}` }));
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
        [row.key]: `${action === 'pause' ? 'Paused' : 'Resumed'} ${row.name}; follow-up failed: ${followUpFailure.cause}` }));
      await read();
    } catch (cause) {
      setStopErrors((current) => ({ ...current, [row.key]: `${action === 'pause' ? 'Pause' : 'Resume'} failed: ${messageOf(cause, 'the host did not settle the request')}` }));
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
      failedFiles.current.delete(row.key);
    } catch (cause) {
      failedFiles.current.set(row.key, { row, verb });
      setFileErrors((current) => ({ ...current, [row.key]: `${verb} failed: ${messageOf(cause, 'the host gave no reason')}` }));
    } finally {
      await read(); refreshRuns(); archived.changed();
      setFileBusy((current) => { const next = new Set(current); next.delete(row.key); return next; });
    }
  }, [client, read, refreshRuns, archived, setupIsCurrent]);

  return { ...splitRows(rows), loading: readClient !== client, errors, busy, stopErrors, stop, goalAction, fileBusy, fileErrors, archived, setupJobs, setupStaleIds, setupIsCurrent, acknowledgeSetup, setupChecking, checkSetupAgain: read,
    retryFile: (key: string) => { const failed = failedFiles.current.get(key); if (failed) void fileAction(failed.row, failed.verb); },
    archive: (row: BoardRow) => fileAction(row, 'Archive'), remove: (row: BoardRow) => fileAction(row, 'Delete') };
}
