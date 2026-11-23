import type { ControlPlane } from './useControlPlane';
import { controlDispositionText } from './controlDisposition';
import './controlPlane.css';
import './controlPlaneObservation.css';

/** A Stop the person asked for that the host refused, or what it answered when it was a repeat (already stopping,
 * already stopped). What an accepted Stop did is seen by the work stopping; a
 * failed run read is not drawn: the last good runs stay, the read repeats on the next push, and the failure goes to
 * the diagnostics log (useControlPlane). */
export function ControlPlaneStatus({ plane }: { plane: ControlPlane }) {
  if (plane.stopError) return <div className="controlPlaneStatus"><p role="alert">Stop: {plane.stopError}</p></div>;
  if (!plane.stopReceipt || plane.stopReceipt.disposition === 'stop_requested') return null;
  return <div className="controlPlaneStatus"><p role="status">{controlDispositionText(plane.stopReceipt.disposition)}</p></div>;
}

/** Nothing about the run read itself is shown: when it was observed and a manual refresh are the host's bookkeeping,
 * and the read follows its push. Kept so the surfaces that place it need no change. */
export function ControlPlaneObservation(_props: { plane: ControlPlane }) {
  return null;
}

export function ControlPlaneObservationBody(_props: { plane: ControlPlane }) {
  return null;
}
