import { useEffect, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { MCPServerState } from '../bridge/mcpClient';
import { subscribePushedRead } from '../bridge/stateTopic';

export type MCPServerChoices = { readonly servers: readonly MCPServerState[] | null; readonly error: string | null };

/** The configured MCP servers, read through the same status read as Admin -> External MCP servers, only while
 * `active` (the trigger timing is chosen). Re-read on configuration pushes (the list)
 * and mcp.status pushes (a server connecting, ready, failed or changing its subscriptions), as that panel does. */
export function useMCPServerChoices(client: HostClient, active: boolean): MCPServerChoices {
  const [choices, setChoices] = useState<MCPServerChoices>({ servers: null, error: null });
  useEffect(() => {
    if (!active) return undefined;
    let live = true;
    const stop = subscribePushedRead(client, ['config', 'mcp.status'], async () => {
      try {
        const reply = await client.mcpStatus();
        if (live) setChoices({ servers: reply.servers, error: null });
      } catch (cause) {
        if (live) setChoices((old) => ({ servers: old.servers, error: cause instanceof Error ? cause.message : 'The MCP server list could not be read.' }));
      }
    }, { minGapMs: 500 });
    return () => { live = false; stop(); };
  }, [client, active]);
  return choices;
}

/** A short plain note beside a server's name when it cannot send change notices right now. */
export function serverNote(state: MCPServerState): string {
  if (!state.saved_enabled || !state.runtime_enabled) return ' (turned off)';
  if (state.state !== 'connected') return ' (not connected)';
  return state.offers_resources ? '' : ' (lists no resources)';
}
