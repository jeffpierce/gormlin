import { subscribePushedRead } from '../bridge/stateTopic';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ConversationCatalogEntry } from '../bridge/generated/conversation.gen';
import type { DAGRunSummary } from '../bridge/generated/dag.gen';
import type { ActiveWorkItem } from '../bridge/generated/globalWork.gen';
import type { HeartbeatOccurrence, HeartbeatSchedule } from '../bridge/generated/heartbeat.gen';
import type { JobRecord } from '../bridge/generated/jobs.gen';
import type { WorkerRosterRow } from '../bridge/workerRosterClient';
import { useArchivedJobs } from './useArchivedJobs';
import { readBoardGoals } from './boardGoals';
import { conversationRows, dagRunRow, heartbeatRow, jobRow, rosterRow, splitRows, type BoardRow } from './boardWork';

const goalCommand = (action: 'pause' | 'resume' | 'stop', goal: { readonly goalId: string; readonly revision: number }) =>
  ({ schema_version: 'gormlin.goals.apply.v1', command_id: crypto.randomUUID(), action, goal_id: goal.goalId, goal_revision: goal.revision }) as const;
const messageOf = (cause: unknown, fallback: string): string => {
  if (typeof cause === 'object' && cause !== null && 'message' in cause && typeof cause.message === 'string' && cause.message) return cause.message;
  return fallback;
};
const notActive = 'That operation is no longer active; refreshed state will show its retained outcome.';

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
  const [beats, setBeats] = useState<readonly { readonly schedule: HeartbeatSchedule; readonly occurrence: HeartbeatOccurrence }[]>([]);
  const [goalRows, setGoalRows] = useState<readonly BoardRow[]>([]);
  const [errors, setErrors] = useState<Readonly<Record<string, string>>>({});
  const [busy, setBusy] = useState<ReadonlySet<string>>(new Set());
  const [stopErrors, setStopErrors] = useState<Readonly<Record<string, string>>>({});
  const [fileBusy, setFileBusy] = useState<ReadonlySet<string>>(new Set());
  const [fileErrors, setFileErrors] = useState<Readonly<Record<string, string>>>({});
  const catalogRef = useRef(catalog);
  catalogRef.current = catalog;
  const note = useCallback((source: string, message: string) => setErrors((current) => {
    if ((current[source] ?? '') === message) return current;
    const next = { ...current }; if (message) next[source] = message; else delete next[source]; return next;
  }), []);

  const read = useCallback(async () => {
    const guard = <T,>(source: string, label: string, promise: Promise<T>, apply: (value: T) => void) =>
      promise.then((value) => { apply(value); note(source, ''); }, (cause) => note(source, `${label}: ${messageOf(cause, 'unreadable')}`));
    const jobs1 = guard('jobs', 'Command jobs', client.jobsList({ limit: 50 }), (page) => setJobs(page.jobs));
    // Goals refresh in this same loop as every other kind (the Board has no goal event to follow).
    const goals1 = guard('goals', 'Goals', readBoardGoals(client, catalogRef.current), (result) => { setGoalRows(result.rows); if (result.note) note('goals-scope', result.note); else note('goals-scope', ''); });
    const roster1 = guard('roster', 'Child agents', client.readWorkerRoster(), (page) => setRoster(page.rows));
    const beat1 = guard('heartbeat', 'Heartbeats', (async () => {
      const schedules = (await client.heartbeatList()).filter((item) => item.last_occurrence_id).slice(0, 8);
      const found = await Promise.all(schedules.map(async (schedule) => {
        const page = await client.heartbeatOccurrences(schedule.schedule_id);
        const occurrence = page.occurrences.find((item) => item.occurrence_id === schedule.last_occurrence_id);
        return occurrence ? { schedule, occurrence } : undefined;
      }));
      return found.filter((item): item is NonNullable<typeof item> => item !== undefined);
    })(), setBeats);
    await Promise.all([jobs1, roster1, beat1, goals1]);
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
    return [...conversationRows(operations, catalog, claimed), ...roster.map(rosterRow), ...runs.map(dagRunRow), ...jobs.map(jobRow), ...goalRows, ...beatRows];
  }, [operations, catalog, roster, runs, jobs, goalRows, beats]);

  const archived = useArchivedJobs(client, useCallback(() => { void read(); refreshRuns(); }, [read, refreshRuns]));

  const stop = useCallback(async (row: BoardRow) => {
    const request = row.stop;
    if (request.kind === 'none') return;
    setBusy((current) => new Set(current).add(row.key));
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
      else if (request.kind === 'goal') {
        const outcome = await client.applyGoal(request.goal.scope, goalCommand('stop', request.goal));
        if (outcome.follow_up_failure) notice = `Stop saved; follow-up failed: ${outcome.follow_up_failure.cause}`;
      } else await client.jobsCancel({ job_id: request.job.job_id, job_attempt_id: request.job.job_attempt_id, command_id: crypto.randomUUID(), expected_revision: request.job.control_revision });
      if (notice) setStopErrors((current) => ({ ...current, [row.key]: notice }));
      await read(); refreshRuns();
    } catch (cause) {
      setStopErrors((current) => ({ ...current, [row.key]: `Stop failed: ${messageOf(cause, 'the host did not settle the request')}` }));
    } finally {
      setBusy((current) => { const next = new Set(current); next.delete(row.key); return next; });
    }
  }, [client, read, refreshRuns]);

  /** Pause or resume the goal behind a Board row through the goal owner's own commands. */
  const goalAction = useCallback(async (row: BoardRow, action: 'pause' | 'resume') => {
    if (!row.goal) return;
    setBusy((current) => new Set(current).add(row.key));
    setStopErrors((current) => { const next = { ...current }; delete next[row.key]; return next; });
    try {
      const outcome = await client.applyGoal(row.goal.scope, goalCommand(action, row.goal));
      if (outcome.follow_up_failure) throw new Error(`saved, but follow-up failed: ${outcome.follow_up_failure.cause}`);
      await read();
    } catch (cause) {
      setStopErrors((current) => ({ ...current, [row.key]: `${action === 'pause' ? 'Pause' : 'Resume'} failed: ${messageOf(cause, 'the host did not settle the request')}` }));
    } finally {
      setBusy((current) => { const next = new Set(current); next.delete(row.key); return next; });
    }
  }, [client, read]);

  /** Archive or delete the job file behind a Recent row, then refresh every list that showed it. */
  const fileAction = useCallback(async (row: BoardRow, verb: 'Archive' | 'Delete') => {
    if (!row.jobId) return;
    setFileBusy((current) => new Set(current).add(row.key));
    setFileErrors((current) => { const next = { ...current }; delete next[row.key]; return next; });
    try {
      if (verb === 'Archive') await client.jobsArchive(row.jobId); else await client.jobsDelete(row.jobId);
      await read(); refreshRuns(); archived.changed();
    } catch (cause) {
      setFileErrors((current) => ({ ...current, [row.key]: `${verb} failed: ${messageOf(cause, 'the host gave no reason')}` }));
    } finally {
      setFileBusy((current) => { const next = new Set(current); next.delete(row.key); return next; });
    }
  }, [client, read, refreshRuns, archived]);

  return { ...splitRows(rows), errors, busy, stopErrors, stop, goalAction, fileBusy, fileErrors, archived,
    archive: (row: BoardRow) => fileAction(row, 'Archive'), remove: (row: BoardRow) => fileAction(row, 'Delete') };
}
