import type { ControlPlane } from './useControlPlane';
import './controlPlane.css';
import './controlPlaneObservation.css';

/** A run's title from the current observation, for messages that name the run. */
function runTitle(plane: ControlPlane, runId: string): string {
  const snapshot = plane.snapshot;
  const title = snapshot?.run?.run_id === runId ? snapshot.run.title : snapshot?.runs.find((run) => run.run_id === runId)?.title;
  return title ? `“${title}”` : 'this run';
}

/** What the person's own Stop came to. A failed run read is not drawn: the last good runs stay, the read repeats on
 * the next push, and the failure goes to the diagnostics log (useControlPlane). */
export function ControlPlaneStatus({ plane }: { plane: ControlPlane }) {
  if (!plane.stopError && !plane.unansweredStop) return null;
  return <div className="controlPlaneStatus">
    {plane.stopError && <p role="alert">Stop: {plane.stopError}</p>}
    {plane.unansweredStop && <div role="status">
      <p>The Stop reply for {runTitle(plane, plane.unansweredStop.run_id)} was not received. Check the original command before trying another Stop.</p>
      <button disabled={plane.stopPending} onClick={plane.recoverStop}>Check original Stop command</button>
    </div>}
  </div>;
}

/** Nothing about the run read itself is shown: when it was observed and a manual refresh are the host's bookkeeping,
 * and the read follows its push. Kept so the surfaces that place it need no change. */
export function ControlPlaneObservation(_props: { plane: ControlPlane }) {
  return null;
}

export function ControlPlaneObservationBody(_props: { plane: ControlPlane }) {
  return null;
}
