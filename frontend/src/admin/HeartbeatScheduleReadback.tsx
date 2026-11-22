import type { HeartbeatSchedule } from '../bridge/generated/heartbeat.gen';
import { listeningLine } from './heartbeatListening';

export function HeartbeatScheduleHeader() {
  return <header><h3>Heartbeats</h3><p title="The schedule stays with its agent and conversation; each run uses the conversation's current model and account selection.">A recurring instruction for this agent. Each run uses the conversation's current model and account.</p></header>;
}

const when = (v: string) => new Date(v).toLocaleString();
// A trigger schedule nobody has made due carries Go's zero time ("not due").
const notDue = (v: string | undefined) => !v || new Date(v).getUTCFullYear() <= 1;

/** When a schedule runs next; for a trigger schedule also whether Gormlin is listening and when it last fired. */
export function HeartbeatScheduleTiming({ schedule: s }: { readonly schedule: HeartbeatSchedule }) {
  const due = <p>{!s.enabled ? 'Saved due time' : 'Next due'}: {when(s.next_due_at)}</p>;
  if (!s.trigger) return due;
  const listening = listeningLine(s);
  return <>
    {!notDue(s.next_due_at) && due}
    {listening && <p>{listening}</p>}
    <p>{s.last_fired_at && !notDue(s.last_fired_at) ? `Last fired: ${when(s.last_fired_at)}` : 'Has not fired yet'}</p>
  </>;
}
