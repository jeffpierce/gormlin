import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ContainerRuntimeState } from '../bridge/securityClient';
import { adminErrorText } from './adminErrorText';

type RuntimePhase =
  | { readonly kind: 'pending' }
  | { readonly kind: 'ready'; readonly state: ContainerRuntimeState }
  | { readonly kind: 'failed'; readonly cause: string };

/** The container runtime on this host (docker or podman). Both the initial read and Refresh run live detection; the host logs the receipt. Older replies are dropped so a slow check never overwrites a newer one. */
export function SecurityRuntime({ client }: { readonly client: HostClient }) {
  const [phase, setPhase] = useState<RuntimePhase>({ kind: 'pending' });
  const latest = useRef(0);
  const run = useCallback(async () => {
    const mine = ++latest.current;
    setPhase({ kind: 'pending' });
    try {
      const state = await client.refreshContainerRuntime();
      if (latest.current === mine) setPhase({ kind: 'ready', state });
    } catch (cause) {
      if (latest.current !== mine) return;
      // A failed check is not a result: drop the previous detection rather than showing it as current.
      const message = adminErrorText(cause, 'The container runtime could not be checked.');
      setPhase({ kind: 'failed', cause: message });
      console.warn('admin.security.runtime.check_failed', { cause: message });
    }
  }, [client]);
  useEffect(() => {
    void run();
    return () => { latest.current += 1; };
  }, [run]);
  const busy = phase.kind === 'pending';
  return <div className="adminRuntime__card securityPanel__card">
    <div className="adminRuntime__cardHeader"><h2>Container runtime</h2><button type="button" onClick={() => void run()} disabled={busy}>Refresh</button></div>
    <p className="adminRuntime__help">Containers need docker or podman. Refresh after installing or starting one.</p>
    {phase.kind === 'pending'
      ? <p role="status" className="adminRuntime__help">Checking for docker or podman.</p>
      : phase.kind === 'failed'
        ? <p role="alert">{phase.cause}</p>
        : phase.state.available
          ? <p role="status">Ready: <strong>{phase.state.runtime}</strong> {phase.state.version} at <code>{phase.state.path}</code>.</p>
          : phase.state.path
            ? <p role="alert">Found {phase.state.runtime ? <strong>{phase.state.runtime}</strong> : 'a container CLI'} at <code>{phase.state.path}</code>, but the engine is unavailable: {phase.state.cause}</p>
            : <p role="alert">No container runtime: {phase.state.cause}</p>}
  </div>;
}
