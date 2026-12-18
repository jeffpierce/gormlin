import type { ConversationFrame } from '../bridge/generated/conversation.gen';
import { mergeControllerFrames, type ConversationController } from './conversationControllerState';
import { sameConversationFrame } from './sameConversationFrame';

export interface JournalPageMerge {
  readonly controller: ConversationController;
  readonly scanOnly: boolean;
}

/** Keep a cursor-only durable replay out of the transcript projection. */
export function mergeJournalPage(item: ConversationController, frames: readonly ConversationFrame[], scannedThrough?: number): JournalPageMerge {
  const unchanged = frames.every((frame) => {
    const known = item.frameLog.find((candidate) => candidate.frame_id === frame.frame_id);
    return known !== undefined && sameConversationFrame(known, frame);
  });
  const advancedCursor = scannedThrough !== undefined && scannedThrough > item.scannedSequence;
  const base = advancedCursor ? { ...item, scannedSequence: scannedThrough } : item;
  if (!unchanged) return { controller: mergeControllerFrames(base, frames, advancedCursor), scanOnly: false };
  if (scannedThrough === undefined || scannedThrough <= item.scannedSequence) return { controller: item, scanOnly: false };

  let through = Math.max(item.snapshotSequence, scannedThrough, item.throughSequence);
  for (const frame of item.frameLog) {
    if (frame.conversation_sequence <= through) continue;
    if (frame.conversation_sequence !== through + 1) break;
    through = frame.conversation_sequence;
  }
  const projectionAdvances = item.frameLog.some((frame) => frame.conversation_sequence > item.throughSequence
    && frame.conversation_sequence <= through);
  if (projectionAdvances) return { controller: mergeControllerFrames(base, frames, true), scanOnly: false };
  return { controller: { ...item, scannedSequence: scannedThrough, throughSequence: through,
    stale: item.frameLog.some((frame) => frame.conversation_sequence > through) ? `Waiting for saved frame ${through + 1}.` : null }, scanOnly: true };
}
