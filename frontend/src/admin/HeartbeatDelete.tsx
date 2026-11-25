import { useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { HeartbeatSchedule } from '../bridge/generated/heartbeat.gen';
import { adminErrorText } from './adminErrorText';
import { errorCodeOf, reportConfigItemSave } from './configItemSaveEvent';

/** Delete one schedule, after an explicit confirm. Pausing keeps the schedule;
 * deleting frees its slot toward the 128-schedule cap. Work already admitted
 * for it is unchanged. Deleting one already gone succeeds. A typed failure stays on screen until the next attempt. */
export function HeartbeatDelete({ client, schedule, disabled, onDeleted }: { readonly client: HostClient; readonly schedule: HeartbeatSchedule; readonly disabled: boolean; readonly onDeleted: () => void }) {
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);
  const remove = async () => {
    setBusy(true); setFailure(null);
    const commandId = crypto.randomUUID(); const startedAt = performance.now();
    const save = { kind: 'schedule', op: 'remove', itemId: schedule.schedule_id, commandId, startedAt } as const;
    try {
      await client.heartbeatDelete({ command_id: commandId, schedule_id: schedule.schedule_id });
      reportConfigItemSave(client, { ...save, outcome: 'applied' });
      setConfirming(false); onDeleted();
    } catch (cause) {
      reportConfigItemSave(client, { ...save, outcome: 'failed', errorCode: errorCodeOf(cause), cause: adminErrorText(cause, 'no answer') });
      setFailure(`Delete failed: ${adminErrorText(cause, 'The host did not answer.')}`);
    }
    finally { setBusy(false); }
  };
  return <>
    {confirming
      ? <><button type="button" disabled={busy} onClick={() => void remove()}>Confirm delete heartbeat</button><button type="button" disabled={busy} onClick={() => { setConfirming(false); setFailure(null); }}>Keep heartbeat</button></>
      : <button type="button" disabled={disabled} onClick={() => setConfirming(true)}>Delete heartbeat</button>}
    {failure && <small role="alert" className="heartbeat__error">{failure}</small>}
  </>;
}
