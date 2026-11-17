import { SchemaStateChanged, type StateTopic } from './generated/stateChanged.gen';
import type { HostClient } from './client';

export type StateTopicReason = 'push' | 'gap';
type TopicClient = Pick<HostClient, 'subscribeEvents' | 'uiEvent'>;

/**
 * Subscribes to one host-pushed state topic (gormlin.state.changed.v1). The host pushes only a revision
 * marker, never a delta, so any push that arrives means "read this scope once": onChange(scope, 'push').
 * Sequences are per (topic, scope) and advance by one per push. A sequence that is not exactly the
 * previous one plus one means a push was missed (or the host restarted the scope): it is logged as one
 * state.push.gap record (INFO, poll module) and onChange(scope, 'gap') runs the same single resync read.
 * The subscriber has no polling timer.
 *
 * The host retains/coalesces failed posts and retries with bounded backoff until transport acceptance
 * or permanent page retirement. Each attempt advances the sequence, so recovery can surface a gap.
 * There is no acknowledgement channel: a successful native post is not proof that JavaScript consumed
 * it. A newly mounted view still performs its initial read; gaps trigger the same single resync read.
 */
export function subscribeStateTopic(client: TopicClient, topic: StateTopic,
  onChange: (scope: string, reason: StateTopicReason) => void): () => void {
  const last = new Map<string, number>();
  return client.subscribeEvents((event) => {
    if (event.schema_version !== SchemaStateChanged) return;
    const body = event.payload;
    if (body.topic !== topic || typeof body.scope !== 'string' || typeof body.sequence !== 'number'
      || !Number.isSafeInteger(body.sequence)) return;
    const scope = body.scope, got = body.sequence, previous = last.get(scope);
    last.set(scope, got);
    if (previous === undefined || got === previous + 1) { onChange(scope, 'push'); return; }
    void client.uiEvent({ level: 'info', event: 'state.push.gap', surface: 'shell',
      fields: { topic, scope, expected: previous + 1, got } }).catch(() => undefined);
    onChange(scope, 'gap');
  });
}

/** A topic whose pushes count for one scope only, beside topics that take PushedReadOptions.scope. */
export interface ScopedStateTopic { readonly topic: StateTopic; readonly scope: string }

export interface PushedReadOptions {
  /** Only pushes for this scope count (a conversation id, say); other scopes of the topic are ignored. A topic given
   * as a ScopedStateTopic uses its own scope instead. */
  readonly scope?: string;
  /** Pushes that arrive within this many ms of the previous read start coalesce into one read when the gap ends. */
  readonly minGapMs?: number;
}


export interface ReadGuard {
  readonly epoch: number | undefined;
  readonly signal: AbortSignal;
  readonly recovery: import('./reconnectController').RecoveryContext | undefined;
  /** Check INSIDE post-await effects AND React updater closures. */
  isCurrent(): boolean;
  check(): void;
}
type RecoveryContext = import('./reconnectController').RecoveryContext;
export class ReadInvalidated extends Error {
  constructor() { super('Read owner disposed or superseded.'); this.name = 'ReadInvalidated'; }
}
/** ES2020-compatible aggregate; original causes remain opaque, never log them. */
export class RequiredReadFailures extends Error {
  constructor(readonly errors: readonly unknown[]) { super('Required reads failed.'); this.name = 'RequiredReadFailures'; }
}
/** Original causes remain opaque: never log errors/messages/bodies. */
export function throwReadFailures(errors: readonly unknown[]): void {
  if (errors.length === 1) throw errors[0];
  if (errors.length > 1) throw new RequiredReadFailures(errors);
}
export interface PushedReadController {
  refresh(context?: RecoveryContext): Promise<void>;
  /** Fence already admitted effects on selection/hide; keeps drafts and subscriptions. */
  invalidate(): void;
  dispose(): void;
}
export interface PushedReadControllerOptions extends PushedReadOptions {
  /** Owner visibility/generation authority, evaluated even inside deferred updates. */
  isCurrent?: () => boolean;
  initialRead?: boolean;
}
/**
 * One serial queue for initial, push, manual and recovery reads. A refresh always
 * demands a fresh pass after any admitted pass, then waits for the whole dirty
 * drain (including minGap). Readers MUST reject failures/no-ready/disabled reads;
 * this layer cannot detect a swallowed error or undo an unguarded state update.
 * resetProcessCursors is passed through; only the owner knows which cursors reset.
 */
