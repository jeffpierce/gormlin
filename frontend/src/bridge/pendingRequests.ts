import { HostChannelPostError } from './hostChannel';
import { failure, isObject, numberValue, stringValue, type BridgeFailure, type JsonObject, type RequestObservation } from './clientTypes';
import { Schema } from './schemas';
import type { FlatEnvelope, Transport } from './transport';

type Entry = {
  schemas: readonly string[]; observation: RequestObservation;
  resolve(value: unknown): void; reject(reason: BridgeFailure): void;
  timer?: ReturnType<typeof setTimeout>;
};
type Settlement = { value: unknown; accepted?: string } | { error: BridgeFailure; unsent?: boolean };

// Promise ownership ends at take-and-settle. Identity evidence has a separate
// lifetime: loss of a reply must not erase evidence of a possible submission.
export function createPendingRequests(transport: Transport) {
  const entries = new Map<string, Entry>();
  const observations = new Map<string, RequestObservation>();
  const listeners = new Set<(observation: RequestObservation) => void>();
  function publish(observation: RequestObservation): void {
    for (const listener of [...listeners]) {
      try { listener(observation); }
      catch { console.warn('bridge.client.observation_listener_failed', { correlation_id: observation.correlation_id }); }
    }
  }
  function record(observation: RequestObservation, unresolved: boolean): void {
    const snapshot = Object.freeze({ ...observation });
    if (unresolved) observations.set(snapshot.correlation_id, snapshot);
    else observations.delete(snapshot.correlation_id);
    publish(snapshot);
  }
  function settle(id: string, result: Settlement): void {
    const entry = entries.get(id);
    if (!entry) return;
    entries.delete(id);
    if (entry.timer !== undefined) clearTimeout(entry.timer);
    const delivery = 'error' in result ? result.unsent ? 'unsent' : 'uncertain' : result.accepted ? 'accepted' : 'replied';
    const observation: RequestObservation = { ...entry.observation, delivery,
      ...('error' in result ? { failure_code: result.error.code } : {}),
      ...('accepted' in result && result.accepted ? { operation_id: result.accepted } : {}) };
    // Settle before notification: a subscriber cannot prevent promise cleanup.
    if ('error' in result) entry.reject({ ...result.error, delivery: result.unsent ? 'unsent' : 'uncertain' });
    else entry.resolve(result.value);
    record(observation, delivery === 'uncertain');
  }
  function request(env: FlatEnvelope, schemas: readonly string[], deadline: number | undefined, hostIncarnation?: string): Promise<unknown> {
    const payload = isObject(env.payload) ? env.payload : {};
    const observation: RequestObservation = { correlation_id: env.correlation_id, schema_version: env.schema_version,
      kind: env.kind, epoch: transport.connection?.().epoch ?? 0, delivery: 'unsent',
      ...identity(payload), ...(hostIncarnation ? { host_incarnation: hostIncarnation } : {}) };
    return new Promise((resolve, reject) => {
      const entry: Entry = { schemas, observation, resolve, reject };
      entries.set(env.correlation_id, entry);
      if (deadline !== undefined) entry.timer = setTimeout(() => settle(env.correlation_id, {
        error: failure('reply-timeout', env.schema_version, env.correlation_id, 'No correlated host reply arrived before the deadline.'),
      }), deadline);
      record(observation, true);
      if (!entries.has(env.correlation_id)) return;
      try {
        const state = transport.state();
        if (state.state === 'no-host' || transport.connection?.().phase === 'closed') {
          settle(env.correlation_id, { unsent: true, error: failure('no-host', env.schema_version, env.correlation_id,
            state.state === 'no-host' ? state.reason : transport.connection?.().cause ?? 'The host connection is closed.') });
          return;
        }
        // Crossing send is conservatively uncertain, even if it synchronously
        // disconnects or throws after an effect. Only an explicit unsent refusal narrows it.
        entry.observation = { ...observation, delivery: 'uncertain' };
        const sent = transport.send(env);
        if (!sent.ok) settle(env.correlation_id, { unsent: sent.delivery === 'unsent',
          error: failure(sent.code, env.schema_version, env.correlation_id, sent.cause) });
        else if (entries.has(env.correlation_id)) {
          entry.observation = { ...entry.observation, delivery: 'submitted' };
          record(entry.observation, true);
        }
      } catch (cause) {
        settle(env.correlation_id, { unsent: entry.observation.delivery === 'unsent' || cause instanceof HostChannelPostError && cause.delivery === 'unsent',
          error: failure('send-threw', env.schema_version, env.correlation_id, 'The host transport threw while submitting the request.', cause) });
      }
    });
  }
  function accepted(id: string, payload: unknown): void {
    const observation = observations.get(id);
    if (!observation) return;
    if (!isObject(payload) || !stringValue(payload.operation_id)
      || payload.command_id !== observation.command_id || payload.message_id !== observation.message_id
      || observation.schema_version !== Schema.MessageSend
      || (entries.has(id) && !entries.get(id)?.schemas.includes(Schema.MessageAccepted))) {
      settle(id, { error: failure('malformed-reply', Schema.MessageAccepted, id, 'The accepted event does not match the request identity.') });
      return;
    }
    if (entries.has(id)) settle(id, { value: payload, accepted: payload.operation_id as string });
    else record({ ...observation, delivery: 'accepted', operation_id: payload.operation_id as string }, false);
  }
  return { request, settle, accepted,
    get: (id: string) => entries.get(id), has: (id: string) => entries.has(id),
    disconnect(cause: string): void {
      for (const [id, entry] of [...entries]) settle(id, { unsent: entry.observation.delivery === 'unsent',
        error: failure('disconnected', entry.observation.schema_version, id, cause) });
    },
    unresolvedRequests: (): readonly RequestObservation[] => Object.freeze([...observations.values()]),
    subscribeRequestObservations(fn: (observation: RequestObservation) => void): () => void {
      listeners.add(fn); return () => { listeners.delete(fn); };
    },
  };
}
function identity(payload: JsonObject): Partial<RequestObservation> {
  const result: Record<string, string | number> = {};
  for (const key of ['command_id', 'message_id', 'conversation_id']) {
    const value = stringValue(payload[key]); if (value !== undefined) result[key] = value;
  }
  for (const key of ['message_generation', 'frame_cursor']) {
    const value = numberValue(payload[key]); if (value !== undefined && value >= 0) result[key] = value;
  }
  // payload.operation_id on send is a proposal, never host acceptance evidence.
  return result;
}
