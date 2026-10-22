import { Schema } from './schemas';
import type { JobWaiterTarget, LiveControlAction, LiveControlClient, LiveControlCommand, LiveControlReceipt, LiveControlReply, LiveControlResult, LiveControlTarget } from './liveControlWire';

type ObjectValue = Record<string, unknown>;
type Request = (kind: string, schema: string, payload: ObjectValue, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
const object = (value: unknown): ObjectValue => {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error('Malformed worker control object.');
  return value as ObjectValue;
};
const string = (value: unknown, nonblank = false): string => {
  if (typeof value !== 'string' || (nonblank && value.trim() === '')) throw new Error('Malformed worker control identity or state.');
  return value;
};
const boolean = (value: unknown): boolean => {
  if (typeof value !== 'boolean') throw new Error('Malformed worker control observation.');
  return value;
};
const integer = (value: unknown, minimum = 0): number => {
  if (!Number.isSafeInteger(value) || (value as number) < minimum) throw new Error('Malformed worker control generation.');
  return value as number;
};
function freeze<T>(value: T): T {
  if (value !== null && typeof value === 'object' && !Object.isFrozen(value)) {
    Object.values(value).forEach(freeze); Object.freeze(value);
  }
  return value;
}
function action(value: unknown): LiveControlAction {
  if (value !== 'stop' && value !== 'steer' && value !== 'detach') throw new Error('Malformed worker control action.');
  return value;
}
function target(value: unknown): LiveControlTarget {
  const x = object(value); string(x.operation_id, true); string(x.usage_attempt_id, true); integer(x.control_generation, 1);
  const provider = object(x.provider);
  string(provider.participant_id); integer(provider.revision); string(provider.reason); object(provider.provider_session);
  if (!['', 'pending_thread', 'pending_turn', 'live', 'stopping', 'terminal', 'uncertain'].includes(string(provider.phase))) throw new Error('Malformed worker phase.');
  boolean(provider.can_steer); boolean(provider.can_interrupt);
  if (provider.can_steer) {
    if (provider.phase !== 'live' || !provider.participant_id || provider.revision === 0) throw new Error('Unqualified native steering capability.');
    const session = object(provider.provider_session); string(session.provider_session_id, true); string(session.provider_turn_id, true);
  }
  if (x.foreground_waiters !== undefined) {
    if (!Array.isArray(x.foreground_waiters)) throw new Error('Malformed foreground waiter list.');
    x.foreground_waiters.forEach(waiter);
  }
  // Validation does not project/rebuild the object: unknown immutable target
  // coordinates remain byte-value equivalent when serialized for the host CAS.
  return freeze(x) as LiveControlTarget;
}
function waiter(value: unknown): JobWaiterTarget {
  const x = object(value);
  string(x.job_id, true); string(x.job_attempt_id, true); string(x.waiter_id, true); integer(x.revision, 1);
  return x as JobWaiterTarget;
}
function result(value: unknown): LiveControlResult {
  const x = object(value); string(x.state);
  for (const name of ['local_cancellation_requested', 'issued', 'acknowledged', 'terminal_observed', 'no_effect']) boolean(x[name]);
  for (const name of ['terminal_status', 'reason', 'returned_turn_id', 'finished_at']) if (x[name] !== undefined) string(x[name]);
  if (x.detach !== undefined) {
    const d = object(x.detach); object(d.job); waiter(d.waiter); object(d.action); boolean(d.replayed);
  }
  return freeze(x) as LiveControlResult;
}
function command(value: unknown): LiveControlCommand {
  const x = object(value);
  string(x.command_id, true); string(x.receipt_id, true); action(x.action); target(x.target);
  string(x.state, true); string(x.created_at, true); string(x.updated_at, true); boolean(x.replayed);
  if (x.text !== undefined) string(x.text);
  if (x.waiter !== undefined) waiter(x.waiter);
  if (x.result !== undefined && x.result !== null) result(x.result);
  return freeze(x) as LiveControlCommand;
}
function receipt(value: unknown): LiveControlReceipt {
  const x = object(value); string(x.command_id, true); string(x.receipt_id, true); action(x.action);
  target(x.target); string(x.state, true); string(x.created_at, true); result(x.result);
  if (x.waiter !== undefined) waiter(x.waiter);
  for (const name of ['text', 'updated_at', 'finished_at']) if (x[name] !== undefined) string(x[name]);
  return freeze(x) as LiveControlReceipt;
}
function reply(value: unknown): LiveControlReply {
  const x = object(value);
  if (x.command_id !== undefined) string(x.command_id, true);
  if (x.target !== undefined) target(x.target);
  if (x.command !== undefined) command(x.command);
  if (x.receipts !== undefined) {
    if (!Array.isArray(x.receipts) || x.receipts.length > 128) throw new Error('Malformed worker control history.');
    x.receipts.forEach(receipt);
  }
  if (x.error !== undefined) { const e = object(x.error); string(e.code, true); string(e.message, true); }
  return freeze(x) as LiveControlReply;
}
function checkedCommand(value: unknown, commandId: string): LiveControlReply {
  const next = reply(value);
  if ((next.command_id !== undefined && next.command_id !== commandId) || (next.command && next.command.command_id !== commandId)) throw new Error('Worker control command identity changed.');
  if (!next.command && !next.error) throw new Error('Worker control command receipt is missing.');
  return next;
}

export function liveControlRequests(request: Request): LiveControlClient {
  return {
    queryLiveControl: async (operationId) => {
      const next = reply(await request('query', Schema.LiveControlQuery, { operation_id: operationId }, [Schema.LiveControlQuery], 10_000));
      if ((!next.target && !next.error) || (next.target && next.target.operation_id !== operationId)) throw new Error('Worker control target identity is unavailable.');
      return next;
    },
    controlLive: async (input) => {
      const next = checkedCommand(await request('command', Schema.LiveControlCommand, { ...input }, [Schema.LiveControlCommand], 60_000), input.command_id);
      if (next.command && (next.command.action !== input.action || next.command.target.operation_id !== input.target.operation_id || next.command.target.usage_attempt_id !== input.target.usage_attempt_id)) throw new Error('Worker control receipt target changed.');
      return next;
    },
    readLiveControl: async (commandId) => checkedCommand(await request('query', Schema.LiveControlRead, { command_id: commandId }, [Schema.LiveControlRead], 10_000), commandId),
    liveControlHistory: async (query) => {
      const next = reply(await request('query', Schema.LiveControlHistory, { ...query }, [Schema.LiveControlHistory], 10_000));
      if ((!next.receipts && !next.error) || next.receipts?.some((item) => item.target.operation_id !== query.operation_id || (query.usage_attempt_id && item.target.usage_attempt_id !== query.usage_attempt_id))) throw new Error('Worker control history target changed.');
      return next;
    },
  };
}
