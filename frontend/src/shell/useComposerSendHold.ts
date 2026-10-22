import { useEffect, useState } from 'react';
import type { HostClient, HostReady } from '../bridge/client';
import { observeDisplayDefaults } from './displayDefaults';

// The host configuration is the authority. A failed refresh retains the last
// observed value; it must never turn a settings read into a failed chat item.
export function useComposerSendHold(client: HostClient, ready: HostReady | null): number {
  const [holdMS, setHoldMS] = useState(1500);
  const endpoint = ready?.endpoint;
  const identity = endpoint === undefined ? null
    : [endpoint.host_id, endpoint.principal_id, endpoint.endpoint_id, endpoint.endpoint_generation].join(':');
  const revision = ready?.config_revision;
  useEffect(() => {
    if (identity === null) return;
    let disposed = false, reading = false, failures = 0;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const read = async () => {
      if (disposed || reading) return;
      clearTimeout(timer);
      if (document.visibilityState === 'hidden') {
        timer = setTimeout(() => { void read(); }, 30_000);
        return;
      }
      reading = true;
      try {
        const config = await client.readConfig();
        if (disposed) return;
        setHoldMS(config.composer?.send_hold_ms ?? 1500);
        observeDisplayDefaults(config);
        failures = 0;
      } catch {
        failures += 1;
      } finally {
        reading = false;
        if (!disposed) timer = setTimeout(() => { void read(); }, Math.min(60_000, 15_000 * 2 ** Math.min(failures, 2)));
      }
    };
    const refresh = () => { void read(); };
    void read();
    window.addEventListener('gormlin.config.changed', refresh);
    window.addEventListener('focus', refresh);
    document.addEventListener('visibilitychange', refresh);
    return () => {
      disposed = true;
      clearTimeout(timer);
      window.removeEventListener('gormlin.config.changed', refresh);
      window.removeEventListener('focus', refresh);
      document.removeEventListener('visibilitychange', refresh);
    };
  }, [client, identity, revision]);
  return holdMS;
}
