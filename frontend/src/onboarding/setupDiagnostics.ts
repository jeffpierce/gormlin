/** Classified causes only; arbitrary host/transport bodies never become UI logs. */
export function setupCause(value: unknown): string {
  const row = value !== null && typeof value === 'object' ? value as Record<string, unknown> : {};
  const nested = row.underlying_cause !== null && typeof row.underlying_cause === 'object' ? row.underlying_cause as Record<string, unknown> : {};
  const cause = row.cause_type ?? nested.type ?? row.code;
  return typeof cause === 'string' && /^[a-zA-Z0-9_-]{1,96}$/.test(cause) ? cause : value instanceof Error ? 'setup_reply_invalid' : 'setup_transport_unavailable';
}
