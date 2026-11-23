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
type EventReason = 'started' | 'expired' | 'unavailable' | 'completed';
export type ReadAdmissionEvent = {
  readonly schema: string; readonly correlation_id: string; readonly reason: EventReason;
  readonly inflight: number; readonly waiting: number; readonly max_inflight: number;
  readonly age_ms: number; readonly wait_ms: number;
};
type Entry = {
  readonly schema: string;
  readonly correlation_id: string;
  readonly deadline: number;
  readonly dispatch: (remainingMs: number) => Promise<unknown>;
  readonly front?: boolean; // joins the head of the waiting queue instead of its tail
  readonly resolve: (value: unknown) => void;
  readonly reject: (reason: unknown) => void;
  readonly queuedAt: number;
  startedAt?: number;
  timer?: ReturnType<typeof setTimeout>;
};
// NO_LIMIT_MS is the longest delay a timer accepts; it stands for "no deadline".
export const NO_LIMIT_MS = 2_147_000_000;
// The one real bound on page->host reads. The shell's inbound channel is a 64-slot hand-off queue that drops a read
// that finds it full (cef/shell_overflow.go), and a dropped read is never answered because requests carry no deadline.
// Two lanes (polling reads, direct reads) each hold at most this many reads in flight, so a synchronous burst from
// both stays under 64 and neither lane can make the other wait. A read below the bound goes out at once and never
// waits behind another read; only a read that finds its own lane full waits, in arrival order, for a slot.
export const MAX_INFLIGHT_PER_LANE = 24;
type Failure = (code: string, schema: string, correlationId: string | null, message: string) => unknown;

// Picks the lane, nothing more: periodic panel refreshes share the polling lane so a flood of them cannot occupy the
// direct lane that user-triggered reads (hydrate, transcript, model choice) use.
export function isPollingRead(kind: string, schema: string, payload: Record<string, unknown>): boolean {
  if (kind !== 'query') return false;
  // Conversation refreshes are periodic; onboarding's one-shot principal default read is a direct read.
  if (schema === Schema.ConversationModelChoice) return payload.action === 'read';
  if (schema === Schema.ConversationFrames || schema === 'gormlin.conversation.notice.list.v1') return true;
  if (schema === RunArtifactsQuerySchema || schema === SchemaAskUserPending || schema === SchemaWebMCPState || schema === SchemaPlanState || schema === Schema.GlobalWork || schema === Schema.DAGQuery || schema === Schema.AlertsRead || schema === Schema.TeamsRead || schema === Schema.ContextStatus) return true;
  if (schema !== HeartbeatControlSchema || typeof payload.action !== 'string') return false;
  return ['prepare_existing', 'prepare', 'list', 'occurrences'].includes(payload.action);
}

export function createReadAdmission(options: {
  readonly maxInflight?: number;
  readonly failure: Failure;
  readonly available: () => boolean;
  readonly onEvent?: (event: ReadAdmissionEvent) => void;
}) {
  const maxInflight = options.maxInflight ?? MAX_INFLIGHT_PER_LANE;
  const waiting: Entry[] = [];
  let inflight = 0;
  let pumpScheduled = false;
  const emit = (entry: Pick<Entry, 'schema' | 'correlation_id' | 'queuedAt' | 'startedAt'>, reason: EventReason): void => {
    const now = Date.now();
    options.onEvent?.({ schema: entry.schema, correlation_id: entry.correlation_id, reason,
      inflight, waiting: waiting.length, max_inflight: maxInflight,
      age_ms: Math.max(0, now - entry.queuedAt), wait_ms: Math.max(0, (entry.startedAt ?? now) - entry.queuedAt) });
  };
  const refuse = (entry: Entry, reason: 'expired' | 'unavailable', code: string, message: string): void => {
    clearTimeout(entry.timer);
    emit(entry, reason);
    entry.reject(options.failure(code, entry.schema, entry.correlation_id, message));
  };
  const pump = (): void => {
    if (!options.available()) {
      for (const entry of waiting.splice(0)) refuse(entry, 'unavailable', 'no-host', 'The native Gormlin host is unavailable.');
      return;
    }
    while (inflight < maxInflight && waiting.length > 0) {
      const entry = waiting.shift()!;
      clearTimeout(entry.timer);
      const remaining = entry.deadline - Date.now();
      if (remaining <= 0) { refuse(entry, 'expired', 'reply-timeout', 'The read waited past its original deadline before dispatch.'); continue; }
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
        const queued: Entry = { ...entry, queuedAt: Date.now(), resolve: (value) => resolve(value as T), reject };
        if (queued.front) waiting.unshift(queued); else waiting.push(queued);
        pump(); // a read below the lane bound is dispatched here, in the caller's turn
        if (!waiting.includes(queued)) return;
        queued.timer = setTimeout(() => {
          const index = waiting.indexOf(queued);
          if (index < 0) return;
          waiting.splice(index, 1);
          refuse(queued, 'expired', 'reply-timeout', 'The read waited past its original deadline before dispatch.');
          schedulePump();
        }, Math.max(0, Math.min(queued.deadline - Date.now(), NO_LIMIT_MS)));
      });
    },
    wake: schedulePump,
  };
}
