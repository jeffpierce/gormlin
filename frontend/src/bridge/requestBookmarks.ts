import { SchemaImageImport } from './generated/imageImport.gen';
import { Schema } from './schemas';
import { failure, isObject, type BridgeFailure, type RequestObservation, type BookmarkOutcome } from './clientTypes';
import type { FlatEnvelope, Transport } from './transport';
import type { createPendingRequests } from './pendingRequests';

const KEY = 'gormlin.request-bookmarks.v1';
const LIMIT = 1024;
const textFields = ['command_id', 'message_id', 'conversation_id', 'operation_id', 'host_incarnation', 'failure_code'] as const;
const numberFields = ['message_generation', 'frame_cursor'] as const;
const deliveries = ['unsent', 'submitted', 'uncertain', 'accepted', 'replied'];
const token = (v: unknown): v is string => typeof v === 'string' && /^[A-Za-z0-9_.:/-]{1,256}$/.test(v);
const integer = (v: unknown): v is number => typeof v === 'number' && Number.isSafeInteger(v) && v >= 0;
function identity(value: unknown): RequestObservation {
  if (!isObject(value) || !token(value.correlation_id) || !token(value.schema_version)
    || !integer(value.epoch) || !['command', 'query', 'event'].includes(String(value.kind))
    || !deliveries.includes(String(value.delivery))) throw new Error('Invalid bookmark identity or delivery');
  const result: Record<string, unknown> = { correlation_id: value.correlation_id, schema_version: value.schema_version,
    epoch: value.epoch, kind: value.kind, delivery: value.delivery };
  for (const key of textFields) if (value[key] !== undefined) {
    if (!token(value[key])) throw new Error(`Invalid bookmark ${key}`);
    result[key] = value[key];
  }
  for (const key of numberFields) if (value[key] !== undefined) {
    if (!integer(value[key])) throw new Error(`Invalid bookmark ${key}`);
    result[key] = value[key];
  }
  return Object.freeze(result) as RequestObservation;
}
export interface BookmarkStore {
  record(observation: RequestObservation): void;
  /** Caller must supply exact evidence, never infer an outcome from an empty read. */
  resolve(correlationID: string, outcome: BookmarkOutcome): void;
  snapshot(): readonly RequestObservation[];
  subscribe(listener: (observation: RequestObservation) => void): () => void;
  failure(): BridgeFailure | null;
  dispose(): void;
}
/** null storage is the native, in-memory path; browser callers use sessionStorage. */
export function createBookmarkStore(storage: (() => Pick<Storage, 'getItem' | 'setItem'>) | null = () => window.sessionStorage): BookmarkStore {
  const records = new Map<string, RequestObservation>();
  const listeners = new Set<(observation: RequestObservation) => void>();
  let fault: BridgeFailure | null = null;
  let disposed = false;
  const fail = (code: string, cause: unknown): BridgeFailure => {
    fault = failure(code, 'gormlin.bridge.v1', null, 'Request recovery storage is unavailable; new mutations are blocked.', cause);
    // Only the error name is logged; JSON/storage error messages may contain stored text.
    console.error('bridge.bookmarks.failure', { code, cause: cause instanceof Error ? cause.name : typeof cause });
    return fault;
  };
  try {
    const raw = storage?.().getItem(KEY);
    if (raw !== null && raw !== undefined) {
      const data: unknown = JSON.parse(raw);
      if (!isObject(data) || data.version !== 1 || !Array.isArray(data.records) || data.records.length > LIMIT)
        throw new Error('Invalid bookmark storage version or bound');
      for (const value of data.records) {
        const item = identity(value);
        if (item.kind !== 'command' || records.has(item.correlation_id)
          || item.delivery === 'accepted' || item.delivery === 'replied') throw new Error('Invalid unresolved bookmark');
        // Even an unsent reservation may have crossed send before the page died.
        records.set(item.correlation_id, Object.freeze({ ...item, delivery: 'uncertain' }));
      }
    }
  } catch (cause) { fail('bookmark-storage-read', cause); }
  function check(): void {
    if (disposed) throw failure('bookmark-disposed', 'gormlin.bridge.v1', null, 'The request bookmark store is disposed.');
    if (fault) throw fault;
  }
  function persist(): void {
    if (fault) throw fault; // Never overwrite unreadable evidence.
    try { storage?.().setItem(KEY, JSON.stringify({ version: 1, records: [...records.values()] })); }
    catch (cause) { throw fail('bookmark-storage-write', cause); }
  }
  function publish(item: RequestObservation): void {
    for (const listener of [...listeners]) try { listener(item); }
    catch (cause) { console.warn('bridge.bookmarks.listener_failed', { cause: cause instanceof Error ? cause.name : typeof cause }); }
  }
  const store: BookmarkStore = {
    record(value) {
      check();
      const item = identity(value);
      if (item.kind !== 'command') return;
      if (item.delivery === 'accepted' || item.delivery === 'replied') {
        store.resolve(item.correlation_id, item.delivery === 'accepted'
          ? { delivery: 'accepted', operation_id: item.operation_id! } : { delivery: 'replied' });
        return;
      }
      if (!records.has(item.correlation_id) && records.size >= LIMIT)
        throw failure('bookmark-capacity', item.schema_version, item.correlation_id, 'Resolve outstanding requests before submitting another mutation.');
      // Reserve before storage or callbacks: reentrant sends see the occupied slot.
      records.set(item.correlation_id, item);
      persist();
      publish(item);
    },
    resolve(id, outcome) {
      check();
      const prior = records.get(id);
      if (!prior) return;
      if (!['unsent', 'accepted', 'replied'].includes(outcome.delivery)
        || (outcome.delivery === 'accepted' && !token(outcome.operation_id))) throw new Error('Invalid bookmark outcome');
      const item = identity({ ...prior, ...outcome });
      records.delete(id);
      try { persist(); } catch (cause) { records.set(id, prior); throw cause; }
      publish(item);
    },
    snapshot: () => Object.freeze([...records.values()]),
    subscribe(listener) { check(); listeners.add(listener); return () => { listeners.delete(listener); }; },
    failure: () => fault,
    dispose() { disposed = true; listeners.clear(); }, // Disposal never erases unresolved disk evidence.
  };
  return store;
}

