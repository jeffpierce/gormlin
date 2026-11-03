import type { TeamsRuntimeObservation } from '../bridge/teamsClient';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor, type StateKind } from '../state-vocab';
import { teamsTime } from './teamsTime';

const stamp = (value: string) => <time dateTime={value} title={value}>{teamsTime(value) ?? value}</time>;
// registration.state is the seam.PresenceState wire value (registered/withdrawn/
// expired_unobserved); operation.state is TeamsActiveWorkState. Neither glyph choice
// asserts more than the host observed: 'expired_unobserved' is a lease that ran out, so it reads as 'stale'
// (the comment on PresenceState: "Expired is derived by the reader ... never
// treated as offline or as takeover proof"), and 'cancelling' reads as 'pending'
// to match TeamsStream's own eventState mapping for 'cancel_requested'.
const leaseState = (state: string): StateKind => state === 'registered' ? 'healthy' : state === 'withdrawn' ? 'cancelled' : 'stale';
const workState = (state: string): StateKind => state === 'running' ? 'running' : state === 'operator_wait' ? 'holding' : 'pending';

export function TeamsRuntimeDetails({ runtime }: { readonly runtime?: TeamsRuntimeObservation }) {
  if (runtime === undefined) return <p className="teamsSurface__muted">Runtime: no current host observation.</p>;
  const registration = runtime.registration;
  const activity = runtime.activity;
  return <div>
    <p><strong>{runtime.scope === 'this_host' ? 'On this host' : `Runtime scope: ${runtime.scope}`}</strong></p>
    {registration ? <>
      <p>Assigned agent <code>{registration.standing_agent_id}</code></p>
      <p>Conversation <code>{registration.conversation_id}</code></p>
      <p>Endpoint <code>{registration.endpoint.endpoint_id}</code></p>
      <p><StatusIndicator state={stateFor(leaseState(registration.state))} showWord={false} /> Lease {registration.state} · expires {stamp(registration.expires_at)}</p>
      <p>Observed {stamp(registration.observed_at)}</p>
    </> : <p className="teamsSurface__muted">Registration: no active lease was observed.</p>}
    {!activity || !activity.available ? <p className="teamsSurface__muted">Active work: host activity is unavailable.</p> : activity.operations.length === 0 && (activity.closing || activity.truncated) ? <p className="teamsSurface__muted">Active work: not fully reported; the host was closing or the bounded observation was incomplete.</p> : activity.operations.length === 0 ? <p className="teamsSurface__muted">Active work: none observed across this agent&apos;s conversations.</p> : <>
      <p>Active work across this agent&apos;s conversations</p>
      <ul>{activity.operations.map((operation) => <li key={operation.operation_id}><StatusIndicator state={stateFor(workState(operation.state))} showWord={false} /> <code>{operation.operation_id}</code> · {operation.state} · conversation <code>{operation.conversation_id}</code> · attempt {operation.attempt_id ? <code>{operation.attempt_id}</code> : 'not observed'} · config {String(operation.config_revision)}</li>)}</ul>
      {activity.truncated && <p className="teamsSurface__muted">More active operations exist; this host returned the first bounded page.</p>}
    </>}
    {runtime.observed_at && <p className="teamsSurface__muted">Runtime observed {stamp(runtime.observed_at)}</p>}
  </div>;
}
