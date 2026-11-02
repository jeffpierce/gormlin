import type { ProviderRouteWait } from './generated/globalWork.gen';

/** Presentation guard for a provider wait read from a host observation: a malformed
 * wait is dropped, never guessed, so the operation stays running. */
export function providerRouteWait(value: unknown): ProviderRouteWait | undefined {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return undefined;
  const row = value as Record<string, unknown>;
  if (!['provider_cooldown', 'account_pace'].includes(String(row.reason))
    || typeof row.route_instance_id !== 'string' || typeof row.account_id !== 'string'
    || typeof row.until !== 'string' || !Number.isFinite(Date.parse(row.until))
    || typeof row.waiting_since !== 'string' || typeof row.queue_depth !== 'number') return undefined;
  const optionalNumber = (key: string) => typeof row[key] === 'number' && Number.isFinite(row[key]) ? { [key]: row[key] } : {};
  const optionalText = (key: string) => typeof row[key] === 'string' && (row[key] as string).length <= 64 ? { [key]: row[key] } : {};
  return { reason: row.reason as ProviderRouteWait['reason'], account_id: row.account_id, route_instance_id: row.route_instance_id,
    until: row.until, waiting_since: row.waiting_since, queue_depth: row.queue_depth,
    ...optionalNumber('provider_status'), ...optionalNumber('retry_after_ms'),
    ...optionalText('provider_cause'), ...optionalText('delay_source') } as ProviderRouteWait;
}
