import type { ControlPlane } from './useControlPlane';
import './controlPlane.css';
import './controlPlaneObservation.css';

export function ControlPlaneStatus({ plane }: { plane: ControlPlane }) {
  if (!plane.error && !plane.stopError && !plane.uncertainStop) return null;
  return <div className="controlPlaneStatus">
    {plane.error && <><p role="alert">Run view is stale: {plane.error} Fresh controls are unavailable until a successful refresh.</p><button type="button" disabled={plane.loading} onClick={() => { void plane.refresh(); }}>{plane.loading ? 'Refreshing…' : 'Refresh runs'}</button></>}
    {plane.stopError && <p role="alert">Stop: {plane.stopError}</p>}
    {plane.uncertainStop && <div role="status">
      <p>The Stop reply is unknown for run <code>{plane.uncertainStop.run_id}</code>. Check the original command before trying another Stop.</p>
      <button disabled={plane.stopPending} onClick={plane.recoverStop}>Check original Stop command</button>
    </div>}
  </div>;
}

/** Read details remain available without adding an always-visible status bar. */
export function ControlPlaneObservation({ plane }: { plane: ControlPlane }) {
  return <details className="controlPlaneObservation"><summary>Run details</summary><ControlPlaneObservationBody plane={plane} /></details>;
}

export function ControlPlaneObservationBody({ plane }: { plane: ControlPlane }) {
  const snapshot = plane.snapshot;
  return <div className="controlPlaneObservation__body">
      <p>{snapshot ? `Observed ${new Date(snapshot.generated_at).toLocaleTimeString()} · Job revision ${snapshot.revision}` : 'No run observation yet.'}</p>
      <button type="button" disabled={plane.loading} onClick={() => { void plane.refresh(); }}>{plane.loading ? 'Refreshing…' : 'Refresh runs'}</button>
      {plane.stopReceipt && <>
        <p>Stop requested · {plane.stopReceipt.replayed ? 'original receipt recovered' : 'host receipt saved'}</p>
        <p>The run admission fence is saved. Each task still shows its observed outcome.</p>
        <dl><dt>Run</dt><dd>{plane.stopReceipt.run_id}</dd><dt>Command</dt><dd>{plane.stopReceipt.command_id}</dd><dt>Receipt</dt><dd>{plane.stopReceipt.receipt_id}</dd></dl>
      </>}
  </div>;
}
