import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react';
import { webmcpFailure, type WebMCPClient, type WebMCPFailure, type WebMCPState } from '../bridge/webmcpWire';

const POLL_MS = 2000;
const HOST_ABSENT = 'ERR-ROUTE-UNAVAILABLE';

export interface WebMCPView {
  readonly client: WebMCPClient;
  /** The last state the host reported; kept across a failed poll so a prompt is not hidden by a blip. */
  readonly state: WebMCPState | null;
  /** Set while the latest poll failed (for example route_unavailable before the host wires the service). */
  readonly error: WebMCPFailure | null;
  readonly refresh: () => Promise<void>;
}

/** The one poller. Layout mounts it and provides the result; consumers read it with useWebMCP(). */
export function useWebMCPState(client: WebMCPClient, enabled: boolean): WebMCPView {
  const [state, setState] = useState<WebMCPState | null>(null);
  const [error, setError] = useState<WebMCPFailure | null>(null);
  const reading = useRef<Promise<void> | null>(null);
  // Set once the host says the service is absent (route_unavailable): it cannot appear later in this
  // process, so the poller stops instead of producing a bridge warning every interval.
  const hostAbsent = useRef(false);
  const refresh = useCallback((): Promise<void> => {
    if (reading.current) return reading.current;
    const read = client.webmcpState().then(
      (next) => { setState(next); setError(null); },
      (cause: unknown) => {
        const failure = webmcpFailure(cause);
        if (failure.code === HOST_ABSENT) hostAbsent.current = true;
        setError(failure);
      },
    ).finally(() => { reading.current = null; });
    reading.current = read;
    return read;
  }, [client]);
  useEffect(() => {
    if (!enabled) { setState(null); setError(null); return; }
    hostAbsent.current = false;
    void refresh();
    const timer = window.setInterval(() => { if (!hostAbsent.current) void refresh(); }, POLL_MS);
    return () => window.clearInterval(timer);
  }, [enabled, refresh]);
  return { client, state, error, refresh };
}

export const WebMCPContext = createContext<WebMCPView | null>(null);
export const useWebMCP = (): WebMCPView | null => useContext(WebMCPContext);
