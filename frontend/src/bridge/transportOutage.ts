import type { UIEventInput } from './uiEventClient';

/**
 * The page's one record of a persistent transport outage. Self-healing drops stay
 * below WARN; the reconnect controller calls this only at the persistence threshold.
 *
 * The epoch is deliberately not a field: it makes every attempt a distinct
 * record and defeats the outbox's repeat window (diagnostic/uiEvent.ts).
 */
export function reportTransportOutage(cause: string, closedAttempts: number, outageSeconds: number,
  report: (event: UIEventInput) => void): void {
  report({ level: 'warn', event: 'bridge.transport.closed', surface: 'shell', cause,
    fields: { closed_attempts: closedAttempts, outage_seconds: outageSeconds,
      effect: 'reads and pushes wait for the new connection', recovery: 'next successful connection' } });
}
