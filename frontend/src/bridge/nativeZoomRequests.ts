import { Schema } from './schemaNames';
import type { ShellZoomReply, ShellZoomRequest } from './nativeZoomWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
type ObjectValue = Record<string, unknown>;

function object(value: unknown): ObjectValue {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error('Malformed shell zoom reply.');
  return value as ObjectValue;
}

function freezeRequest(input: ShellZoomRequest): ShellZoomRequest {
  if (input.action === 'restore') {
    if (Object.keys(input).some((key) => key !== 'action' && key !== 'level')
      || typeof input.level !== 'number' || !Number.isFinite(input.level)) throw new Error('Invalid shell zoom restore request.');
    return { action: input.action, level: input.level };
  }
  if (!['observe', 'in', 'out', 'reset'].includes(input.action) || 'level' in input
    || Object.keys(input).some((key) => key !== 'action')) throw new Error('Invalid shell zoom request.');
  return { action: input.action };
}

function parseReply(value: unknown, action: ShellZoomRequest['action']): ShellZoomReply {
  const reply = object(value);
  const expectedOutcome = action === 'observe' ? 'observed' : 'applied';
  // HostClient already correlated and checked the envelope schema. Its request
  // promise resolves only the payload, which has no duplicate schema field.
  if (reply.action !== action || reply.outcome !== expectedOutcome
    || typeof reply.level !== 'number' || !Number.isFinite(reply.level)
    || typeof reply.default_level !== 'number' || !Number.isFinite(reply.default_level)
    || typeof reply.factor !== 'number' || !Number.isFinite(reply.factor) || reply.factor <= 0
    || typeof reply.projection_epoch !== 'string' || reply.projection_epoch.length > 20
    || !/^(0|[1-9][0-9]*)$/.test(reply.projection_epoch)) {
    throw new Error('The native host returned an incomplete shell zoom observation.');
  }
  return { schema_version: Schema.ShellZoom, action, outcome: expectedOutcome, level: reply.level,
    default_level: reply.default_level, factor: reply.factor, projection_epoch: reply.projection_epoch };
}

export function nativeZoomRequests(request: Request) {
  return {
    shellZoom(input: ShellZoomRequest): Promise<ShellZoomReply> {
      const frozen = freezeRequest(input);
      return request('command', Schema.ShellZoom, frozen as unknown as ObjectValue, [Schema.ShellZoom], 15_000)
        .then((reply) => parseReply(reply, frozen.action));
    },
  };
}
