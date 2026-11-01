import { Schema } from './schemas';

/** Mirrors seam.ProviderRouteWait: a running operation held before its next
 * provider request by its exact account/route pace. Presentation only. */
export interface ProviderRouteWait {
  readonly reason: 'provider_cooldown' | 'account_pace';
  readonly account_id: string; readonly route_instance_id: string;
  readonly provider_status?: number;
  readonly provider_cause?: string;
  readonly delay_source?: string;
  readonly retry_after_ms?: number;
  readonly waiting_since: string; readonly until: string;
  readonly queue_depth: number;
}

export interface ActiveConversationWork {
  readonly operation_id: string; readonly standing_agent_id: string; readonly conversation_id: string;
  readonly state: 'queued' | 'running' | 'operator_wait' | 'cancelling';
  readonly accepted_at: string; readonly config_revision: number; readonly attempt_id?: string;
  readonly provider_wait?: ProviderRouteWait;
}

export interface GlobalWorkCounts {
  readonly running: number; readonly holds: number; readonly unobserved: number;
  readonly as_of: string; readonly scope: string; readonly completeness: string;
  readonly operations?: readonly ActiveConversationWork[];
}

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[]) => Promise<unknown>;
const object = (value: unknown): Record<string, unknown> => {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error('Malformed global work reply.');
  return value as Record<string, unknown>;
};

/** A malformed wait is dropped, never guessed: the operation stays running. */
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

export function globalWorkRequests(request: Request) {
  return { globalWorkCounts: () => request('query', Schema.GlobalWork, {}, [Schema.GlobalWork]).then((value) => {
    const reply = object(value);
    if (typeof reply.running !== 'number' || typeof reply.holds !== 'number') throw new Error('Malformed global work reply.');
    if (reply.operations !== undefined && (!Array.isArray(reply.operations) || reply.operations.length > 100
      || reply.operations.some((raw) => {
        const row = object(raw);
        return !['operation_id', 'standing_agent_id', 'conversation_id'].every((key) => typeof row[key] === 'string' && row[key] !== '')
          || !['queued', 'running', 'operator_wait', 'cancelling'].includes(String(row.state));
      }))) throw new Error('Malformed active conversation work reply.');
    const operations = (reply.operations as Record<string, unknown>[] | undefined)?.map((row) => {
      const { provider_wait: rawWait, ...rest } = row;
      const wait = providerRouteWait(rawWait);
      return wait ? { ...rest, provider_wait: wait } : rest;
    });
    return { ...reply, ...(operations ? { operations } : {}) } as unknown as GlobalWorkCounts;
  }) };
}
