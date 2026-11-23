import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { createPushedReadController, ReadInvalidated, type PushedReadController, type ReadGuard } from '../bridge/stateTopic';
import { usePaneRecoveryReader } from '../shell/paneRecovery';
import type { RecoveryContext } from '../bridge/reconnectController';
import type { HostClient } from '../bridge/client';
import type { DAGMutation, DAGRunStopCommand, DAGSnapshot } from '../bridge/generated/dag.gen';
import { defaultRun } from '../dag/newestRun';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { readFailureCause, reportBoardReadFailure, reportBoardReadRecovered } from './boardReadFailure';

export interface HoldTarget {
  readonly runId: string;
  readonly taskId: string;
  readonly attemptId: string;
  readonly holdId: string;
  readonly generation: number;
  readonly nonce: string;
}

class RunMismatch extends Error {}

export function controlPlaneError(error: unknown): string {
  if (error instanceof Error && error.message) return error.message;
  if (typeof error === 'object' && error !== null && 'message' in error && typeof error.message === 'string') return error.message;
  return 'That did not go through.';
}

/** One shell-owned selection and cold snapshot shared by Board, Jobs and Teams.
 * Live worker controls remain separately qualified exact-operation overlays. */
export function useControlPlane(client: HostClient, enabled: boolean, visible = true) {
  const [snapshot, setSnapshot] = useState<DAGSnapshot | null>(null);
  const [selectedRunId, setSelectedRunId] = useState('');
  const [selectedTaskId, setSelectedTaskId] = useState('');
  const [selectedHold, setSelectedHold] = useState<HoldTarget | null>(null);
  const [beforeSequence, setBeforeSequence] = useState<number | undefined>();
  const [holdQuery, setHoldQuery] = useState<{ after?: number; includeSettled: boolean }>({ includeSettled: false });
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [stopPending, setStopPending] = useState(false);
  const [stopReceipt, setStopReceipt] = useState<DAGMutation | null>(null);
  const [stopError, setStopError] = useState<string | null>(null);
  const mounted = useRef(false);
  const owner = useRef<PushedReadController | null>(null);
  const currentInput = useRef({ enabled, visible });
  currentInput.current = { enabled, visible };
  const stopInFlight = useRef<{ command: DAGRunStopCommand } | null>(null);
  const generation = useRef(0);
  const selection = useRef({ runId: '', before: undefined as number | undefined });
  const holdSelection = useRef(holdQuery);
  // The default run (newest live run, else the run in view, else the newest:
  // defaultRun) applies until the operator navigates: picking a run, task, hold
  // or hold page pins the selection; paging runs or choosing no run returns to
  // the default.
  const pinned = useRef(false);
  useLayoutEffect(() => {
    generation.current += 1;
    // A Stop whose reply this view no longer waits for is not a lock: the work stopping shows what it did, and Stop
    // stays available. Only the diagnostics log records that its reply was not seen here.
    const interruptedStop = stopInFlight.current;
    stopInFlight.current = null;
    if (interruptedStop) reportActiveUIEvent({ level: 'info', event: 'control_plane.stop.reply_not_seen', surface: 'board',
      fields: { run_id: interruptedStop.command.run_id, command_id: interruptedStop.command.command_id } });
    selection.current = { runId: '', before: undefined };
    holdSelection.current = { includeSettled: false };
    pinned.current = false;
    setSnapshot(null); setSelectedRunId(''); setSelectedTaskId(''); setSelectedHold(null);
    setBeforeSequence(undefined); setHoldQuery(holdSelection.current);
    setError(null); setLoading(false); setStopPending(false); setStopReceipt(null); setStopError(null);
  }, []);
  const changeHoldView = useCallback((next: { after?: number; includeSettled: boolean }) => {
    generation.current += 1;
    holdSelection.current = next;
    pinned.current = true;
    setHoldQuery(next); setSnapshot(null); setError(null);
  }, []);

  const selectRun = useCallback((id: string) => {
    generation.current += 1;
    holdSelection.current = { includeSettled: holdSelection.current.includeSettled };
    setHoldQuery(holdSelection.current);
    selection.current = { ...selection.current, runId: id };
    pinned.current = id !== '';
    setSelectedRunId(id); setSelectedTaskId(''); setSelectedHold(null); setSnapshot(null); setError(null);
    setStopReceipt(null); setStopError(null);
  }, []);
  const changePage = useCallback((before?: number) => {
    generation.current += 1;
    holdSelection.current = { includeSettled: holdSelection.current.includeSettled };
    setHoldQuery(holdSelection.current);
    selection.current = { runId: '', before };
    pinned.current = false;
    setBeforeSequence(before); setSelectedRunId(''); setSelectedTaskId(''); setSelectedHold(null); setSnapshot(null);
  }, []);
  const selectTask = useCallback((id: string) => {
    if (id) pinned.current = true;
    setSelectedTaskId(id); setSelectedHold(null);
  }, []);
  const selectHold = useCallback((target: HoldTarget) => {
    generation.current += 1;
    holdSelection.current = { includeSettled: false };
    selection.current = { runId: target.runId, before: undefined };
    pinned.current = true;
    setHoldQuery(holdSelection.current); setBeforeSequence(undefined); setSelectedRunId(target.runId); setSelectedTaskId(target.taskId);
    setSelectedHold(target); setSnapshot(null); setError(null);
    setStopReceipt(null); setStopError(null);
  }, []);

  const read = useCallback(async (guard: ReadGuard) => {
    const token = generation.current;
    const selected = selection.current;
    const holds = holdSelection.current;
    const current = () => guard.isCurrent() && mounted.current && currentInput.current.visible && token === generation.current;
    const check = () => { if (!current()) throw new ReadInvalidated(); };
    if ((!currentInput.current.enabled && !guard.recovery) || !current()) throw new ReadInvalidated();
    setLoading(previous => current() ? true : previous);
    try {
      const next = await client.queryDAG({ ...(selected.runId ? { run_id: selected.runId } : {}),
        ...(selected.before === undefined ? {} : { before_sequence: selected.before }),
        ...(holds.after === undefined ? {} : { holds_after_sequence: holds.after }),
        include_settled_holds: holds.includeSettled, limit: 32, hold_limit: 100 });
      check();
      if (selected.runId && next.run?.run_id !== selected.runId) throw new RunMismatch('The host returned a different run; refresh the selected run.');
      const choice = pinned.current ? undefined : defaultRun(next.runs, selected.runId);
      const autoRunId = choice && choice.run.run_id !== selected.runId ? choice.run.run_id : '';
      if (!autoRunId || !selected.runId) {
        setSnapshot(previous => current() ? next : previous);
        setError(previous => current() ? null : previous);
        reportBoardReadRecovered('runs');
      }
      if (choice && autoRunId) {
        const withRun = await client.queryDAG({ run_id: autoRunId,
          ...(selected.before === undefined ? {} : { before_sequence: selected.before }),
          ...(holds.after === undefined ? {} : { holds_after_sequence: holds.after }),
          include_settled_holds: holds.includeSettled, limit: 32, hold_limit: 100 });
        check();
        console.info('control_plane.run.default_selected', { run_id: autoRunId, reason: choice.reason, state: choice.run.state, created_at: choice.run.created_at, previous_run_id: selected.runId || undefined, page_runs: withRun.runs.length, generated_at: withRun.generated_at });
        selection.current = { ...selected, runId: autoRunId };
        setSelectedRunId(previous => current() ? autoRunId : previous);
        setSnapshot(previous => current() ? withRun : previous);
        setError(previous => current() ? null : previous);
        reportBoardReadRecovered('runs');
      }
    } catch (failure) {
      if (current()) {
        setError(previous => current() ? controlPlaneError(failure) : previous);
        reportBoardReadFailure('runs', failure instanceof RunMismatch ? 'run_mismatch' : readFailureCause(failure));
      }
      throw failure;
    } finally {
      setLoading(previous => current() ? false : previous);
    }
  }, [client]);
  useLayoutEffect(() => {
    mounted.current = true;
    const controller = createPushedReadController(client, 'dag', read,
      { initialRead: false, isCurrent: () => mounted.current && currentInput.current.visible });
    owner.current = controller;
    return () => { mounted.current = false; generation.current++; controller.dispose(); if (owner.current === controller) owner.current = null; };
  }, [client, read]);
  const invalidate = useCallback(() => { generation.current++; owner.current?.invalidate(); setLoading(false); }, []);
  const recover = useCallback(async (epoch: number, context: RecoveryContext) => {
    if (epoch !== context.epoch || !context.isCurrent() || context.signal.aborted || !currentInput.current.visible)
      throw new ReadInvalidated();
    const controller = owner.current;
    if (!controller) throw new ReadInvalidated();
    await controller.refresh(context);
    if (owner.current !== controller || !context.isCurrent() || context.signal.aborted) throw new ReadInvalidated();
  }, []);
  usePaneRecoveryReader({ id: 'control-plane', refresh: recover, invalidate, visible });
  const refresh = useCallback(async () => {
    if (!currentInput.current.enabled || !currentInput.current.visible || !owner.current) return;
    try { await owner.current.refresh(); } catch { /* Ordinary reads retain the last observed snapshot. */ }
  }, []);
  useEffect(() => { void refresh(); }, [selectedRunId, beforeSequence, holdQuery, enabled, visible, refresh]);

  const issueStop = useCallback(async (command: DAGRunStopCommand) => {
    // A Stop never waits for an earlier one: each press goes out at once, and the host answers a repeat already_stopping.
    const flight = { command };
    stopInFlight.current = flight; setStopPending(true); setStopError(null);
    try {
      const receipt = await client.stopDAGRun(command);
      if (!mounted.current) return;
      setStopReceipt(receipt);
    } catch (failure) {
      if (!mounted.current) return;
      // The person's Stop did not go through: said once, and Stop stays available to press again.
      setStopError(controlPlaneError(failure));
      reportActiveUIEvent({ level: 'warn', event: 'control_plane.stop.failed', surface: 'board', cause: readFailureCause(failure),
        fields: { run_id: command.run_id, command_id: command.command_id } });
    } finally {
      if (stopInFlight.current === flight) {
        stopInFlight.current = null;
        if (mounted.current) { setStopPending(false); void refresh(); }
      }
    }
  }, [client, refresh]);
  const stopRun = useCallback(() => {
    // Only a run that is already over has nothing to stop. A failed read, a Stop already sent or one still waiting for its
    // reply never prevents it: the host acts on the run by id and answers a repeat already_stopping.
    const run = snapshot?.run;
    if (!enabled || !run || ['completed', 'failed', 'cancelled'].includes(run.state)) return;
    void issueStop({ command_id: crypto.randomUUID(), action: 'stop_run', run_id: run.run_id });
  }, [enabled, snapshot, issueStop]);

  return { snapshot, selectedRunId, selectedTaskId, selectedHold, selectRun, selectTask,
    selectHold,
    beforeSequence, changePage, loading, error, refresh, stopRun, stopPending, stopReceipt,
    stopError, holdView: { ...holdQuery, onChange: changeHoldView } };
}

export type ControlPlane = ReturnType<typeof useControlPlane>;
