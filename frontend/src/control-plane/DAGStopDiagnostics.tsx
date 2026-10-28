import { useCallback, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { DAGMutation, DAGRunSnapshot, DAGRunStopCommand, DAGRunSummary } from '../bridge/dagWire';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';

type RequestState = 'idle' | 'captured' | 'pending' | 'accepted' | 'refused' | 'uncertain';
type FailureInfo = { readonly code: string; readonly message: string; readonly uncertain: boolean };

/** Same run-state vocabulary mapping DAGRuns.tsx uses; kept local since this
 * panel reads DAGRunSnapshot.state independently of the DAGRuns query. */
function runStateIndicator(value: DAGRunSnapshot['state']) {
  if (value === 'running') return stateFor('running');
  if (value === 'completed') return stateFor('completed');
  if (value === 'failed') return stateFor('failed');
  if (value === 'cancelled') return stateFor('cancelled');
  if (value === 'held') return stateFor('holding');
  if (value === 'uncertain') return stateFor('unknown');
  return stateFor('pending');
}

const definitiveCodes = new Set([
  'ERR-DAG-CONFLICT', 'ERR-DAG-INVALID', 'ERR-DAG-HELD', 'ERR-GENERATION-STALE',
  'ERR-ATTACHMENT-STALE', 'ERR-CONVERSATION-MISSING', 'ERR-CONVERSATION-ACTION-CONFLICT',
]);
const terminalStates = new Set(['completed', 'failed', 'cancelled']);

function failureInfo(error: unknown): FailureInfo {
  const value = typeof error === 'object' && error !== null ? error as { code?: unknown; message?: unknown } : {};
  const code = typeof value.code === 'string' && value.code ? value.code : 'UNKNOWN';
  const message = typeof value.message === 'string' && value.message ? value.message : 'The host did not return a typed Stop result.';
  return { code, message, uncertain: !definitiveCodes.has(code) };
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

export interface DAGStopDiagnosticsProps { readonly client: HostClient }

/** Advanced same-host Stop inspection. The command is frozen from a real query and never rebased. */
export function DAGStopDiagnostics({ client }: DAGStopDiagnosticsProps) {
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

  const refresh = useCallback(async (includeRuns: boolean, requestedRunID?: string) => {
    const token = ++generation.current;
    setLoading(true); setLoadError(null);
    try {
      let runID = requestedRunID ?? selectedRunID;
      if (includeRuns) {
        const snapshot = await client.queryDAG({ limit: 32 });
        if (token !== generation.current) return;
        setRuns(snapshot.runs);
        if (!runID || !snapshot.runs.some((run) => run.run_id === runID)) runID = snapshot.runs[0]?.run_id ?? '';
        setSelectedRunID(runID);
      }
      if (!runID) { setCurrentRun(null); setObservedAt(new Date().toISOString()); return; }
      const detail = await client.queryDAG({ run_id: runID });
      if (token !== generation.current) return;
      setCurrentRun(detail.run ?? null); setObservedAt(detail.generated_at);
    } catch (error: unknown) {
      if (token === generation.current) {
        setCurrentRun(null); setObservedAt(null); setLoadError(failureInfo(error).message);
      }
    } finally {
      if (token === generation.current) setLoading(false);
    }
  }, [client, selectedRunID]);

  const toggle = useCallback(() => {
    if (open) setOpen(false);
    else { setOpen(true); void refresh(true); }
  }, [open, refresh]);

  const currentCaptureReason = captureReason(currentRun, selectedRunID, loading, loadError);
  const requestLocked = requestState === 'pending' || requestState === 'uncertain';
  const captureDisabled = loading || requestLocked || currentCaptureReason !== null;
  const capture = useCallback(() => {
    if (captureDisabled) return;
    const reason = captureReason(currentRun, selectedRunID, loading, loadError);
    if (reason) { setCaptureError(reason); return; }
    if (!currentRun) return;
    setCaptureError(null); setRequestError(null); setReceipt(null); setReplayCommand(null);
    setCaptured({ command_id: crypto.randomUUID(), action: 'stop_run', run_id: currentRun.run_id, expected_run_revision: currentRun.revision });
    setCapturedAt(new Date().toISOString()); setRequestState('captured');
  }, [captureDisabled, currentRun, loadError, loading, selectedRunID]);

  const submit = useCallback(async (command: DAGRunStopCommand) => {
    if (requestState === 'pending') return;
    setRequestState('pending'); setRequestError(null);
    try {
      const next = await client.stopDAGRun(command);
      setReceipt(next); setReplayCommand(command); setRequestState('accepted');
    } catch (error: unknown) {
      const info = failureInfo(error); setRequestError(info);
      setRequestState(info.uncertain ? 'uncertain' : 'refused');
      setReplayCommand(info.uncertain ? command : null);
    } finally {
      void refresh(false);
    }
  }, [client, refresh, requestState]);

  const requestStop = useCallback(() => { if (captured && requestState === 'captured') void submit(captured); }, [captured, requestState, submit]);
  const replayStop = useCallback(() => { if (replayCommand) void submit(replayCommand); }, [replayCommand, submit]);

  return <section className="dagStopDiagnostics" aria-label="Advanced job Stop inspection">
    <button type="button" aria-expanded={open} aria-controls="dag-stop-diagnostics-body" onClick={toggle}>
      {open ? 'Hide advanced Stop inspection' : 'Show advanced Stop inspection'}
    </button>
    {open && <div id="dag-stop-diagnostics-body" className="dagStopDiagnostics__body">
      <p>Capture freezes the observed run revision. Requests and replay use that exact command; this panel never rebases a refusal.</p>
      <div className="dagStopDiagnostics__toolbar">
        <button type="button" onClick={() => { void refresh(true); }} disabled={loading || requestLocked}>{loading ? 'Refreshing…' : 'Refresh run list'}</button>
        <label>Selected run <select value={selectedRunID} onChange={(event) => { const id = event.target.value; setCurrentRun(null); setObservedAt(null); setLoadError(null); setSelectedRunID(id); if (id) void refresh(false, id); }} disabled={loading || requestLocked}>
          <option value="">Choose a run</option>
          {runs.map((run) => <option key={run.run_id} value={run.run_id}>{runLabel(run)}</option>)}
        </select></label>
        <button type="button" onClick={() => { void refresh(false); }} disabled={loading || !selectedRunID}>{loading ? 'Refreshing…' : 'Refresh selected run'}</button>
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
        {captureError && <p role="alert">{captureError}</p>}
        {captured && <dl><dt>Frozen command</dt><dd><code>{captured.command_id}</code></dd><dt>Frozen run</dt><dd><code>{captured.run_id}</code></dd><dt>Frozen revision</dt><dd>{captured.expected_run_revision}</dd><dt>Captured</dt><dd>{capturedAt ? new Date(capturedAt).toLocaleString() : 'unknown'}</dd></dl>}
        {captured && currentRun && captured.run_id === currentRun.run_id && captured.expected_run_revision !== currentRun.revision && <p role="status">The current observation is revision {currentRun.revision}; the captured request remains revision {captured.expected_run_revision}.</p>}
      </div>
      {captured && <div className="dagStopDiagnostics__request">
        <button type="button" onClick={requestStop} disabled={requestState !== 'captured'}>Request Stop at captured revision</button>
        {replayCommand && <button type="button" onClick={replayStop} disabled={requestState === 'pending'}>Check original Stop command</button>}
        <p>Request state: <strong>{requestState}</strong>{requestState === 'uncertain' ? ' · effect and reply are unknown; replay the exact command.' : ''}</p>
        {requestError && <p role="alert">Stop {requestState === 'uncertain' ? 'reply is uncertain' : 'was refused'}: <code>{requestError.code}</code> {requestError.message}</p>}
        {receipt && <dl><dt>Disposition</dt><dd>{receipt.disposition}</dd><dt>Receipt</dt><dd><code>{receipt.receipt_id}</code></dd><dt>Catalog revision</dt><dd>{receipt.revision}</dd></dl>}
      </div>}
    </div>}
  </section>;
}

export default DAGStopDiagnostics;
