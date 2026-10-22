import type { ConversationPresentationUpdate } from '../bridge/conversationWire';
import type { ConversationMutationReply } from '../bridge/conversationWire';
import type { ConversationController } from './conversationControllerState';

export function applyPresentationUpdates(
  items: Record<string, ConversationController>,
  updates: readonly ConversationPresentationUpdate[] | undefined,
): Record<string, ConversationController> {
  if (updates === undefined || updates.length === 0) return items;
  let next = items;
  for (const update of updates) {
    const current = next[update.conversation_id];
    if (current === undefined || update.presentation_revision <= current.presentationRevision) continue;
    if (next === items) next = { ...items };
    next[update.conversation_id] = { ...current, muted: update.muted,
      presentationRevision: update.presentation_revision };
  }
  return next;
}

export function applyAcknowledgedTarget(
  item: ConversationController,
  mutation: ConversationMutationReply,
  attachmentId: string,
  attachmentRevision: number,
): ConversationController {
  if (item.attachment?.attachment_id !== attachmentId || item.attachment.attachment_revision !== attachmentRevision) return item;
  const revision = mutation.presentation_revision;
  if (typeof revision !== 'number' || revision <= item.presentationRevision || typeof mutation.muted !== 'boolean') return item;
  return { ...item, muted: mutation.muted, presentationRevision: revision };
}
