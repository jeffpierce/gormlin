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
  const epoch = useRef(0);
  const again = useRef(false);
  const refresh = useCallback((): Promise<void> => {
    if (reading.current) { again.current = true; return reading.current; }
    const owner = epoch.current;
    const read = (async () => {
      do {
        again.current = false;
        try {
          const next = await client.webmcpState();
          if (epoch.current === owner) setState(next);
        } catch (cause) {
          if (epoch.current !== owner) return;
          if (webmcpFailure(cause).code === HOST_ABSENT) hostAbsent.current = true;
        }
      } while (again.current && epoch.current === owner && !hostAbsent.current);
    })().finally(() => { if (reading.current === read) reading.current = null; });
    reading.current = read;
    return read;
  }, [client]);
  useEffect(() => {
    epoch.current++; reading.current = null; again.current = false;
    if (!enabled) { setState(null); return; }
    hostAbsent.current = false;
    // The operator view moves with the service (webmcp topic) and with the active tab, which the browser state event carries.
    const stopTopic = subscribePushedRead(client, 'webmcp', async () => { if (!hostAbsent.current) await refresh(); });
    const stopTab = client.subscribeEvents((event) => { if (event.schema_version === 'gormlin.browser.state.v1' && !hostAbsent.current) void refresh(); });
    return () => { epoch.current++; reading.current = null; again.current = false; stopTopic(); stopTab(); };
  }, [enabled, refresh]);
  return { client, state, refresh };
}

export const WebMCPContext = createContext<WebMCPView | null>(null);
export const useWebMCP = (): WebMCPView | null => useContext(WebMCPContext);
