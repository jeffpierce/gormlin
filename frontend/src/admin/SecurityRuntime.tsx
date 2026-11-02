import { useCallback, useEffect, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ContainerRuntimeState } from '../bridge/securityContainerWire';
import { adminErrorText } from './adminErrorText';

/** The container runtime Gormlin detected (docker or podman). Refresh re-runs detection live; the host logs the receipt. */
export function SecurityRuntime({ client }: { readonly client: HostClient }) {
  const [state, setState] = useState<ContainerRuntimeState | null>(null);
  const [status, setStatus] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const run = useCallback(async (refresh: boolean) => {
    setBusy(true);
    try { setState(await (refresh ? client.refreshContainerRuntime() : client.containerRuntime())); setStatus(refresh ? 'Detection re-run.' : null); }
    catch (cause) { setStatus(adminErrorText(cause, 'The container runtime could not be checked.')); }
    finally { setBusy(false); }
  }, [client]);
  useEffect(() => { void run(false); }, [run]);
  return <div className="adminRuntime__card securityPanel__card">
    <div className="adminRuntime__cardHeader"><h2>Container runtime</h2><button type="button" onClick={() => void run(true)} disabled={busy}>Refresh</button></div>
    <p className="adminRuntime__help">Containers need docker or podman. Refresh after installing or starting one.</p>
    {state === null ? <p className="adminRuntime__help">Reading the detected runtime…</p> : state.available
      ? <p>Detected <strong>{state.runtime}</strong> {state.version} at <code>{state.path}</code>.</p>
      : <p role="alert">No container runtime: {state.cause}</p>}
    {status && <p role="status" className="adminRuntime__status">{status}</p>}
  </div>;
}
