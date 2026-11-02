import { HeartbeatControlSchema } from './generated/heartbeat.gen';
import { SchemaAskUserPending } from './generated/askUser.gen';
import { SchemaWebMCPState } from './generated/webmcp.gen';
import { SchemaPlanState } from './generated/plan.gen';
import { RunArtifactsQuerySchema } from './generated/review.gen';
import { Schema } from './schemas';

export type ReadAdmissionFailure = {
  readonly code: string;
  readonly schema_version: string;
  readonly correlation_id: string | null;
  readonly message: string;
};
type EventReason = 'queued' | 'started' | 'queue_full' | 'expired' | 'unavailable' | 'completed';
type DispatchGate = 'ready' | 'waiting' | 'unavailable';
export type ReadAdmissionEvent = {
  readonly schema: string; readonly correlation_id: string; readonly reason: EventReason;
  readonly inflight: number; readonly waiting: number;
  readonly max_inflight: number; readonly max_waiting: number;
  readonly age_ms: number; readonly wait_ms: number; readonly dispatch_gate: DispatchGate;
};
type Entry = {
  readonly schema: string;
  readonly correlation_id: string;
  readonly deadline: number;
  readonly canDispatch: () => DispatchGate;
  readonly dispatch: (remainingMs: number) => Promise<unknown>;
  readonly resolve: (value: unknown) => void;
  readonly reject: (reason: unknown) => void;
  readonly queuedAt: number;
  startedAt?: number;
  timer: ReturnType<typeof setTimeout>;
};
type Failure = (code: string, schema: string, correlationId: string | null, message: string) => unknown;

export function isPollingRead(kind: string, schema: string, payload: Record<string, unknown>): boolean {
  if (kind !== 'query') return false;
  // Conversation refreshes are periodic; onboarding's one-shot principal
  // default read must join foreground admission rather than wait for it to idle.
  if (schema === Schema.ConversationModelChoice) return payload.action === 'read';
  if (schema === Schema.ConversationFrames || schema === 'gormlin.conversation.notice.list.v1') return true;
  if (schema === RunArtifactsQuerySchema || schema === SchemaAskUserPending || schema === SchemaWebMCPState || schema === SchemaPlanState || schema === Schema.GlobalWork || schema === Schema.DAGQuery || schema === Schema.AlertsRead || schema === Schema.TeamsRead || schema === Schema.ContextStatus) return true;
  if (schema !== HeartbeatControlSchema || typeof payload.action !== 'string') return false;
  return ['prepare_existing', 'prepare', 'list', 'occurrences'].includes(payload.action);
}

export function createReadAdmission(options: {
  readonly maxInflight?: number;
  readonly maxWaiting?: number;
  readonly failure: Failure;
  readonly onEvent?: (event: ReadAdmissionEvent) => void;
}) {
  const maxInflight = options.maxInflight ?? 2;
  const maxWaiting = options.maxWaiting ?? 16;
  const waiting: Entry[] = [];
  let inflight = 0;
  let pumpScheduled = false;
  const emit = (entry: Pick<Entry, 'schema' | 'correlation_id' | 'queuedAt' | 'startedAt' | 'canDispatch'>, reason: EventReason): void => {
    const now = Date.now();
    options.onEvent?.({ schema: entry.schema, correlation_id: entry.correlation_id, reason,
      inflight, waiting: waiting.length, max_inflight: maxInflight, max_waiting: maxWaiting,
      age_ms: Math.max(0, now - entry.queuedAt), wait_ms: Math.max(0, (entry.startedAt ?? now) - entry.queuedAt),
      dispatch_gate: entry.canDispatch() });
  };
  const rejectWith = (entry: Pick<Entry, 'schema' | 'correlation_id'>, code: string, message: string): unknown =>
    options.failure(code, entry.schema, entry.correlation_id, message);
  const pump = (): void => {
    while (inflight < maxInflight && waiting.length > 0) {
      const entry = waiting.shift()!;
      const remaining = entry.deadline - Date.now();
      if (remaining <= 0) {
        clearTimeout(entry.timer);
        emit(entry, 'expired');
        entry.reject(rejectWith(entry, 'reply-timeout', 'The read waited past its original deadline before dispatch.'));
        continue;
      }
      const gate = entry.canDispatch();
      if (gate === 'waiting') {
        waiting.unshift(entry);
        break;
      }
      if (gate === 'unavailable') {
        clearTimeout(entry.timer);
        emit(entry, 'unavailable');
        entry.reject(rejectWith(entry, 'no-host', 'The native Gormlin host is unavailable.'));
        continue;
      }
      clearTimeout(entry.timer);
      inflight += 1;
      entry.startedAt = Date.now();
      emit(entry, 'started');
      let result: Promise<unknown>;
      try { result = entry.dispatch(remaining); } catch (error: unknown) { result = Promise.reject(error); }
      result.then(entry.resolve, entry.reject).finally(() => { inflight -= 1; emit(entry, 'completed'); schedulePump(); });
    }
  };
  const schedulePump = (): void => {
    if (pumpScheduled) return;
    pumpScheduled = true;
    queueMicrotask(() => { pumpScheduled = false; pump(); });
  };
  return {
    submit<T>(entry: Omit<Entry, 'resolve' | 'reject' | 'timer' | 'queuedAt' | 'startedAt'>): Promise<T> {
      return new Promise<T>((resolve, reject) => {
        const queuedAt = Date.now();
        if (waiting.length >= maxWaiting) {
          emit({ ...entry, queuedAt }, 'queue_full');
          reject(rejectWith(entry, 'ERR-ADMISSION-QUEUE-FULL', 'The bounded read admission queue is full.'));
          return;
        }
        const queued: Entry = { ...entry, queuedAt, resolve: (value) => resolve(value as T), reject, timer: setTimeout(() => {
          const index = waiting.indexOf(queued);
          if (index < 0) return;
          waiting.splice(index, 1); emit(queued, 'expired');
          reject(rejectWith(queued, 'reply-timeout', 'The read waited past its original deadline before dispatch.'));
          schedulePump();
        }, Math.max(0, entry.deadline - Date.now())) };
        waiting.push(queued); emit(queued, 'queued'); schedulePump();
      });
    },
    wake: schedulePump,
  };
}
