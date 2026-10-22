import { useCallback, useEffect, useLayoutEffect, useRef, useState, type RefObject } from 'react';
import type { HostClient } from '../bridge/client';
import type { SurfaceEndpoint } from '../bridge/conversationWire';
import type { DAGAgentSummary } from '../bridge/dagWire';
import type { ControlPlane } from './useControlPlane';

export interface BoardLaneDismissalController {
  readonly hidden: (runId: string, agentId: string) => boolean;
  readonly dismiss: (agentId: string) => void;
  readonly pending: boolean;
  readonly restoring: boolean;
  readonly dismissing: (agentId: string) => boolean;
  readonly restore: () => void;
  readonly hiddenCount: number;
  readonly restoreButtonRef: RefObject<HTMLButtonElement>;
  readonly notice: { readonly text: string; readonly role: 'status' | 'alert' } | null;
}

interface HiddenLane { readonly runId: string; readonly agentId: string; readonly token: string }
interface Notice { readonly text: string; readonly role: 'status' | 'alert' }

const endpointKey = (endpoint?: SurfaceEndpoint): string => endpoint
  ? JSON.stringify([endpoint.principal_id, endpoint.endpoint_id, endpoint.endpoint_generation, endpoint.host_id]) : '';
const laneKey = (runId: string, agentId: string): string => `${runId}\u0000${agentId}`;
const agentFor = (agents: readonly DAGAgentSummary[] | undefined, id: string): DAGAgentSummary | undefined => agents?.find((agent) => agent.standing_agent_id === id);

