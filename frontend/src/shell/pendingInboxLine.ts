// The person's message waiting for the agent is one dimmed line above the
// composer, as in other agent harnesses: "You", the first line of its text,
// and one state word. The host's delivery bookkeeping (start checks, claim recovery,
// hand-off confirmation) is never a word on the row. Pure: no React, no host.

/** Causes of an item stopped before it was handed to the model. */
const STOPPED_CAUSES: readonly string[] = ['ERR-CANCELLED', 'cancelled_before_handoff'];

/** Characters of the first line shown before it is cut with an ellipsis. */
export const QUEUED_LINE_LIMIT = 120;

interface ItemState { readonly state: string; readonly cause?: string }

export function inboxDeliveryUncertain(item: ItemState): boolean {
  return ['host_interrupted_delivery_unknown', 'provider_handoff_unconfirmed'].includes(item.cause ?? '');
}

// Bridge error codes describe host replies. Transport errors leave the row
// queued unless the transport knows it never posted the request.
export function submissionFailure(code: string, unsent: boolean, earlierReplyMissing = false) {
  const refused = code.startsWith('ERR-') && !['ERR-ROUTE-UNAVAILABLE', 'ERR-UNSAFE-RETRY', 'ERR-CONVERSATION-BUSY'].includes(code);
  const replyMissing = earlierReplyMissing || (!unsent && !refused);
  const restorable = !replyMissing && (unsent || ['ERR-PROTOCOL-UNQUALIFIED', 'ERR-ATTACHMENT-STALE', 'ERR-CONVERSATION-MISSING'].includes(code));
  return { refused, replyMissing, restorable, retryable: !refused };
}

/** "Queued" for as long as the item waits to be delivered, whatever the host
 * is checking about it; a failed item keeps its failure text. */
export function queuedStateWord(item: ItemState): string {
  if (item.state === 'failed') return STOPPED_CAUSES.includes(item.cause ?? '') ? 'Stopped' : 'Delivery failed';
  if (item.state === 'removed') return 'Removed';
  return item.state === 'cancelled' ? 'Stopped' : 'Queued';
}

/** The glyph beside the word: every waiting item shares the pending glyph. */
export function queuedGlyphState(item: ItemState): 'pending' | 'failed' | 'cancelled' {
  if (item.state === 'failed') return STOPPED_CAUSES.includes(item.cause ?? '') ? 'cancelled' : 'failed';
  return item.state === 'removed' || item.state === 'cancelled' ? 'cancelled' : 'pending';
}

/** Only the person's own waiting messages are drawn in the chat. Input from a
 * worker, another agent, a job, a goal or a wake is the agent's input: it is
 * not drawn in the chat while it waits (that work is seen on the Board and in
 * Jobs), and is drawn in the transcript once delivered, as before. */
export function queuedInChat(origin: string): boolean {
  return origin === 'operator';
}

const LINE_MARKER = /^(?:#{1,6}\s+|>\s?|[-*+]\s+|\d+[.)]\s+)/;

/** The first line with words in it, as plain text: markdown line markers and
 * emphasis dropped, whitespace collapsed, code fences skipped. An ellipsis
 * says more follows, whether the line was cut or later lines exist. */
export function queuedFirstLine(text: string, limit = QUEUED_LINE_LIMIT): string {
  const lines = text.split(/\r?\n/).filter((line) => !line.trim().startsWith('```'))
    .map((line) => line.trim().replace(LINE_MARKER, '').replace(/\*\*|__|`/g, '').replace(/\s+/g, ' ').trim())
    .filter((line) => line !== '');
  if (lines.length === 0) return '';
  const chars = Array.from(lines[0]);
  if (chars.length > limit) return `${chars.slice(0, Math.max(1, limit - 1)).join('').trimEnd()}…`;
  return lines.length > 1 ? `${lines[0]}…` : lines[0];
}

/** What the line shows: the first line of text, or what is attached when
 * there is no text. */
export function queuedPreview(text: string, images = 0, files = 0): string {
  const line = queuedFirstLine(text);
  if (line !== '') return line;
  const parts = [images > 0 ? `${images} image${images === 1 ? '' : 's'}` : '', files > 0 ? `${files} file${files === 1 ? '' : 's'}` : '']
    .filter((part) => part !== '');
  return parts.length > 0 ? `${parts.join(', ')} attached` : '';
}
