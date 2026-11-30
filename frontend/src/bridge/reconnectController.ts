import type { HostClient } from './client';

export type ReconnectFailureKind = 'transient' | 'auth' | 'protocol' | 'oversize' | 'unknown';
// Fields are declared and assigned rather than written as constructor parameter
// properties: tests load this file through Node's strip-only TypeScript mode,
// which refuses parameter properties (ERR_UNSUPPORTED_TYPESCRIPT_SYNTAX).
/** cause is safe diagnostic text only; original is opaque evidence, never render/log it. */
export class ReconnectFailure extends Error {
  readonly kind: ReconnectFailureKind;
  readonly original?: unknown;
  constructor(kind: ReconnectFailureKind, cause: string, original?: unknown) {
    super(cause);
    this.kind = kind;
    this.original = original;
    this.name = 'ReconnectFailure';
    Object.freeze(this);
  }
}
export type ReconnectSnapshot = Readonly<{
  epoch: number;
  phase: 'connecting' | 'offline' | 'reconnecting' | 'ready';
  action: 'none' | 'retry' | 'sign-in';
  cause?: string;
  failure?: ReconnectFailure;
  retryInMs?: number;
  hostIncarnation?: string;
}>;
export type ReconnectAttempt = Readonly<{
  epoch: number;
  signal: AbortSignal;
  isCurrent(): boolean;
}>;
export type RecoveryContext = ReconnectAttempt & Readonly<{
  hostIncarnation: string;
  previousHostIncarnation: string | undefined;
  /** true on initial/unknown baseline too: no process cursor may be trusted then. */
  resetProcessCursors: boolean;
}>;
export type ReconnectStatus = Readonly<{
  epoch: number;
  phase: 'connecting' | 'open' | 'closed';
  failure?: ReconnectFailure;
}>;
export interface ReconnectConnection {
  readonly epoch: number;
  /** Synchronous: install this channel on the ONE existing Transport/HostClient. */
  install(client: HostClient): void;
  status(): ReconnectStatus;
  /** Must replay current status synchronously, including an already closed channel. */
  subscribeStatus(listener: (status: ReconnectStatus) => void): () => void;
  /** Exact installed attempt's HostReady, NOT socket open or a stale client cache. */
  ready(client: HostClient): Promise<Readonly<{ epoch: number; hostIncarnation: string }>>;
  /** Idempotent, synchronous, releases only this connection; never shared client/work. */
  close(): void;
}
export interface ReconnectOptions {
  connect(attempt: ReconnectAttempt): Promise<ReconnectConnection>;
  client: HostClient;
  refreshViews(epoch: number, context: RecoveryContext): Promise<void>;
  /** Called once, with the exact closed attempt's epoch and cause, before the retry runs:
   * the page's one record of a transport drop. firstOfOutage is true only for the first
   * close since a connection last reached HostReady: one outage is one record. Injected
   * rather than imported so this file keeps only type imports and stays loadable by
   * Node's strip-only TypeScript mode. */
  onTransportClosed?(epoch: number, failure: ReconnectFailure, firstOfOutage: boolean): void;
}
export interface ReconnectController {
  start(): void;
  stop(): void;
  snapshot(): ReconnectSnapshot;
  subscribe(listener: () => void): () => void;
}

