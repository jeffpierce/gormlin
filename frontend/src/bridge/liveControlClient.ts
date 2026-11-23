import { SchemaLiveControlCommand, SchemaLiveControlHistory, SchemaLiveControlQuery, SchemaLiveControlRead } from './generated/liveControl.gen';
import type { LiveControlAction, LiveControlReply } from './generated/liveControl.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

/**
 * What the page sends to act on a worker: the operation, and for a detach the
 * waiting command (job_id or waiter_id). The host finds the live owner and
 * waiter itself when it acts, so nothing read earlier is echoed back.
 */
export type LiveControlInput = Readonly<{
  command_id: string; operation_id: string; action: LiveControlAction; text?: string; job_id?: string; waiter_id?: string;
}>;
export type LiveControlHistoryQuery = Readonly<{ operation_id: string; usage_attempt_id?: string; limit?: number }>;
export interface LiveControlClient {
  queryLiveControl(operationId: string): Promise<LiveControlReply>;
  controlLive(command: LiveControlInput): Promise<LiveControlReply>;
  readLiveControl(commandId: string): Promise<LiveControlReply>;
  liveControlHistory(query: LiveControlHistoryQuery): Promise<LiveControlReply>;
}

// A reply is a record of what the host saw; it is frozen on arrival so nothing
// here edits it.
function freeze<T>(value: T): T {
  if (value !== null && typeof value === 'object' && !Object.isFrozen(value)) {
    Object.values(value).forEach(freeze); Object.freeze(value);
  }
  return value;
}

// Replies come from Gormlin's own host and are typed by the generated wire layer
// (go run ./tools/wiregen), so they are not re-validated here.
export function liveControlRequests(request: Request): LiveControlClient {
  return {
    queryLiveControl: async (operationId) => freeze((await request('query', SchemaLiveControlQuery, { operation_id: operationId }, [SchemaLiveControlQuery], 10_000)) as LiveControlReply),
    controlLive: async (input) => freeze((await request('command', SchemaLiveControlCommand, { ...input }, [SchemaLiveControlCommand], 60_000)) as LiveControlReply),
    readLiveControl: async (commandId) => freeze((await request('query', SchemaLiveControlRead, { command_id: commandId }, [SchemaLiveControlRead], 10_000)) as LiveControlReply),
    liveControlHistory: async (query) => freeze((await request('query', SchemaLiveControlHistory, { ...query }, [SchemaLiveControlHistory], 10_000)) as LiveControlReply),
  };
}
