import { CodedMessage } from '../shell/CodedMessage';
import { useCallback, useLayoutEffect, useRef, useState, type Dispatch, type SetStateAction } from 'react';
import { createPushedReadController, ReadInvalidated, type PushedReadController } from '../bridge/stateTopic';
import type { RecoveryContext } from '../bridge/reconnectController';
import { usePaneRecoveryReader } from '../shell/paneRecovery';
import type { HostClient } from '../bridge/client';
import type { DAGMutation, DAGRunSnapshot, DAGRunStopCommand, DAGRunSummary } from '../bridge/generated/dag.gen';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';

type RequestState = 'idle' | 'captured' | 'pending' | 'accepted' | 'refused' | 'unanswered';
type FailureInfo = { readonly code: string; readonly message: string; readonly unanswered: boolean };

/** Same run-state vocabulary mapping DAGRuns.tsx uses; kept local since this
 * panel reads DAGRunSnapshot.state independently of the DAGRuns query. */
function runStateIndicator(value: DAGRunSnapshot['state']) {
  if (value === 'running') return stateFor('running');
  if (value === 'completed') return stateFor('completed');
  if (value === 'failed') return stateFor('failed');
  if (value === 'cancelled') return stateFor('cancelled');
  if (value === 'held') return stateFor('holding');
  if (value === 'interrupted') return stateFor('interrupted');
  return stateFor('pending');
}

const definitiveCodes = new Set([
  'ERR-DAG-CONFLICT', 'ERR-DAG-INVALID', 'ERR-DAG-HELD', 'ERR-GENERATION-STALE',
  'ERR-ATTACHMENT-STALE', 'ERR-CONVERSATION-MISSING', 'ERR-CONVERSATION-ACTION-CONFLICT',
]);
const terminalStates = new Set(['completed', 'failed', 'cancelled']);

function failureInfo(error: unknown): FailureInfo {
  const value = typeof error === 'object' && error !== null ? error as { code?: unknown; message?: unknown } : {};
  const code = typeof value.code === 'string' && value.code ? value.code : '';
  const message = typeof value.message === 'string' && value.message ? value.message : 'The host did not return a typed Stop result.';
  return { code, message, unanswered: !definitiveCodes.has(code) };
}

function runLabel(run: DAGRunSummary): string {
  return `${run.title} · ${run.run_id.slice(0, 12)} · rev ${run.revision} · ${run.state}`;
}

function captureReason(run: DAGRunSnapshot | null, selectedRunID: string, loading: boolean, loadError: string | null): string | null {
  if (loading) return 'Wait for the selected-run observation to finish.';
  if (loadError) return 'Capture is unavailable while the selected-run observation is stale.';
  if (!run || !selectedRunID || run.run_id !== selectedRunID) return 'Capture requires a full observation of the selected run.';
  if (terminalStates.has(run.state)) return 'Capture requires a nonterminal run.';
  if (run.stop_requested) return 'Capture requires a run without an existing Stop fence.';
  if (!Number.isSafeInteger(run.revision) || run.revision < 1) return 'Capture requires a positive observed run revision.';
  return null;
}

export interface DAGStopDiagnosticsProps { readonly client: HostClient; readonly visible?: boolean }