/**
 * B12 adapter contract: connect prepares but MUST NOT install a channel. Installation
 * runs here only after the epoch check. Abort must release partial resources; a late
 * result is closed here. install/close/unsubscribe must not throw or defer effects.
 * Use this epoch for SocketHostChannel and begin above any bootstrap channel epoch
 * (bootstrap channel should use 0). Keep this controller and client for page lifetime.
 * ready must capture HostReady from this exact installed channel, with a bounded
 * timeout, and reject on loss; hostIncarnation comes ONLY from host_incarnation.
 *
 * Current ChannelStatus has only prose cause, no typed close code. B12 needs socket
 * classification work upstream: preserve typed protocol/size and authoritative auth
 * evidence. Never parse cause prose or infer auth from browser error events. Without
 * classification use unknown (deliberate retry); only proven transient failures loop.
 * Adapter/recovery errors should be ReconnectFailure with safe cause and original
 * evidence. Untyped throws remain available as opaque original, never logged.
 *
 * View refresh restores attachments, retains drafts and resets cursors when requested.
 * It fences its async effects with context.isCurrent()/signal after every await.
 * stop/start is deliberate retry after sign-in/protocol/unknown failures.
 * stop removes connection subscriptions; UI subscriptions persist until their
 * returned disposer is called (so stop/start remains observable).
 */