/** The pending owner keeps promises; this adapter owns durable mutation identity. */
export function bindRequestBookmarks(transport: Transport, pending: ReturnType<typeof createPendingRequests>) {
  const store = createBookmarkStore(transport.connection ? () => window.sessionStorage : null);
  const stop = pending.subscribeRequestObservations((observation) => {
    if (observation.kind !== 'command' || !store.snapshot().some((item) => item.correlation_id === observation.correlation_id)) return;
    if (observation.delivery === 'unsent' && !pending.has(observation.correlation_id))
      store.resolve(observation.correlation_id, { delivery: 'unsent' });
    else if (observation.delivery !== 'unsent') store.record(observation);
  });
  return { ...store,
    dispose() { stop(); store.dispose(); },
    accepted(id: string, payload: unknown) {
      const prior = store.snapshot().find((item) => item.correlation_id === id);
      if (prior?.schema_version !== Schema.MessageSend || !isObject(payload)
        || !token(payload.operation_id) || !prior.command_id || !prior.message_id
        || payload.command_id !== prior.command_id || payload.message_id !== prior.message_id) return;
      try { store.resolve(id, { delivery: 'accepted', operation_id: payload.operation_id }); }
      catch { /* Store retains evidence and exposes its typed storage failure. */ }
    },
    reserve(env: FlatEnvelope, incarnation?: string) {
      if (env.kind !== 'command') return; // Queries never consume mutation capacity.
      const payload = isObject(env.payload) ? env.payload : {};
      if (env.schema_version === SchemaImageImport && payload.action === 'status') return;
      const fields: Record<string, unknown> = {};
      for (const key of [...textFields, ...numberFields]) {
        if (key !== 'operation_id' && key !== 'failure_code' && key !== 'host_incarnation' && payload[key] !== undefined && payload[key] !== null) fields[key] = payload[key];
      }
      store.record(identity({ ...fields, correlation_id: env.correlation_id, schema_version: env.schema_version,
        kind: env.kind, epoch: transport.connection?.().epoch ?? 0, delivery: 'unsent',
        ...(incarnation ? { host_incarnation: incarnation } : {}) }));
    },
  };
}
