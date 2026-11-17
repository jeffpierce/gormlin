import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { HeartbeatSchedule } from '../bridge/generated/heartbeat.gen';
import { adminErrorText } from './adminErrorText';

/** Pause all / Resume all across every agent's schedules (e.g. a vacation).
 * Each schedule's own enabled flag stays the only authority; Resume all
 * re-enables only schedules that Pause all paused. N is read from the host. */
const message = (cause: unknown): string => adminErrorText(cause, 'The host did not answer.');

export function HeartbeatPauseAll({ client, version, onChanged }: { readonly client: HostClient; readonly version: unknown; readonly onChanged: () => void }) {
  const [all, setAll] = useState<readonly HeartbeatSchedule[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<string | null>(null);
  const live = useRef(true);
  useEffect(() => { live.current = true; return () => { live.current = false; }; }, []);
  const read = useCallback(async () => {
    // A failed count read keeps the last counts; the heartbeat panel's own read logs the failure.
    try { const next = await client.heartbeatList(); if (live.current) setAll(next); } catch { /* not drawn */ }
  }, [client]);
  useEffect(() => { void read(); }, [read, version]);
  const pausable = all?.filter((s) => s.enabled).length ?? 0;
  const resumable = all?.filter((s) => !s.enabled && s.paused_by === 'pause_all').length ?? 0;
  const run = async (kind: 'pause' | 'resume') => {
    setBusy(true); setNote(null);
    try {
      const result = await (kind === 'pause' ? client.heartbeatPauseAll() : client.heartbeatResumeAll());
      if (live.current) setNote(`${kind === 'pause' ? 'Paused' : 'Resumed'} ${result.changed} schedule${result.changed === 1 ? '' : 's'}.`);
      await read(); onChanged();
    } catch (cause) { if (live.current) setNote(`${kind === 'pause' ? 'Pause all' : 'Resume all'} failed: ${message(cause)}`); }
    finally { if (live.current) setBusy(false); }
  };
  const why = (n: number, none: string) => all !== null && n === 0 ? none : undefined;
  return <div className="heartbeat__actions" aria-label="All schedules">
    <button type="button" disabled={busy || pausable === 0} title={why(pausable, 'No enabled schedules to pause.')} onClick={() => void run('pause')}>Pause all ({pausable})</button>
    <button type="button" disabled={busy || resumable === 0} title={why(resumable, 'No schedules were paused by Pause all.')} onClick={() => void run('resume')}>Resume all ({resumable})</button>
    {all !== null && pausable === 0 && <small>No enabled schedules to pause.</small>}
    {all !== null && resumable === 0 && <small>No schedules were paused by Pause all.</small>}
    {note && <small role="status">{note}</small>}
  </div>;
}
