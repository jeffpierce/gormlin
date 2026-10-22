import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { SurfaceEndpoint } from '../bridge/conversationWire';
import type { DAGMutation, DAGRunStopCommand, DAGSnapshot } from '../bridge/dagWire';

export interface HoldTarget {
  readonly runId: string;
  readonly taskId: string;
  readonly attemptId: string;
  readonly holdId: string;
  readonly generation: number;
  readonly nonce: string;
}

export function controlPlaneError(error: unknown): string {
  if (error instanceof Error && error.message) return error.message;
  if (typeof error === 'object' && error !== null && 'message' in error && typeof error.message === 'string') return error.message;
  return 'The host observation is unavailable. Refresh to check the saved run.';
}

/** One shell-owned selection and cold snapshot shared by Board, Jobs and Teams.
 * Live worker controls remain separately qualified exact-operation overlays. */
export function useControlPlane(client: HostClient, enabled: boolean, endpoint?: SurfaceEndpoint) {
  const scope = endpoint ? JSON.stringify([endpoint.principal_id, endpoint.host_id, endpoint.endpoint_id, endpoint.endpoint_generation]) : '';
  const scopeRef = useRef(scope);
  scopeRef.current = scope;
  const priorPrincipal = useRef(endpoint?.principal_id);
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
  const [uncertainStop, setUncertainStop] = useState<DAGRunStopCommand | null>(null);
  const mounted = useRef(false);
  const inFlight = useRef<object | null>(null);
  const stopInFlight = useRef<{ command: DAGRunStopCommand; principal: string } | null>(null);
  const generation = useRef(0);
  const selection = useRef({ runId: '', before: undefined as number | undefined });
  const holdSelection = useRef(holdQuery);
  useLayoutEffect(() => {
    generation.current += 1;
    inFlight.current = null;
    const interruptedStop = stopInFlight.current;
    stopInFlight.current = null;
    if (interruptedStop && (!endpoint?.principal_id || interruptedStop.principal === endpoint.principal_id)) {
      setUncertainStop(interruptedStop.command);
    }
    selection.current = { runId: '', before: undefined };
    holdSelection.current = { includeSettled: false };
    setSnapshot(null); setSelectedRunId(''); setSelectedTaskId(''); setSelectedHold(null);
    setBeforeSequence(undefined); setHoldQuery(holdSelection.current);
    setError(null); setLoading(false); setStopPending(false); setStopReceipt(null); setStopError(null);
    // Same-principal reconnect retains the exact unresolved command. A new
    // principal must never acquire it, even if readiness briefly disappeared.
    if (endpoint?.principal_id && endpoint.principal_id !== priorPrincipal.current) setUncertainStop(null);
    if (endpoint?.principal_id) priorPrincipal.current = endpoint.principal_id;
  }, [scope]);
  const changeHoldView = useCallback((next: { after?: number; includeSettled: boolean }) => {
    generation.current += 1;
    holdSelection.current = next;
    setHoldQuery(next); setSnapshot(null); setError(null);
  }, []);

  const selectRun = useCallback((id: string) => {
    generation.current += 1;
    holdSelection.current = { includeSettled: holdSelection.current.includeSettled };
    setHoldQuery(holdSelection.current);
    selection.current = { ...selection.current, runId: id };
    setSelectedRunId(id); setSelectedTaskId(''); setSelectedHold(null); setSnapshot(null); setError(null);
    // An uncertain command stays recoverable even if the operator browses away.
    setStopReceipt(null); setStopError(null);
  }, []);
  const changePage = useCallback((before?: number) => {
    generation.current += 1;
    holdSelection.current = { includeSettled: holdSelection.current.includeSettled };
    setHoldQuery(holdSelection.current);
    selection.current = { runId: '', before };
    setBeforeSequence(before); setSelectedRunId(''); setSelectedTaskId(''); setSelectedHold(null); setSnapshot(null);
  }, []);
  const selectTask = useCallback((id: string) => {
    setSelectedTaskId(id); setSelectedHold(null);
  }, []);
  const selectHold = useCallback((target: HoldTarget) => {
    generation.current += 1;
    holdSelection.current = { includeSettled: false };
    selection.current = { runId: target.runId, before: undefined };
    setHoldQuery(holdSelection.current); setBeforeSequence(undefined); setSelectedRunId(target.runId); setSelectedTaskId(target.taskId);
    setSelectedHold(target); setSnapshot(null); setError(null);
    setStopReceipt(null); setStopError(null);
  }, []);

  const refresh = useCallback(async () => {
    if (!enabled || !scope || !mounted.current || inFlight.current) return;
    const flight = {};
    inFlight.current = flight;
    const token = generation.current;
    const selected = selection.current;
    setLoading(true);
    try {
      const next = await client.queryDAG({ ...(selected.runId ? { run_id: selected.runId } : {}),
        ...(selected.before === undefined ? {} : { before_sequence: selected.before }),
        ...(holdSelection.current.after === undefined ? {} : { holds_after_sequence: holdSelection.current.after }),
        include_settled_holds: holdSelection.current.includeSettled, limit: 32, hold_limit: 100 });
      if (!mounted.current || token !== generation.current || scopeRef.current !== scope) return;
      if (selected.runId && next.run?.run_id !== selected.runId) throw new Error('The host returned a different run; refresh the selected run.');
      setSnapshot(next); setError(null);
      if (!selected.runId && next.runs.length > 0) {
        const autoRunId = next.runs[0].run_id;
        selection.current = { ...selected, runId: autoRunId };
        setSelectedRunId(autoRunId);
        // Teams' machine rows only render once snapshot.run is populated, and the
        // unfiltered query above never asks for one. Without this, machine rows
        // stayed gated behind an explicit operator run pick for a full poll cycle
        // (teams-machine-rows-gated) instead of auto-showing the just-selected run.
        if (!next.run) {
          try {
            const withRun = await client.queryDAG({ run_id: autoRunId,
              ...(selected.before === undefined ? {} : { before_sequence: selected.before }),
              ...(holdSelection.current.after === undefined ? {} : { holds_after_sequence: holdSelection.current.after }),
              include_settled_holds: holdSelection.current.includeSettled, limit: 32, hold_limit: 100 });
            if (mounted.current && token === generation.current && scopeRef.current === scope) setSnapshot(withRun);
          } catch { /* the next 2s poll retries the now-selected run */ }
        }
      }
    } catch (failure) {
      if (mounted.current && token === generation.current && scopeRef.current === scope) setError(controlPlaneError(failure));
    } finally {
      if (inFlight.current === flight) {
        inFlight.current = null;
        if (mounted.current && scopeRef.current === scope) setLoading(false);
      }
    }
  }, [client, enabled, scope]);

  useEffect(() => {
    mounted.current = true;
    generation.current += 1;
    void refresh();
    const timer = window.setInterval(() => { void refresh(); }, 2000);
    return () => { mounted.current = false; generation.current += 1; window.clearInterval(timer); };
  }, [refresh]);
  useEffect(() => { void refresh(); }, [selectedRunId, beforeSequence, holdQuery, refresh]);

  const issueStop = useCallback(async (command: DAGRunStopCommand) => {
    if (!scope || stopInFlight.current) return;
    const flight = { command, principal: endpoint!.principal_id };
    stopInFlight.current = flight; setStopPending(true); setStopError(null);
    try {
      const receipt = await client.stopDAGRun(command);
      if (!mounted.current || scopeRef.current !== scope) return;
      setStopReceipt(receipt); setUncertainStop(null);
    } catch (failure) {
      if (!mounted.current || scopeRef.current !== scope) return;
      setStopError(controlPlaneError(failure));
      const code = typeof failure === 'object' && failure !== null && 'code' in failure ? failure.code : undefined;
      if (!['ERR-DAG-CONFLICT', 'ERR-DAG-INVALID', 'ERR-DAG-HELD', 'ERR-GENERATION-STALE', 'ERR-ATTACHMENT-STALE', 'ERR-CONVERSATION-MISSING'].includes(String(code))) setUncertainStop(command);
      else setUncertainStop(null);
    } finally {
      if (stopInFlight.current === flight) {
        stopInFlight.current = null;
        if (mounted.current && scopeRef.current === scope) { setStopPending(false); void refresh(); }
      }
    }
  }, [client, refresh, scope]);
  const stopRun = useCallback(() => {
    const run = snapshot?.run;
    if (!enabled || !run || run.run_id !== selection.current.runId || error || uncertainStop || run.stop_requested || ['completed', 'failed', 'cancelled'].includes(run.state)) return;
    void issueStop({ command_id: crypto.randomUUID(), action: 'stop_run', run_id: run.run_id, expected_run_revision: run.revision });
  }, [enabled, snapshot, error, uncertainStop, issueStop]);

  return { snapshot, selectedRunId, selectedTaskId, selectedHold, selectRun, selectTask,
    selectHold,
    beforeSequence, changePage, loading, error, refresh, stopRun, stopPending, stopReceipt,
    stopError, uncertainStop, recoverStop: () => { if (uncertainStop) void issueStop(uncertainStop); },
    holdView: { ...holdQuery, onChange: changeHoldView } };
}

export type ControlPlane = ReturnType<typeof useControlPlane>;
