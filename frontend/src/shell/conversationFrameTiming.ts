import type { ConversationFrame } from '../bridge/generated/conversation.gen';
import { SchemaStreamEvent, streamDeltaOf } from '../bridge/streamDeltaClient';
import { Schema } from '../bridge/schemas';
import { payload, string } from './conversationFrameBasics';
import type { ShellMessage } from './transcriptModel';

/*
 * Times for transcript rows, read from the host frames' own created_at (stamped
 * when the host stored the frame). A tool row's start is its tool.started frame,
 * not the turn's accepted time. Nothing here invents a time: a call with no
 * frame in the retained log (a turn restored from a saved transcript) keeps
 * no start, and the row shows only what the saved record carries.
 */

export interface ToolTiming { readonly startedAt?: string; readonly completedAt?: string }

/**
 * When each tool call's tool.started (the LAST one wins) and tool.completed frames were recorded.
 * Ordinary providers announce a call while the model is still streaming it; the host's tool loop
 * announces it again the moment it runs it. The later frame is when the command actually started.
 */
export function toolTimings(frames: readonly ConversationFrame[]): ReadonlyMap<string, ToolTiming> {
  const out = new Map<string, ToolTiming>();
  for (const frame of frames) {
    if (frame.schema_version !== SchemaStreamEvent || frame.created_at === '') continue;
    const event = payload(frame); const type = string(event.event_type);
    if (type !== 'tool.started' && type !== 'tool.completed') continue;
    const id = string(streamDeltaOf(event).tool_call_id);
    if (id === '') continue;
    const prior = out.get(id) ?? {};
    if (type === 'tool.started') out.set(id, { ...prior, startedAt: frame.created_at });
    else if (type === 'tool.completed' && prior.completedAt === undefined) out.set(id, { ...prior, completedAt: frame.created_at });
  }
  return out;
}

export interface TurnTiming { readonly endedAt?: string; readonly running: boolean }

/** Per operation: when its terminal frame arrived, and whether the host still has it in flight. */
export function turnTimings(byOperation: ReadonlyMap<string, readonly ConversationFrame[]>, active: ReadonlySet<string>): ReadonlyMap<string, TurnTiming> {
  const out = new Map<string, TurnTiming>();
  for (const [id, frames] of byOperation) {
    const endedAt = turnEndedAt(frames);
    out.set(id, { ...(endedAt === undefined ? {} : { endedAt }), running: endedAt === undefined && active.has(id) });
  }
  return out;
}

/** Puts each call's own start and finish on its row, and each turn's end and liveness on its rows; saved rows included. Untouched rows come back as they were. */
export function withToolAndTurnTimings(messages: readonly ShellMessage[], tools: ReadonlyMap<string, ToolTiming>, turns: ReadonlyMap<string, TurnTiming>): ShellMessage[] {
  return messages.map((row) => {
    const message = withTurn(row, turns);
    let changed = false;
    const segments = message.segments.map((segment) => {
      if (segment.kind !== 'tool-call' || segment.toolCall.kind !== 'live-tool-call') return segment;
      const timing = tools.get(segment.toolCall.toolCallId);
      if (timing === undefined || (segment.toolCall.startedAt === timing.startedAt && segment.toolCall.completedAt === timing.completedAt)) return segment;
      changed = true;
      return { ...segment, toolCall: { ...segment.toolCall,
        ...(timing.startedAt === undefined ? {} : { startedAt: timing.startedAt }),
        ...(timing.completedAt === undefined ? {} : { completedAt: timing.completedAt }) } };
    });
    return changed ? { ...message, segments } : message;
  });
}

function withTurn(message: ShellMessage, turns: ReadonlyMap<string, TurnTiming>): ShellMessage {
  const chronology = message.chronology;
  const turn = chronology?.operationId === undefined ? undefined : turns.get(chronology.operationId);
  if (chronology === undefined || turn === undefined || (chronology.endedAt === turn.endedAt && chronology.running === turn.running)) return message;
  return { ...message, chronology: { ...chronology, ...(turn.endedAt === undefined ? {} : { endedAt: turn.endedAt }), running: turn.running } };
}

/** When the turn's first terminal frame was recorded; undefined while it runs. */
export function turnEndedAt(frames: readonly ConversationFrame[]): string | undefined {
  const terminal = new Set<string>(['gormlin.message.result.v1', 'gormlin.message.error.v1', Schema.OrphanReleased, Schema.NativeOrphanAbandoned]);
  return frames.find((frame) => terminal.has(frame.schema_version) && frame.created_at !== '')?.created_at;
}

/** Stamps each retained row with the time of the frame that made it (born[i] belongs to rows[i]). */
export function withRowTimes(rows: readonly ShellMessage[], born: readonly string[]): ShellMessage[] {
  return rows.map((row, index) => born[index] && row.chronology !== undefined
    ? { ...row, chronology: { ...row.chronology, rowAt: born[index] } } : row);
}
