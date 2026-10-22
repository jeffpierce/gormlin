// Operation/command sequence tracking for the message wire contract.
//
// See contracts/catalog/wire-contract.v1.md:68-107 (stream event sequence
// semantics: sequence starts at 0 and increases by exactly one per stream;
// result/error are terminal). This module has no deps and no React; it is a
// pure, host-agnostic tracker the bridge layer can drive with whatever
// transport it uses.

// TODO(join): replace with ./schemas — schemas.ts is not present in this
// workspace yet. These are minimal local types covering only the fields this
// module reads from gormlin.message.accepted.v1 / .stream.v1 / .result.v1 /
// .error.v1. They deliberately allow extra unknown fields via an index
// signature so a real schemas.ts type can be swapped in without narrowing.

export interface AcceptedEnvelope {
  type: 'accepted';
  command_id: string;
  operation_id: string;
  [key: string]: unknown;
}

export interface StreamEnvelope {
  type: 'stream';
  operation_id: string;
  command_id?: string;
  sequence: number;
  [key: string]: unknown;
}

export interface ResultEnvelope {
  type: 'result';
  operation_id: string;
  command_id?: string;
  [key: string]: unknown;
}

export interface ErrorEnvelope {
  type: 'error';
  operation_id?: string;
  command_id?: string;
  [key: string]: unknown;
}

export type InboundEnvelope =
  | AcceptedEnvelope
  | StreamEnvelope
  | ResultEnvelope
  | ErrorEnvelope;

// A sequence-gap is delivered to the handle as its own item, distinct from
// the stream item that triggered it. The stream item that revealed the gap
// is still delivered afterwards, unaltered and unreordered.
export interface SequenceGapItem {
  kind: 'sequence-gap';
  expected: number;
  got: number;
}

export type OperationItem =
  | { kind: 'stream'; envelope: StreamEnvelope }
  | { kind: 'result'; envelope: ResultEnvelope }
  | { kind: 'error'; envelope: ErrorEnvelope }
  | SequenceGapItem;

// Dispatch reports, per ingested envelope, which operation it was resolved
// against (if any) or that it could not be resolved ('orphan'). An orphan is
// never dropped: it is recorded in the orphan log and, when it carries an
// operation_id or command_id, also buffered so a later 'accepted' can still
// claim and replay it in original arrival order.
export type Dispatch =
  | { kind: 'operation'; operation_id: string }
  | {
      kind: 'orphan';
      reason: 'unmapped-operation' | 'unmapped-command' | 'no-identity';
    };

export interface OrphanRecord {
  envelope: InboundEnvelope;
  reason: 'unmapped-operation' | 'unmapped-command' | 'no-identity';
  claimed: boolean;
}

export interface OperationHandle {
  [Symbol.asyncIterator](): AsyncIterator<OperationItem>;
}

type Waiter = (result: IteratorResult<OperationItem>) => void;

interface OperationState {
  operationId: string;
  commandId?: string;
  lastSequence: number; // -1 until the first stream event; first valid sequence is 0.
  terminal: boolean;
  gap?: SequenceGapItem;
  queue: OperationItem[];
  waiters: Waiter[];
  ended: boolean;
  cancelled: boolean;
}

export interface OperationTracker {
  ingest(env: InboundEnvelope): Dispatch;
  handle(operationId: string): OperationHandle;
  cancelHandle(operationId: string): void;
  orphans(): readonly OrphanRecord[];
}

function newOperationState(operationId: string, commandId?: string): OperationState {
  return {
    operationId,
    commandId,
    lastSequence: -1,
    terminal: false,
    queue: [],
    waiters: [],
    ended: false,
    cancelled: false,
  };
}

