import type { StreamDelta } from './schemas.wire-detail';

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null;

// Narrow the live tracker's unknown event/delta pair to the StreamDelta contract.
export function parseStreamDelta(eventType: unknown, delta: unknown): StreamDelta | null {
  if (typeof eventType !== 'string') return null;
  switch (eventType) {
    case 'message.started':
    case 'message.completed':
    case 'message.failed':
    case 'message.cancelled':
      return { event_type: eventType, delta: isRecord(delta) ? delta : {} };
    case 'content.delta':
    case 'reasoning.delta': {
      const text = isRecord(delta) && typeof delta.text === 'string' ? delta.text : '';
      return { event_type: eventType, delta: { text } };
    }
    case 'tool.started': {
      if (!isRecord(delta)) return null;
      const tool_call_id = typeof delta.tool_call_id === 'string' ? delta.tool_call_id : '';
      const name = typeof delta.name === 'string' ? delta.name : '';
      if (tool_call_id === '' || name === '') return null;
      const action = typeof delta.action === 'string' ? delta.action : undefined;
      const target = typeof delta.target === 'string' ? delta.target : undefined;
      return { event_type: eventType, delta: { tool_call_id, name, arguments: delta.arguments,
        ...(action === undefined ? {} : { action }), ...(target === undefined ? {} : { target }),
        ...(delta.status === true ? { status: true } : {}) } };
    }
    case 'tool.progress': {
      if (!isRecord(delta)) return null;
      const tool_call_id = typeof delta.tool_call_id === 'string' ? delta.tool_call_id : '';
      if (tool_call_id === '') return null;
      const note = typeof delta.note === 'string' ? delta.note : '';
      return { event_type: eventType, delta: { tool_call_id, note, ...(delta.status === true ? { status: true } : {}) } };
    }
    case 'tool.completed': {
      if (!isRecord(delta)) return null;
      const tool_call_id = typeof delta.tool_call_id === 'string' ? delta.tool_call_id : '';
      if (tool_call_id === '') return null;
      const duration_ms = typeof delta.duration_ms === 'number' ? delta.duration_ms : null;
      const error = isRecord(delta.error) ? (delta.error as unknown as { code: string; message: string }) : null;
      const result = delta.result === undefined ? null : delta.result;
      if (delta.duration_ms != null && (duration_ms === null || !Number.isFinite(duration_ms) || duration_ms < 0)) return null;
      if (delta.error != null && (error === null || typeof error.code !== 'string' || error.code.length === 0 || typeof error.message !== 'string')) return null;
      if ((result !== null) === (error !== null)) return null;
      return { event_type: eventType, delta: { tool_call_id, result, error, duration_ms, ...(delta.status === true ? { status: true } : {}) } };
    }
    default:
      return null;
  }
}