export function createReconnectController(options: ReconnectOptions): ReconnectController {
  let epoch = 0;
  let running = false;
  let failures = 0;
  // True while a run of closed connections is one outage; HostReady ends it.
  let outage = false;
  let incarnation: string | undefined;
  let state: ReconnectSnapshot = Object.freeze({ epoch, phase: 'offline', action: 'none' });
  let timer: ReturnType<typeof setTimeout> | undefined;
  let abort: AbortController | undefined;
  let owned: ReconnectConnection | undefined;
  let unsubscribe: (() => void) | undefined;
  const listeners = new Set<() => void>();
  const normalize = (error: unknown): ReconnectFailure => error instanceof ReconnectFailure
    ? error : new ReconnectFailure('unknown', 'Unclassified connection or recovery failure', error);
  const publish = (next: ReconnectSnapshot): void => {
    state = Object.freeze(next);
    console.info('bridge.reconnect', { epoch: next.epoch, phase: next.phase,
      host_incarnation: next.hostIncarnation, cause: next.cause ?? next.phase });
    for (const listener of [...listeners]) {
      try { listener(); } catch {
        console.warn('bridge.reconnect', { epoch: next.epoch, cause: 'status observer threw' });
      }
    }
  };
  const release = (): void => {
    if (timer !== undefined) clearTimeout(timer);
    timer = undefined;
    const oldAbort = abort; abort = undefined;
    const oldUnsubscribe = unsubscribe; unsubscribe = undefined;
    const oldOwned = owned; owned = undefined;
    oldUnsubscribe?.();
    oldAbort?.abort();
    oldOwned?.close();
  };
  const fail = (attempt: ReconnectAttempt, error: unknown): void => {
    if (!attempt.isCurrent()) return;
    const failure = normalize(error);
    // Invalidate before teardown: close/abort can synchronously call old callbacks.
    ++epoch;
    release();
    const retry = failure.kind === 'transient';
    const delay = retry
      ? Math.min(30_000, 500 * 2 ** Math.min(failures++, 6)) * (0.5 + Math.random() * 0.5)
      : undefined;
    const retryInMs = delay === undefined ? undefined : Math.max(500, Math.round(delay));
    const fencedEpoch = epoch;
    if (retryInMs !== undefined) {
      timer = setTimeout(() => {
        timer = undefined;
        if (running && epoch === fencedEpoch) void begin(true);
      }, retryInMs);
    }
    publish({
      epoch, phase: 'offline', action: failure.kind === 'auth' ? 'sign-in' : retry ? 'none' : 'retry',
      cause: failure.message, failure, retryInMs, hostIncarnation: incarnation,
    });
  };
  const begin = async (reconnecting: boolean): Promise<void> => {
    const attemptEpoch = ++epoch;
    abort = new AbortController();
    const signal = abort.signal;
    const attempt: ReconnectAttempt = Object.freeze({
      epoch: attemptEpoch, signal,
      isCurrent: () => running && epoch === attemptEpoch && !signal.aborted,
    });
    publish({ epoch, phase: reconnecting ? 'reconnecting' : 'connecting', action: 'none' });
    if (!attempt.isCurrent()) return;
    try {
      const connection = await options.connect(attempt);
      if (!attempt.isCurrent()) { connection.close(); return; }
      owned = connection;
      if (connection.epoch !== attemptEpoch) {
        throw new ReconnectFailure('protocol', 'Connect result epoch does not match attempt');
      }
      connection.install(options.client);
      if (!attempt.isCurrent()) return;
      const watch = (status: ReconnectStatus): void => {
        if (!attempt.isCurrent() || status.epoch !== attemptEpoch) return;
        if (status.phase === 'closed') {
          const failure = status.failure ?? new ReconnectFailure('unknown', 'Connection closed without typed evidence');
          fail(attempt, failure);
          // Attempt fencing and the channel dropping its listeners make one closed status
          // per attempt. These closes are one outage until a connection reaches HostReady:
          // only the first carries firstOfOutage, so the drop is one record, not one per
          // attempt. The reads this drop rejected repeat on the new connection.
          const firstOfOutage = !outage;
          outage = true;
          try { options.onTransportClosed?.(attemptEpoch, failure, firstOfOutage); }
          catch { console.warn('bridge.reconnect', { epoch: attemptEpoch, cause: 'transport observer threw' }); }
        }
      };
      const off = connection.subscribeStatus(watch);
      // A synchronous initial closed status can have retired this attempt.
      if (!attempt.isCurrent()) { off(); return; }
      unsubscribe = off;
      watch(connection.status());
      if (!attempt.isCurrent()) return;
      const ready = await connection.ready(options.client);
      if (!attempt.isCurrent()) return;
      if (ready.epoch !== attemptEpoch || !ready.hostIncarnation) {
        throw new ReconnectFailure('protocol', 'HostReady lacks exact epoch or host incarnation');
      }
      if (connection.status().phase !== 'open') {
        throw new ReconnectFailure('unknown', 'HostReady arrived without an open current connection');
      }
      const context: RecoveryContext = Object.freeze({
        ...attempt, hostIncarnation: ready.hostIncarnation,
        previousHostIncarnation: incarnation,
        resetProcessCursors: incarnation !== ready.hostIncarnation,
      });
      // The exact channel's HostReady makes the transport usable while required views refresh.
      // This ends the transport outage: the next closed attempt is a new one.
      outage = false;
      failures = 0;
      publish({ epoch, phase: 'ready', action: 'none', hostIncarnation: ready.hostIncarnation });
      void recover(attempt, context);
    } catch (error) { fail(attempt, error); }
  };
  // A failed required refresh follows the existing connection failure and retry path.
  const recover = async (attempt: ReconnectAttempt, context: RecoveryContext): Promise<void> => {
    const began = performance.now();
    try {
      await options.refreshViews(attempt.epoch, context);
    } catch (error) {
      if (!attempt.isCurrent()) return;
      console.warn('bridge.reconnect.recovery', { epoch: attempt.epoch, step: 'refreshViews', outcome: 'failed',
        cause: error instanceof Error ? error.message : String(error), elapsed_ms: Math.round(performance.now() - began) });
      fail(attempt, error);
      return;
    }
    if (!attempt.isCurrent()) return;
    // Commit the baseline once the views are read: a later reconnect resets process cursors against it.
    incarnation = context.hostIncarnation;
    console.info('bridge.reconnect.recovery', { epoch: attempt.epoch, step: 'refreshViews', outcome: 'done', elapsed_ms: Math.round(performance.now() - began) });
  };
  return {
    start(): void {
      if (running) return;
      running = true;
      failures = 0;
      void begin(false);
    },
    stop(): void {
      if (!running) return;
      running = false;
      ++epoch;
      release();
      publish({ epoch, phase: 'offline', action: 'none', hostIncarnation: incarnation });
    },
    snapshot: () => state,
    subscribe(listener): () => void {
      listeners.add(listener);
      return () => { listeners.delete(listener); };
    },
  };
}