export function createPushedReadController(client: TopicClient,
  topics: StateTopic | readonly (StateTopic | ScopedStateTopic)[], read: (guard: ReadGuard) => Promise<unknown>,
  options: PushedReadControllerOptions = {}): PushedReadController {
  let alive = true, running = false, dirty = false, lastStart = 0, generation = 0;
  let wake: ReturnType<typeof setTimeout> | undefined;
  let abort = new AbortController(), context: RecoveryContext | undefined;
  let removeAbort = () => {};
  const waiters = new Set<{ resolve(): void; reject(error: unknown): void; errors: unknown[] }>();
  const invalidate = () => {
    generation++; abort.abort(); abort = new AbortController();
    dirty = false;
    if (wake !== undefined) clearTimeout(wake);
    wake = undefined;
    for (const waiter of waiters) waiter.reject(new ReadInvalidated());
    waiters.clear();
  };
  const settle = () => {
    for (const waiter of waiters) {
      try { throwReadFailures(waiter.errors); waiter.resolve(); }
      catch (error) { waiter.reject(error); }
    }
    waiters.clear();
  };
  const pump = () => {
    if (!alive || running || !dirty) return;
    const delay = lastStart + Math.max(0, options.minGapMs ?? 0) - Date.now();
    if (delay > 0) {
      if (wake === undefined) wake = setTimeout(() => { wake = undefined; pump(); }, delay);
      return;
    }
    dirty = false; running = true; lastStart = Date.now();
    const admitted = generation, signal = abort.signal, recovery = context;
    const isCurrent = () => alive && admitted === generation && !signal.aborted
      && (options.isCurrent?.() ?? true)
      && (!recovery || (!recovery.signal.aborted && recovery.isCurrent()));
    const guard: ReadGuard = { epoch: recovery?.epoch, signal, recovery, isCurrent,
      check() { if (!isCurrent()) throw new ReadInvalidated(); } };
    void (async () => {
      try { guard.check(); await read(guard); guard.check(); }
      catch (error) {
        // Include prior admitted work for callers joining it, but not a superseded generation.
        if (admitted === generation || !(error instanceof ReadInvalidated))
          for (const waiter of waiters) waiter.errors.push(error);
      } finally {
        running = false;
        if (dirty) pump(); else settle();
      }
    })();
  };
  const refresh = (next?: RecoveryContext): Promise<void> => {
    if (!alive) return Promise.reject(new ReadInvalidated());
    if (next && (next.signal.aborted || !next.isCurrent())) return Promise.reject(new ReadInvalidated());
    if (next && (context?.epoch !== next.epoch || context?.hostIncarnation !== next.hostIncarnation
      || context.signal !== next.signal)) {
      // Fence old effects, while still joining the physical in-flight work.
      invalidate(); removeAbort(); context = next;
      const cancel = () => invalidate();
      next.signal.addEventListener('abort', cancel, { once: true });
      removeAbort = () => next.signal.removeEventListener('abort', cancel);
    }
    // Same connection identity joins existing waiters; use the latest owner predicate
    // for the fresh pass without changing guards captured by admitted work.
    if (next) context = next;
    const result = new Promise<void>((resolve, reject) => waiters.add({ resolve, reject, errors: [] }));
    dirty = true; pump(); return result;
  };
  // Ordinary boundary preserves existing fire-and-forget behavior; required callers get rejection.
  const ordinary = () => { void refresh().catch(() => undefined); };
  const entries: readonly (StateTopic | ScopedStateTopic)[] = typeof topics === 'string' ? [topics] : topics;
  const stops = entries.map((entry) => {
    const topic = typeof entry === 'string' ? entry : entry.topic;
    const wanted = typeof entry === 'string' ? options.scope : entry.scope;
    return subscribeStateTopic(client, topic, scope => {
      if (wanted === undefined || wanted === scope) ordinary();
    });
  });
  if (options.initialRead !== false) ordinary();
  return { refresh, invalidate, dispose() {
    if (!alive) return;
    alive = false; invalidate(); removeAbort(); for (const stop of stops) stop();
  } };
}

/** Compatibility boundary for owners that have not opted into required recovery. */
export function subscribePushedRead(client: TopicClient, topics: StateTopic | readonly (StateTopic | ScopedStateTopic)[],
  read: () => Promise<unknown>, options: PushedReadOptions = {}): () => void {
  return createPushedReadController(client, topics, read, options).dispose;
}
