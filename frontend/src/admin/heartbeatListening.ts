import type { HeartbeatSchedule } from '../bridge/generated/heartbeat.gen';

// Plain words for the MCP client's not-listening causes (seam MCPSubscriptionCause*).
// Reason codes, generations and ids stay in the logs.
const CAUSE_WORDS: Readonly<Record<string, string>> = {
  server_disconnected: 'the server is not connected',
  subscriptions_not_offered: 'the server does not offer change notices',
  no_acknowledgement: 'the server did not confirm',
  server_not_configured: 'the server is not configured',
  server_disabled: 'the server is turned off',
  listen_ended: 'the server stopped listening',
  resource_not_listed: 'the server does not list this resource',
};
const REFUSED = 'listen_refused:';

export function notListeningWords(cause: string | undefined): string {
  const c = (cause ?? '').trim();
  if (!c) return 'no cause was given';
  if (CAUSE_WORDS[c]) return CAUSE_WORDS[c];
  if (c.startsWith(REFUSED)) return `the server refused: ${c.slice(REFUSED.length).trim()}`;
  return c.replace(/_/g, ' ');
}

/** The one line an MCP trigger schedule's row shows about listening, or undefined for a clock
 * schedule, a browser_tab watch (which has no MCP subscription) or a paused trigger schedule the host gave no account of. */
export function listeningLine(s: Pick<HeartbeatSchedule, 'trigger' | 'listening' | 'enabled'>): string | undefined {
  if (!s.trigger || s.trigger.kind === 'browser_tab') return undefined;
  const l = s.listening;
  if (!l) return s.enabled ? 'Gormlin has not reported whether it is listening.' : undefined;
  switch (l.state) {
    case 'listening': return `Listening to ${s.trigger.server} · ${s.trigger.uri}`;
    case 'requested': return 'Waiting for the server to confirm';
    case 'not_listening': return `Not listening: ${notListeningWords(l.cause)}`;
    default: return `Listening state: ${l.state}${l.cause ? ` (${notListeningWords(l.cause)})` : ''}`;
  }
}
