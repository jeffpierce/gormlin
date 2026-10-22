import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';

/** The host's cron master switch (Admin > General > Cron). Heartbeats are
 * saved while it is off, but the host claims no occurrence until it is on. */
export interface CronSchedulerState {
  readonly enabled: boolean | null;
  readonly busy: boolean;
  readonly error: string | null;
  readonly status: string | null;
  readonly enable: () => Promise<void>;
}

const text = (cause: unknown) => cause instanceof Error ? cause.message : 'The host could not read the cron scheduler setting.';

export function useCronScheduler(client: HostClient): CronSchedulerState {
  const [enabled, setEnabled] = useState<boolean | null>(null);
  const [revision, setRevision] = useState<number | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState<string | null>(null);
  const live = useRef(true);
  const read = useCallback(async () => {
    try {
      const config = await client.readConfig();
      if (!live.current) return;
      setEnabled(config.general.cron_enabled); setRevision(config.revision); setError(null);
    } catch (cause) { if (live.current) setError(`Cron scheduler state is unavailable: ${text(cause)}`); }
  }, [client]);
  useEffect(() => {
    live.current = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const tick = async () => { await read(); if (live.current) timer = setTimeout(() => void tick(), 5000); };
    void tick();
    return () => { live.current = false; if (timer) clearTimeout(timer); };
  }, [read]);
  const enable = useCallback(async () => {
    if (revision === null || busy) return;
    setBusy(true); setError(null); setStatus(null);
    try {
      const receipt = await client.applyConfig({ expected_revision: revision, patch: { general: { cron_enabled: true } } });
      if (receipt.outcome !== 'applied') { setError(`${receipt.error_code ?? receipt.outcome}: ${receipt.message}`); return; }
      setStatus(`Cron scheduler on at revision ${receipt.resulting_revision ?? receipt.observed_revision}. Due heartbeats run on the host's next scheduler pass; missed intervals coalesce into one occurrence.`);
      await read();
    } catch (cause) { setError(text(cause)); }
    finally { if (live.current) setBusy(false); }
  }, [busy, client, read, revision]);
  return { enabled, busy, error, status, enable };
}

/** Shown above the schedules: the one reason an enabled heartbeat never runs. */
export function HeartbeatSchedulerGate({ cron }: { readonly cron: CronSchedulerState }) {
  return <>
    {cron.error && <p role="alert" className="heartbeat__error">{cron.error}</p>}
    {cron.status && <p role="status">{cron.status}</p>}
    {cron.enabled === false && <div className="heartbeat__gate" role="alert">
      <StatusIndicator state={stateFor('holding')} showWord={false} />
      <p><strong>The cron scheduler is off, so no heartbeat runs.</strong> Heartbeats on every agent stay saved, but the host starts none of them until the scheduler is on (Admin › General › Cron).</p>
      <button type="button" disabled={cron.busy} onClick={() => void cron.enable()}>Turn on cron scheduler</button>
    </div>}
  </>;
}