/** View-only Board eviction. QueryDAG is the admission check; no host mutation exists here. */
export function useBoardLaneDismissal(client: HostClient, endpoint: SurfaceEndpoint | undefined, plane: ControlPlane): BoardLaneDismissalController {
  const [version, setVersion] = useState(0);
  const [notice, setNotice] = useState<Notice | null>(null);
  const hiddenLanes = useRef(new Map<string, HiddenLane>());
  const flight = useRef<{ key: string; token: number } | null>(null);
  const lifecycle = useRef(0);
  const scope = useRef(endpointKey(endpoint));
  const selectedRun = useRef(plane.selectedRunId);
  const committedScope = useRef(scope.current);
  const selectedSnapshotTime = useRef(new Map<string, number>());
  const mounted = useRef(false);
  const restoreButtonRef = useRef<HTMLButtonElement>(null);

  const renderScope = endpointKey(endpoint);
  if (scope.current !== renderScope) { scope.current = renderScope; lifecycle.current += 1; }
  if (selectedRun.current !== plane.selectedRunId) { selectedRun.current = plane.selectedRunId; lifecycle.current += 1; }

  useEffect(() => { mounted.current = true; return () => { mounted.current = false; lifecycle.current += 1; }; }, []);
  useLayoutEffect(() => {
    setNotice(null);
    if (committedScope.current !== scope.current) {
      committedScope.current = scope.current;
      hiddenLanes.current.clear(); flight.current = null; selectedSnapshotTime.current.clear();
      setVersion((value) => value + 1);
    }
  }, [renderScope, plane.selectedRunId]);

  const announce = useCallback((text: string, role: Notice['role'] = 'status') => {
    if (mounted.current) setNotice({ text, role });
  }, []);
  const hidden = useCallback((runId: string, agentId: string) => hiddenLanes.current.has(laneKey(runId, agentId)), []);
  const dismiss = useCallback((agentId: string) => {
    const runId = selectedRun.current;
    const key = laneKey(runId, agentId);
    const capturedScope = scope.current;
    const capturedLifecycle = lifecycle.current;
    if (!runId || !capturedScope || flight.current !== null || hiddenLanes.current.has(key)) return;
    const identity = endpoint ? { endpoint_id: endpoint.endpoint_id, endpoint_generation: endpoint.endpoint_generation, principal_id: endpoint.principal_id } : undefined;
    if (hiddenLanes.current.size >= 128) { console.warn('board.lane_dismiss.refused', { run_id: runId, standing_agent_id: agentId, ...identity, cause: 'memory_bound' }); announce('Dismissal limit reached. Restore a lane before dismissing another.', 'alert'); return; }
    console.info('board.lane_dismiss.requested', { run_id: runId, standing_agent_id: agentId, ...identity });
    const flightToken = capturedLifecycle;
    flight.current = { key, token: flightToken }; setVersion((value) => value + 1);
    void client.queryDAG({ run_id: runId, limit: 32 }).then((fresh) => {
      const observed = agentFor(fresh.agents, agentId);
      const currentTime = Date.parse(fresh.generated_at);
      if (!mounted.current || flight.current?.token !== flightToken || capturedLifecycle !== lifecycle.current || capturedScope !== scope.current
        || selectedRun.current !== runId || fresh.run?.run_id !== runId || !observed?.dismissal?.allowed
        || !observed.dismissal.activity_token || !Number.isFinite(currentTime)) throw new Error('The lane changed before dismissal was admitted.');
      const keyNow = laneKey(runId, agentId);
      if (hiddenLanes.current.size >= 128) throw new Error('Dismissal limit reached. Restore a lane before dismissing another.');
      hiddenLanes.current.set(keyNow, { runId, agentId, token: observed.dismissal.activity_token });
      selectedSnapshotTime.current.set(runId, currentTime);
      console.info('board.lane_dismiss.applied', { run_id: runId, standing_agent_id: agentId, ...identity, activity_token: observed.dismissal.activity_token, generated_at: fresh.generated_at });
      setVersion((value) => value + 1);
      announce(`Dismissed ${observed.display_name || agentId} from this Board view.`);
      requestAnimationFrame(() => { if (mounted.current && lifecycle.current === capturedLifecycle && scope.current === capturedScope && selectedRun.current === runId) restoreButtonRef.current?.focus({ preventScroll: true }); });
    }).catch((cause) => {
      console.warn('board.lane_dismiss.refused', { run_id: runId, standing_agent_id: agentId, ...identity, cause: cause instanceof Error ? cause.message : 'unavailable' });
      if (mounted.current && capturedLifecycle === lifecycle.current && capturedScope === scope.current) announce(cause instanceof Error ? cause.message : 'The lane could not be dismissed.', 'alert');
    }).finally(() => { if (flight.current?.token === flightToken) flight.current = null; if (mounted.current) setVersion((value) => value + 1); });
  }, [announce, client, endpoint]);

  useEffect(() => {
    const runId = plane.selectedRunId;
    const snapshot = plane.snapshot;
    if (!runId || snapshot?.run?.run_id !== runId || !snapshot.generated_at) return;
    const observedAt = Date.parse(snapshot.generated_at);
    if (!Number.isFinite(observedAt)) return;
    const prior = selectedSnapshotTime.current.get(runId) ?? 0;
    if (observedAt <= prior) return;
    selectedSnapshotTime.current.set(runId, observedAt);
    let changed = false;
    for (const [key, entry] of hiddenLanes.current) {
      if (entry.runId !== runId) continue;
      const agent = agentFor(snapshot.agents, entry.agentId);
      if (!agent) { hiddenLanes.current.delete(key); console.info('board.lane_dismiss.auto_revealed', { run_id: runId, standing_agent_id: entry.agentId, cause: 'agent_absent', generated_at: snapshot.generated_at }); changed = true; continue; }
      if (agent.dismissal?.allowed !== true || agent.dismissal.activity_token !== entry.token) { hiddenLanes.current.delete(key); console.info('board.lane_dismiss.auto_revealed', { run_id: runId, standing_agent_id: entry.agentId, activity_token: agent.dismissal?.activity_token, generated_at: snapshot.generated_at, cause: agent.dismissal?.reason ?? 'metadata_absent' }); changed = true; }
    }
    if (changed) { setVersion((value) => value + 1); announce('New or unsettled work is visible again on this Board.', 'status'); }
    if (![...hiddenLanes.current.values()].some((entry) => entry.runId === runId)) selectedSnapshotTime.current.delete(runId);
  }, [announce, plane.selectedRunId, plane.snapshot]);

  const restore = useCallback(() => {
    const runId = selectedRun.current;
    if (!runId || flight.current !== null) return;
    const capturedLifecycle = lifecycle.current;
    const capturedScope = scope.current;
    let restored = 0;
    for (const [key, entry] of hiddenLanes.current) if (entry.runId === runId) { hiddenLanes.current.delete(key); restored += 1; }
    if (restored) selectedSnapshotTime.current.delete(runId);
    if (restored) { console.info('board.lane_dismiss.restored', { run_id: runId, ...(endpoint ? { endpoint_id: endpoint.endpoint_id, endpoint_generation: endpoint.endpoint_generation, principal_id: endpoint.principal_id } : {}), count: restored }); setVersion((value) => value + 1); announce(`Restored ${restored} dismissed Board lane${restored === 1 ? '' : 's'}.`); }
    else announce('There are no dismissed lanes for the selected run.');
    requestAnimationFrame(() => { if (mounted.current && lifecycle.current === capturedLifecycle && scope.current === capturedScope && selectedRun.current === runId) restoreButtonRef.current?.focus({ preventScroll: true }); });
  }, [announce, endpoint]);

  const hiddenCount = [...hiddenLanes.current.values()].filter((entry) => entry.runId === plane.selectedRunId).length;
  void version;
  return { hidden, dismiss, pending: flight.current !== null, restoring: false, dismissing: (agentId) => flight.current?.key === laneKey(plane.selectedRunId, agentId), restore,
    hiddenCount, restoreButtonRef, notice };
}
