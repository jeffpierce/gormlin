import type { UIEventInput } from './uiEventClient';

/** What the client observed about one inbound host message it could not accept. */
export interface UnparsedObservation {
  /** parseInbound's reason. */
  readonly reason: string;
  readonly schema_version: unknown;
  readonly kind: unknown;
  /** A request is still waiting for this correlation id. */
  readonly pending: boolean;
  /** This client has sent this schema or lists it as an inbound schema. */
  readonly known: boolean;
}

interface Classification { readonly event: string; readonly cause: string; readonly effect: string; readonly level: 'info' | 'warn' }

const ENVELOPE_FIELDS = new Set(['not-an-object', 'invalid-kind', 'missing-schema-version', 'missing-correlation-id']);

/**
 * Says what the client found, not which check tripped. The cases are separate records with their own level:
 *  - orphan reply: a reply for a schema this client knows, with no request waiting. With one client per page this is a
 *    late reply after a timeout (the timeout is already the WARN), so INFO.
 *  - malformed reply: a waiting request whose reply did not parse. The request fails: WARN.
 *  - unknown event: a push (or reply) for a schema this page has never heard of: host and page versions disagree: WARN.
 *  - bad envelope: the message is not a well-formed envelope: WARN.
 */
export function classifyUnparsed(seen: UnparsedObservation): Classification {
  if (ENVELOPE_FIELDS.has(seen.reason) || (seen.reason === 'missing-payload' && !seen.pending))
    return { event: 'bridge.client.bad_envelope', cause: seen.reason, effect: 'message_ignored', level: 'warn' };
  if (seen.pending)
    return { event: 'bridge.client.malformed_reply', cause: seen.reason, effect: 'request_failed', level: 'warn' };
  if (seen.kind === 'reply' && seen.known)
    return { event: 'bridge.client.orphan_reply', cause: 'no_pending_request', effect: 'reply_ignored', level: 'info' };
  return { event: 'bridge.client.unknown_event', cause: 'unknown_schema', effect: 'event_ignored', level: 'warn' };
}

type Entry = { count: number; reported: number };

/**
 * Reports each classified case as one structured record per (event, schema_version, cause) per window, carrying the
 * count since the last record, so a steady stream is one line a minute instead of one per message. Never a payload.
 */
export function createUnparsedReporter(report: (event: UIEventInput) => void, windowMs = 60_000, now: () => number = Date.now) {
  const seen = new Map<string, Entry>();
  return (observed: UnparsedObservation): void => {
    const what = classifyUnparsed(observed);
    const schema = typeof observed.schema_version === 'string' ? observed.schema_version.slice(0, 96) : '(none)';
    const kind = typeof observed.kind === 'string' ? observed.kind.slice(0, 16) : '(none)';
    const key = `${what.event}|${schema}|${what.cause}`;
    const entry = seen.get(key) ?? { count: 0, reported: Number.NEGATIVE_INFINITY };
    entry.count += 1; seen.set(key, entry);
    if (seen.size > 64) { const oldest = seen.keys().next().value; if (oldest !== undefined && oldest !== key) seen.delete(oldest); }
    if (now() - entry.reported < windowMs) return;
    report({ level: what.level, event: what.event, surface: 'shell', cause: what.cause,
      fields: { schema_version: schema, kind, pending: observed.pending, effect: what.effect, count: entry.count } });
    entry.count = 0; entry.reported = now();
  };
}
