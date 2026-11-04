import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react';
import { IdleBackoff, observeReply, scheduleIdle } from '../bridge/idleBackoff';
import { webmcpFailure, type WebMCPClient } from '../bridge/webmcpClient';
import type { WebMCPState } from '../bridge/generated/webmcp.gen';

const POLL_MS = 2000;
const HOST_ABSENT = 'ERR-ROUTE-UNAVAILABLE';

export interface WebMCPView {
  readonly client: WebMCPClient;
  /** The last state the host reported; kept across a failed poll so a prompt is not hidden by a blip. */
  readonly state: WebMCPState | null;
  readonly refresh: () => Promise<void>;
}

/** The one poller. Layout mounts it and provides the result; consumers read it with useWebMCP(). */
export function useWebMCPState(client: WebMCPClient, enabled: boolean): WebMCPView {
  const [state, setState] = useState<WebMCPState | null>(null);
  const reading = useRef<Promise<void> | null>(null);
  // Set once the host says the service is absent (route_unavailable): it cannot appear later in this
  // process, so the poller stops instead of producing a bridge warning every interval.
  const hostAbsent = useRef(false);
  const idle = useRef(new IdleBackoff(POLL_MS, 15_000));
  const refresh = useCallback((): Promise<void> => {
    if (reading.current) return reading.current;
    const read = client.webmcpState().then(
      (next) => { observeReply(idle.current, next); setState(next); },
      (cause: unknown) => {
        const failure = webmcpFailure(cause);
        // A failed poll keeps the last state and renders nothing; the bridge already logged the cause.
        if (failure.code === HOST_ABSENT) hostAbsent.current = true;
      },
    ).finally(() => { reading.current = null; });
    reading.current = read;
    return read;
  }, [client]);
  useEffect(() => {
    if (!enabled) { setState(null); return; }
    hostAbsent.current = false;
    void refresh();
    idle.current.reset();
    return scheduleIdle(idle.current, () => { if (!hostAbsent.current) void refresh(); });
  }, [enabled, refresh]);
  return { client, state, refresh };
}

export const WebMCPContext = createContext<WebMCPView | null>(null);
export const useWebMCP = (): WebMCPView | null => useContext(WebMCPContext);
