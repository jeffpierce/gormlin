import { SchemaViewerFramePage, type ConversationAttachment, type ConversationFrame, type ViewerFramePage } from '../bridge/generated/conversation.gen';
import type { HostClient } from '../bridge/client';
import type { ConversationController } from './conversationControllerState';
import { isObject } from '../bridge/clientTypes';

function readViewerFramePage(value: unknown): ViewerFramePage | null {
  if (!isObject(value) || !isObject(value.page) || !isObject(value.page.attachment)) return null;
  const after = value.after_sequence, through = value.page.through_sequence;
  const { attachment, frames } = value.page;
  if (typeof after !== 'number' || !Number.isSafeInteger(after) || after < 0
    || typeof through !== 'number' || !Number.isSafeInteger(through) || through <= after
    || typeof value.page.has_more !== 'boolean' || typeof attachment.conversation_id !== 'string'
    || typeof attachment.attachment_id !== 'string' || typeof attachment.endpoint_id !== 'string'
    || typeof attachment.attachment_revision !== 'number' || !Number.isSafeInteger(attachment.attachment_revision)
    || attachment.closed !== false || !Array.isArray(frames)) return null;
  let previous = after;
  for (const frame of frames) {
    if (!isObject(frame) || frame.conversation_id !== attachment.conversation_id
      || typeof frame.conversation_sequence !== 'number' || !Number.isSafeInteger(frame.conversation_sequence)
      || frame.conversation_sequence <= previous || frame.conversation_sequence > through
      || typeof frame.frame_id !== 'string' || typeof frame.operation_id !== 'string'
      || typeof frame.schema_version !== 'string' || !isObject(frame.payload)) return null;
    previous = frame.conversation_sequence;
  }
  return value as unknown as ViewerFramePage;
}

function isViewerAttachment(current: ConversationAttachment | null, received: ConversationAttachment): boolean {
  return current !== null && current.attachment_id === received.attachment_id
    && current.attachment_revision === received.attachment_revision && current.endpoint_id === received.endpoint_id
    && current.conversation_id === received.conversation_id && !current.closed;
}

export function subscribeViewerFramePages(client: HostClient,
  openedController: (id: string) => ConversationController | undefined,
  ingest: (id: string, frames: readonly ConversationFrame[], through: number) => void,
  replay: (id: string) => void, acknowledge: (id: string) => Promise<void>): () => void {
  return client.subscribeEvents((event) => {
    if (event.schema_version !== SchemaViewerFramePage) return;
    const pushed = readViewerFramePage(event.payload);
    if (pushed === null) { console.warn('conversation.viewer_frame_page.invalid'); return; }
    const { page, after_sequence: after } = pushed, id = page.attachment.conversation_id;
    const item = openedController(id);
    if (!item || !isViewerAttachment(item.attachment, page.attachment)) return;
    if (!item.hydrated || after > item.scannedSequence) { replay(id); return; }
    if (page.through_sequence <= item.scannedSequence) return;
    ingest(id, page.frames, page.through_sequence);
    void acknowledge(id).catch(() => { console.warn('conversation.viewer_frame_page.ack_failed'); });
  });
}