/** Advanced same-host Stop inspection. The command is frozen from a real query and never rebased. */
export function DAGStopDiagnostics({ client, visible = true }: DAGStopDiagnosticsProps) {
  const [open, setOpen] = useState(false);
  const [runs, setRuns] = useState<readonly DAGRunSummary[]>([]);
  const [selectedRunID, setSelectedRunID] = useState('');
  const [currentRun, setCurrentRun] = useState<DAGRunSnapshot | null>(null);
  const [observedAt, setObservedAt] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [captureError, setCaptureError] = useState<string | null>(null);
  const [captured, setCaptured] = useState<DAGRunStopCommand | null>(null);
  const [capturedAt, setCapturedAt] = useState<string | null>(null);
  const [requestState, setRequestState] = useState<RequestState>('idle');
  const [requestError, setRequestError] = useState<FailureInfo | null>(null);
  const [receipt, setReceipt] = useState<DAGMutation | null>(null);
  const [replayCommand, setReplayCommand] = useState<DAGRunStopCommand | null>(null);
  const generation = useRef(0);
  const commandOwner = useRef<{ client: HostClient; command: DAGRunStopCommand; state: RequestState } | null>(null);
  // Command authority survives presentation changes, but never a client replacement.
  useLayoutEffect(() => {
    commandOwner.current = null;
    setCaptured(null); setCapturedAt(null); setReplayCommand(null);
    setRequestState('idle'); setRequestError(null); setReceipt(null);
    return () => { commandOwner.current = null; };
  }, [client]);
  const selected = useRef(selectedRunID);
  const owner = useRef({ client, active: visible && open });
  const controller = useRef<PushedReadController | null>(null);
  // Layout fences precede registration and initial reads; no remount or draft reset.
  useLayoutEffect(() => {
    owner.current = { client, active: visible && open };
    generation.current++;
    const current = createPushedReadController(client, 'dag', async guard => {
      const admitted = generation.current;
      const valid = () => guard.isCurrent() && admitted === generation.current;
      const apply = <T,>(setter: Dispatch<SetStateAction<T>>, value: NoInfer<T>) => {
        if (valid()) setter(previous => valid() ? value : previous);
      };
      let cause = 'read-failed';
      apply(setLoading, true); apply(setLoadError, null);
      try {
        guard.check();
        let target = selected.current;
        const list = await client.queryDAG({ limit: 32 });
        guard.check();
        apply(setRuns, list.runs);
        // A retained target may lie outside the bounded list: query it exactly.
        if (!target) target = list.runs[0]?.run_id ?? '';
        if (!target) { cause = 'target-missing'; throw new Error('Choose a run before inspecting Stop. No run target was returned.'); }
        const detail = await client.queryDAG({ run_id: target });
        guard.check();
        if (!detail.run || detail.run.run_id !== target || !Number.isSafeInteger(detail.run.revision) || detail.run.revision < 1) {
          cause = 'target-unqualified';
          throw new Error('The selected run is missing or unqualified. Choose a run or retry the exact target.');
        }
        // Automatic initial selection is part of this awaited read, not another effect.
        if (!selected.current) selected.current = target;
        apply(setSelectedRunID, target);
        apply(setCurrentRun, detail.run); apply(setObservedAt, detail.generated_at);
        console.info('host.pane.read', { reader: 'admin.stop-diagnostics', epoch: guard.epoch, cause: 'observed' });
      } catch (error) {
        apply(setCurrentRun, null); apply(setObservedAt, null);
        apply(setLoadError, failureInfo(error).message);
        console.warn('host.pane.read', { reader: 'admin.stop-diagnostics', epoch: guard.epoch,
          cause: error instanceof ReadInvalidated ? 'superseded' : cause });
        throw error;
      } finally { apply(setLoading, false); }
    }, { initialRead: false, isCurrent: () => owner.current.client === client && owner.current.active });
    controller.current = current;
    if (visible && open) void current.refresh().catch(() => undefined);
    return () => { generation.current++; current.dispose(); if (controller.current === current) controller.current = null; };
  }, [client, visible, open]);

  const refresh = useCallback(async (_includeRuns?: boolean) => {
    if (!controller.current) throw new ReadInvalidated();
    await controller.current.refresh();
  }, []);
  const recover = useCallback(async (epoch: number, context: RecoveryContext) => {
    if (epoch !== context.epoch || !controller.current) throw new ReadInvalidated();
    await controller.current.refresh(context);
  }, []);
  const invalidate = useCallback(() => { generation.current++; controller.current?.invalidate(); }, []);
  usePaneRecoveryReader({ id: 'admin.stop-diagnostics', refresh: recover, invalidate, visible: visible && open });
  const ordinaryRefresh = useCallback((includeRuns = true) => { void refresh(includeRuns).catch(() => undefined); }, [refresh]);
  const toggle = useCallback(() => { invalidate(); setOpen(value => !value); }, [invalidate]);

  const currentCaptureReason = captureReason(currentRun, selectedRunID, loading, loadError);
  const requestLocked = requestState === 'pending' || requestState === 'unanswered';
  const captureDisabled = loading || requestLocked || currentCaptureReason !== null;
  const capture = useCallback(() => {
    if (captureDisabled || commandOwner.current?.state === 'pending' || commandOwner.current?.state === 'unanswered') return;
    const reason = captureReason(currentRun, selectedRunID, loading, loadError);
    if (reason) { setCaptureError(reason); return; }
    if (!currentRun) return;
    setCaptureError(null); setRequestError(null); setReceipt(null); setReplayCommand(null);
    const command: DAGRunStopCommand = Object.freeze({ command_id: crypto.randomUUID(), action: 'stop_run', run_id: currentRun.run_id, expected_run_revision: currentRun.revision });
    commandOwner.current = { client, command, state: 'captured' };
    setCaptured(command);
    setCapturedAt(new Date().toISOString()); setRequestState('captured');
  }, [captureDisabled, client, currentRun, loadError, loading, selectedRunID]);

  const submit = useCallback(async (command: DAGRunStopCommand) => {
    const previous = commandOwner.current;
    if (!previous || previous.client !== client || previous.command !== command ||
      (previous.state !== 'captured' && previous.state !== 'unanswered')) return;
    const attempt = { client, command, state: 'pending' as RequestState };
    commandOwner.current = attempt;
    // Retain this identity after settlement so deferred React updaters remain valid.
    const valid = () => commandOwner.current === attempt;
    const apply = <T,>(setter: Dispatch<SetStateAction<T>>, value: NoInfer<T>) => {
      if (valid()) setter(previous => valid() ? value : previous);
    };
    setReplayCommand(command); setRequestState('pending'); setRequestError(null);
    try {
      const next = await client.stopDAGRun(command);
      if (valid()) attempt.state = 'accepted';
      apply(setReceipt, next); apply(setReplayCommand, null); apply(setRequestState, 'accepted');
    } catch (error: unknown) {
      const info = failureInfo(error);
      if (valid()) attempt.state = info.unanswered ? 'unanswered' : 'refused';
      apply(setRequestError, info);
      apply(setRequestState, info.unanswered ? 'unanswered' : 'refused');
      apply(setReplayCommand, info.unanswered ? command : null);
    } finally {
      if (valid() && owner.current.client === client && owner.current.active) ordinaryRefresh(false);
    }
  }, [client, ordinaryRefresh]);

  const requestStop = useCallback(() => { if (captured && requestState === 'captured') void submit(captured); }, [captured, requestState, submit]);
  const replayStop = useCallback(() => { if (replayCommand) void submit(replayCommand); }, [replayCommand, submit]);

  return <section className="dagStopDiagnostics" aria-label="Advanced job Stop inspection">
    <button type="button" aria-expanded={open} aria-controls="dag-stop-diagnostics-body" onClick={toggle}>
      {open ? 'Hide advanced Stop inspection' : 'Show advanced Stop inspection'}
    </button>
    {visible && open && <div id="dag-stop-diagnostics-body" className="dagStopDiagnostics__body">
      <p>Capture freezes the observed run revision. Requests and replay use that exact command; this panel never rebases a refusal.</p>
      <div className="dagStopDiagnostics__toolbar">
        <button type="button" onClick={() => { ordinaryRefresh(true); }} disabled={loading || requestLocked}>{loading ? 'Refreshing…' : 'Refresh run list'}</button>
        <label>Selected run <select value={selectedRunID} onChange={(event) => { const id = event.target.value; invalidate(); selected.current = id; setCurrentRun(null); setObservedAt(null); setLoadError(null); setSelectedRunID(id); ordinaryRefresh(); }} disabled={loading || requestLocked}>
          <option value="">Choose a run</option>
          {runs.map((run) => <option key={run.run_id} value={run.run_id}>{runLabel(run)}</option>)}
        </select></label>
        <button type="button" onClick={() => { ordinaryRefresh(false); }} disabled={loading || !selectedRunID}>{loading ? 'Refreshing…' : 'Refresh selected run'}</button>
      </div>
      {loadError && <p role="alert">Run observation failed: {loadError}</p>}
      {currentRun && <div className="dagStopDiagnostics__observation">
        <h3>{currentRun.title}</h3>
        <p>Observed {observedAt ? new Date(observedAt).toLocaleString() : 'without a timestamp'} · run <code>{currentRun.run_id}</code></p>
        <dl><dt>State</dt><dd><StatusIndicator state={runStateIndicator(currentRun.state)} /></dd><dt>Revision</dt><dd>{currentRun.revision}</dd><dt>Stop fence</dt><dd>{currentRun.stop_requested ? 'requested' : 'not requested'}</dd><dt>Tasks</dt><dd>{currentRun.tasks.length}</dd></dl>
      </div>}
      <div className="dagStopDiagnostics__capture">
        <button type="button" onClick={capture} disabled={captureDisabled}>{captured ? 'Replace captured request' : 'Capture observed Stop request'}</button>
        {currentCaptureReason && !loading && <p role="status">{currentCaptureReason}</p>}
        {captureError && <p role="alert"><CodedMessage text={captureError} /></p>}
        {captured && <dl><dt>Frozen command</dt><dd><code>{captured.command_id}</code></dd><dt>Frozen run</dt><dd><code>{captured.run_id}</code></dd><dt>Frozen revision</dt><dd>{captured.expected_run_revision}</dd><dt>Captured</dt><dd>{capturedAt ? new Date(capturedAt).toLocaleString() : 'not captured'}</dd></dl>}
        {captured && currentRun && captured.run_id === currentRun.run_id && captured.expected_run_revision !== currentRun.revision && <p role="status">The current observation is revision {currentRun.revision}; the captured request remains revision {captured.expected_run_revision}.</p>}
      </div>
      {captured && <div className="dagStopDiagnostics__request">
        <button type="button" onClick={requestStop} disabled={requestState !== 'captured'}>Request Stop at captured revision</button>
        {replayCommand && <button type="button" onClick={replayStop} disabled={requestState !== 'unanswered'}>Check original Stop command</button>}
        <p>Request state: <strong>{requestState}</strong>{requestState === 'unanswered' ? ' · effect and reply were not observed; replay the exact command.' : ''}</p>
        {requestError && <p role="alert">Stop {requestState === 'unanswered' ? 'received no reply' : 'was refused'}: {requestError.code && <code>{requestError.code}</code>} {requestError.message}</p>}
        {receipt && <dl><dt>Disposition</dt><dd>{receipt.disposition}</dd><dt>Receipt</dt><dd><code>{receipt.receipt_id}</code></dd><dt>Catalog revision</dt><dd>{receipt.revision}</dd></dl>}
      </div>}
    </div>}
  </section>;
}

export default DAGStopDiagnostics;
