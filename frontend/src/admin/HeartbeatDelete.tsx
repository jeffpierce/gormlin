import { useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { HeartbeatSchedule } from '../bridge/generated/heartbeat.gen';

const message = (cause: unknown): string => cause instanceof Error ? cause.message : 'The host did not answer.';

/** Delete one schedule, after an explicit confirm. Pausing keeps the schedule;
 * deleting frees its slot toward the 128-schedule cap. Work already admitted
 * for it is unchanged. A typed failure stays on screen until the next attempt. */
export function HeartbeatDelete({ client, schedule, disabled, onDeleted }: { readonly client: HostClient; readonly schedule: HeartbeatSchedule; readonly disabled: boolean; readonly onDeleted: () => void }) {
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const remove = async () => {
    setBusy(true); setFailure(null);
    try { await client.heartbeatDelete({ command_id: crypto.randomUUID(), schedule_id: schedule.schedule_id, expected_revision: schedule.revision }); setConfirming(false); onDeleted(); }
    catch (cause) { setFailure(`Delete failed: ${message(cause)}`); }
    finally { setBusy(false); }
  };
  return <>
    {confirming
      ? <><button type="button" disabled={busy} onClick={() => void remove()}>Confirm delete heartbeat</button><button type="button" disabled={busy} onClick={() => { setConfirming(false); setFailure(null); }}>Keep heartbeat</button></>
      : <button type="button" disabled={disabled} onClick={() => setConfirming(true)}>Delete heartbeat</button>}
    {failure && <small role="alert" className="heartbeat__error">{failure}</small>}
  </>;
}
