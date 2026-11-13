import type { ControlPlane } from './useControlPlane';
import './controlPlane.css';
import './controlPlaneObservation.css';

/** A run's title from the current observation, for messages that name the run. */
function runTitle(plane: ControlPlane, runId: string): string {
  const snapshot = plane.snapshot;
  const title = snapshot?.run?.run_id === runId ? snapshot.run.title : snapshot?.runs.find((run) => run.run_id === runId)?.title;
  return title ? `“${title}”` : 'this run';
}

export function ControlPlaneStatus({ plane }: { plane: ControlPlane }) {
  if (!plane.error && !plane.stopError && !plane.unansweredStop) return null;
  return <div className="controlPlaneStatus">
    {plane.error && <><p role="alert">Run view is stale: {plane.error} Fresh controls are unavailable until a successful refresh.</p><button type="button" disabled={plane.loading} onClick={() => { void plane.refresh(); }}>{plane.loading ? 'Refreshing…' : 'Refresh runs'}</button></>}
    {plane.stopError && <p role="alert">Stop: {plane.stopError}</p>}
    {plane.unansweredStop && <div role="status">
      <p>The Stop reply for {runTitle(plane, plane.unansweredStop.run_id)} was not received. Check the original command before trying another Stop.</p>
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
      <p>{snapshot ? `Observed ${new Date(snapshot.generated_at).toLocaleTimeString()}` : 'No run observation yet.'}</p>
      <button type="button" disabled={plane.loading} onClick={() => { void plane.refresh(); }}>{plane.loading ? 'Refreshing…' : 'Refresh runs'}</button>
      {plane.stopReceipt && <p>Stop requested for {runTitle(plane, plane.stopReceipt.run_id)}: no new task starts, and running tasks are asked to stop. Each task keeps its observed outcome.</p>}
  </div>;
}