export function createOperationTracker(): OperationTracker {
  const commandToOperation = new Map<string, string>();
  const operations = new Map<string, OperationState>();
  // Envelopes seen before 'accepted' mapped their operation_id / command_id.
  const bufferedByOperation = new Map<string, InboundEnvelope[]>();
  const bufferedByCommand = new Map<string, InboundEnvelope[]>();
  const orphanLog: OrphanRecord[] = [];

  function ensureOperation(operationId: string, commandId?: string): OperationState {
    let state = operations.get(operationId);
    if (!state) {
      state = newOperationState(operationId, commandId);
      operations.set(operationId, state);
    } else if (commandId && !state.commandId) {
      state.commandId = commandId;
    }
    return state;
  }

  function pushItem(state: OperationState, item: OperationItem): void {
    if (state.cancelled) return;
    const waiter = state.waiters.shift();
    if (waiter) {
      waiter({ value: item, done: false });
    } else {
      state.queue.push(item);
    }
    if (item.kind === 'result' || item.kind === 'error') {
      state.terminal = true;
      state.ended = true;
    }
  }

  // Applies one non-accepted envelope to an already-known operation. This is
  // the single place sequence bookkeeping happens, used both for live
  // delivery and for replaying buffered envelopes once claimed.
  function deliver(state: OperationState, env: StreamEnvelope | ResultEnvelope | ErrorEnvelope): void {
    if (env.type === 'stream') {
      const expected = state.lastSequence + 1;
      if (env.sequence !== expected) {
        state.gap = { kind: 'sequence-gap', expected, got: env.sequence };
        pushItem(state, state.gap);
      }
      // Never reordered or dropped: the actual stream item is still
      // delivered, and lastSequence tracks what was actually observed.
      pushItem(state, { kind: 'stream', envelope: env });
      state.lastSequence = env.sequence;
    } else if (env.type === 'result') {
      pushItem(state, { kind: 'result', envelope: env });
    } else {
      pushItem(state, { kind: 'error', envelope: env });
    }
  }

  function flushBuffer(operationId: string, commandId: string | undefined): void {
    const state = ensureOperation(operationId, commandId);
    const byOp = bufferedByOperation.get(operationId);
    if (byOp) {
      bufferedByOperation.delete(operationId);
      for (const env of byOp) {
        deliver(state, env as StreamEnvelope | ResultEnvelope | ErrorEnvelope);
      }
    }
    if (commandId) {
      const byCmd = bufferedByCommand.get(commandId);
      if (byCmd) {
        bufferedByCommand.delete(commandId);
        for (const env of byCmd) {
          deliver(state, env as StreamEnvelope | ResultEnvelope | ErrorEnvelope);
        }
      }
    }
    // Mark any orphan-log entries for this operation/command as claimed, for
    // observability — they were legitimately unknown at ingest time but were
    // not lost.
    for (const rec of orphanLog) {
      const env = rec.envelope;
      const envOpId = 'operation_id' in env ? (env as { operation_id?: string }).operation_id : undefined;
      const envCmdId = 'command_id' in env ? (env as { command_id?: string }).command_id : undefined;
      if (envOpId === operationId || (commandId && envCmdId === commandId)) {
        rec.claimed = true;
      }
    }
  }

  function recordOrphan(env: InboundEnvelope, reason: OrphanRecord['reason']): void {
    orphanLog.push({ envelope: env, reason, claimed: false });
  }

  function ingest(env: InboundEnvelope): Dispatch {
    if (env.type === 'accepted') {
      commandToOperation.set(env.command_id, env.operation_id);
      flushBuffer(env.operation_id, env.command_id);
      return { kind: 'operation', operation_id: env.operation_id };
    }

    const operationId =
      env.operation_id ?? (env.command_id ? commandToOperation.get(env.command_id) : undefined);

    if (operationId && operations.has(operationId)) {
      deliver(operations.get(operationId)!, env);
      return { kind: 'operation', operation_id: operationId };
    }

    // Not yet resolvable. Buffer it (if it carries an identity we can key
    // on) and log it as an orphan; never drop it silently.
    if (env.operation_id) {
      const list = bufferedByOperation.get(env.operation_id) ?? [];
      list.push(env);
      bufferedByOperation.set(env.operation_id, list);
      recordOrphan(env, 'unmapped-operation');
      return { kind: 'orphan', reason: 'unmapped-operation' };
    }
    if (env.command_id) {
      const list = bufferedByCommand.get(env.command_id) ?? [];
      list.push(env);
      bufferedByCommand.set(env.command_id, list);
      recordOrphan(env, 'unmapped-command');
      return { kind: 'orphan', reason: 'unmapped-command' };
    }
    recordOrphan(env, 'no-identity');
    return { kind: 'orphan', reason: 'no-identity' };
  }

  function handle(operationId: string): OperationHandle {
    const state = ensureOperation(operationId);
    return {
      [Symbol.asyncIterator](): AsyncIterator<OperationItem> {
        return {
          next(): Promise<IteratorResult<OperationItem>> {
            if (state.queue.length > 0) {
              const value = state.queue.shift()!;
              return Promise.resolve({ value, done: false });
            }
            if (state.ended || state.cancelled) {
              return Promise.resolve({ value: undefined, done: true });
            }
            return new Promise<IteratorResult<OperationItem>>((resolve) => {
              state.waiters.push(resolve);
            });
          },
          return(): Promise<IteratorResult<OperationItem>> {
            state.cancelled = true;
            return Promise.resolve({ value: undefined, done: true });
          },
        };
      },
    };
  }

  function cancelHandle(operationId: string): void {
    const state = operations.get(operationId);
    if (!state) return;
    state.cancelled = true;
    state.ended = true;
    const waiters = state.waiters.splice(0, state.waiters.length);
    for (const waiter of waiters) {
      waiter({ value: undefined, done: true });
    }
    state.queue.length = 0;
  }

  function orphans(): readonly OrphanRecord[] {
    return orphanLog;
  }

  return { ingest, handle, cancelHandle, orphans };
}

// tsc-checked usage sketch (not executed; see task report for what was not
// observed at runtime): tracker.ingest({type:'stream',operation_id:'op-1',
// sequence:0}) before the matching 'accepted' buffers as an orphan; once
// {type:'accepted',command_id:'cmd-1',operation_id:'op-1'} arrives it is
// replayed into handle('op-1'); a later sequence:2 (expected 1) yields a
// sequence-gap item before its own stream item; {type:'result',...} ends
// the AsyncIterable.
