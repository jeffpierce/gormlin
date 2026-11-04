import type { UIEventInput } from './uiEventClient';

type Entry = { count: number; reported: number; first: boolean };

/**
 * Reports host messages the client could not parse as a structured record: reason, schema_version and kind, never a
 * payload. One record per distinct (schema_version, reason) per window, carrying the count seen since the last record,
 * so a steady stream of the same unparsed message is one line a minute instead of one per message.
 */
export function createUnparsedReporter(report: (event: UIEventInput) => void, windowMs = 60_000, now: () => number = Date.now) {
  const seen = new Map<string, Entry>();
  return (observed: { reason: string; schema_version: unknown; kind: unknown }): void => {
    const schema = typeof observed.schema_version === 'string' ? observed.schema_version.slice(0, 96) : '(none)';
    const kind = typeof observed.kind === 'string' ? observed.kind.slice(0, 16) : '(none)';
    const key = `${schema}|${observed.reason}`;
    const entry = seen.get(key) ?? { count: 0, reported: Number.NEGATIVE_INFINITY, first: true };
    entry.count += 1; seen.set(key, entry);
    if (seen.size > 64) { const oldest = seen.keys().next().value; if (oldest !== undefined && oldest !== key) seen.delete(oldest); }
    if (now() - entry.reported < windowMs) return;
    report({ level: 'warn', event: 'bridge.client.unparsed', surface: 'shell', cause: observed.reason,
      fields: { reason: observed.reason, schema_version: schema, kind, count: entry.count } });
    entry.count = 0; entry.reported = now(); entry.first = false;
  };
}
