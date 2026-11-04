import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react';
import { subscribePushedRead } from '../bridge/stateTopic';
import type { HostClient } from '../bridge/client';
import { webmcpFailure, type WebMCPClient } from '../bridge/webmcpClient';
import type { WebMCPState } from '../bridge/generated/webmcp.gen';

const HOST_ABSENT = 'ERR-ROUTE-UNAVAILABLE';

export interface WebMCPView {
  readonly client: WebMCPClient;
  /** The last state the host reported; kept across a failed poll so a prompt is not hidden by a blip. */
  readonly state: WebMCPState | null;
  readonly refresh: () => Promise<void>;
}

/** The one reader. Layout mounts it and provides the result; consumers read it with useWebMCP(). */
export function useWebMCPState(client: WebMCPClient & Pick<HostClient, 'subscribeEvents' | 'uiEvent'>, enabled: boolean): WebMCPView {
  const [state, setState] = useState<WebMCPState | null>(null);
  const reading = useRef<Promise<void> | null>(null);
  // Set once the host says the service is absent (route_unavailable): it cannot appear later in this
  // process, so the poller stops instead of producing a bridge warning every interval.
  const hostAbsent = useRef(false);
  const refresh = useCallback((): Promise<void> => {
    if (reading.current) return reading.current;
    const read = client.webmcpState().then(
      (next) => { setState(next); },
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
    // The operator view moves with the service (webmcp topic) and with the active tab, which the browser state event carries.
    const stopTopic = subscribePushedRead(client, 'webmcp', async () => { if (!hostAbsent.current) await refresh(); });
    const stopTab = client.subscribeEvents((event) => { if (event.schema_version === 'gormlin.browser.state.v1' && !hostAbsent.current) void refresh(); });
    return () => { stopTopic(); stopTab(); };
  }, [enabled, refresh]);
  return { client, state, refresh };
}

export const WebMCPContext = createContext<WebMCPView | null>(null);
export const useWebMCP = (): WebMCPView | null => useContext(WebMCPContext);
