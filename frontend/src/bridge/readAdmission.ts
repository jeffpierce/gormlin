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
type EventReason = 'queued' | 'parked' | 'started' | 'queue_full' | 'expired' | 'unavailable' | 'completed' | 'gate_bypassed';
type DispatchGate = 'ready' | 'waiting' | 'unavailable';
export type ReadAdmissionEvent = {
  readonly schema: string; readonly correlation_id: string; readonly reason: EventReason;
  readonly inflight: number; readonly waiting: number;
  readonly max_inflight: number; readonly max_waiting: number;
  readonly age_ms: number; readonly wait_ms: number; readonly dispatch_gate: DispatchGate;
  readonly blocked_by: number; // outstanding direct (foreground) reads holding this read's gate
};
type Entry = {
  readonly schema: string;
  readonly correlation_id: string;
  readonly deadline: number;
  readonly canDispatch: () => DispatchGate;
  readonly dispatch: (remainingMs: number) => Promise<unknown>;
  readonly front?: boolean; // joins the head of the waiting queue instead of its tail
  readonly blockedBy?: () => number;
  readonly resolve: (value: unknown) => void;
  readonly reject: (reason: unknown) => void;
  readonly queuedAt: number;
  startedAt?: number;
  timer: ReturnType<typeof setTimeout>;
};
// A read that cannot start yet waits its turn in arrival order and is started as the queue drains. It is not
// refused for having waited, and there is no limit on how many may wait: a request to the host is answered when
// the host answers. NO_LIMIT_MS is the longest delay a timer accepts; it stands for "no deadline".
export const NO_LIMIT_MS = 2_147_000_000;
export const PARK_LIMIT_MS = NO_LIMIT_MS;
// A read whose gate says 'waiting' (a foreground read is outstanding) is held at most this long, then it may start as the\n// one bypass in flight, so a busy foreground lane cannot starve background reads until their deadline.
export const GATE_BYPASS_AFTER_MS = 1500;
const MAX_PARKED = Number.MAX_SAFE_INTEGER;
const BUSY = (waitedMs: number): string =>
  `The interface was busy: this read waited ${Math.round(waitedMs / 1000)} s for the bridge to have room and was never started.`;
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
  const parked: Entry[] = [];
  let inflight = 0;
  let pumpScheduled = false;
  let bypassInflight = 0;
  let bypassTimer: ReturnType<typeof setTimeout> | undefined;
  const emit = (entry: Pick<Entry, 'schema' | 'correlation_id' | 'queuedAt' | 'startedAt' | 'canDispatch' | 'blockedBy'>, reason: EventReason): void => {
    const now = Date.now();
    options.onEvent?.({ schema: entry.schema, correlation_id: entry.correlation_id, reason,
      inflight, waiting: waiting.length, max_inflight: maxInflight, max_waiting: maxWaiting,
      age_ms: Math.max(0, now - entry.queuedAt), wait_ms: Math.max(0, (entry.startedAt ?? now) - entry.queuedAt),
      dispatch_gate: entry.canDispatch(), blocked_by: entry.blockedBy?.() ?? 0 });
  };
  const rejectWith = (entry: Pick<Entry, 'schema' | 'correlation_id'>, code: string, message: string): unknown =>
    options.failure(code, entry.schema, entry.correlation_id, message);
  const queueTimer = (entry: Entry): ReturnType<typeof setTimeout> =>
    setTimeout(() => {
      const index = waiting.indexOf(entry);
      if (index < 0) return;
      waiting.splice(index, 1); emit(entry, 'expired');
      entry.reject(rejectWith(entry, 'reply-timeout', 'The read waited past its original deadline before dispatch.'));
      schedulePump();
    }, Math.max(0, entry.deadline - Date.now()));
  // Moves parked reads into the waiting queue, oldest first, while it has room.
  const promote = (): void => {
    while (parked.length > 0 && waiting.length < maxWaiting) {
      const entry = parked.shift()!;
      clearTimeout(entry.timer);
      if (Date.now() >= entry.deadline) { emit(entry, 'queue_full'); entry.reject(rejectWith(entry, 'ERR-ADMISSION-QUEUE-FULL', BUSY(Date.now() - entry.queuedAt))); continue; }
      entry.timer = queueTimer(entry);
      if (entry.front) waiting.unshift(entry); else waiting.push(entry);
      emit(entry, 'queued');
    }
  };
  const pump = (): void => {
    promote();
    while (inflight < maxInflight && waiting.length > 0) {
      const entry = waiting.shift()!;
      promote();
      const remaining = entry.deadline - Date.now();
      if (remaining <= 0) {
        clearTimeout(entry.timer);
        emit(entry, 'expired');
        entry.reject(rejectWith(entry, 'reply-timeout', 'The read waited past its original deadline before dispatch.'));
        continue;
      }
      const gate = entry.canDispatch();
      let bypassed = false;
      if (gate === 'waiting') {
        const waited = Date.now() - entry.queuedAt;
        if (waited < GATE_BYPASS_AFTER_MS || bypassInflight > 0) {
          waiting.unshift(entry);
          // The gate may stay closed with nothing to wake us: re-check when this read's wait reaches the bypass age.
          if (waited < GATE_BYPASS_AFTER_MS && bypassTimer === undefined) bypassTimer = setTimeout(() => { bypassTimer = undefined; schedulePump(); }, GATE_BYPASS_AFTER_MS - waited);
          break;
        }
        bypassed = true; bypassInflight += 1;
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
      if (bypassed) emit(entry, 'gate_bypassed');
      emit(entry, 'started');
      let result: Promise<unknown>;
      try { result = entry.dispatch(remaining); } catch (error: unknown) { result = Promise.reject(error); }
      result.then(entry.resolve, entry.reject).finally(() => { inflight -= 1; if (bypassed) bypassInflight -= 1; emit(entry, 'completed'); schedulePump(); });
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
        const queued: Entry = { ...entry, queuedAt, resolve: (value) => resolve(value as T), reject, timer: undefined as unknown as Entry['timer'] };
        if (waiting.length < maxWaiting) {
          queued.timer = queueTimer(queued);
          if (queued.front) waiting.unshift(queued); else waiting.push(queued);
          emit(queued, 'queued'); schedulePump();
          return;
        }
        if (parked.length >= MAX_PARKED) {
          emit(queued, 'queue_full');
          reject(rejectWith(queued, 'ERR-ADMISSION-QUEUE-FULL', BUSY(0)));
          return;
        }
        queued.timer = setTimeout(() => {
          const index = parked.indexOf(queued);
          if (index < 0) return;
          parked.splice(index, 1);
          emit(queued, 'queue_full');
          reject(rejectWith(queued, 'ERR-ADMISSION-QUEUE-FULL', BUSY(Date.now() - queuedAt)));
        }, Math.max(0, Math.min(queued.deadline - queuedAt, PARK_LIMIT_MS)));
        if (queued.front) parked.unshift(queued); else parked.push(queued);
        emit(queued, 'parked');
      });
    },
    wake: schedulePump,
  };
}
