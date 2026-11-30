import type { UIEventInput } from './uiEventClient';

/**
 * The page's one record of a transport outage. A reconnect that keeps failing is
 * one outage, not one WARN per closed attempt: the reconnect controller reports
 * every close with firstOfOutage, and only the first one is the record. The next
 * connection that reaches HostReady ends the outage, so a later drop is a new one.
 *
 * The epoch is deliberately not a field: it makes every attempt a distinct
 * record and defeats the outbox's repeat window (diagnostic/uiEvent.ts).
 */
export function reportTransportOutage(cause: string, firstOfOutage: boolean,
  report: (event: UIEventInput) => void): void {
  if (!firstOfOutage) return;
  report({ level: 'warn', event: 'bridge.transport.closed', surface: 'shell', cause,
    fields: { effect: 'reads and pushes wait for the new connection', recovery: 'next successful connection' } });
}
