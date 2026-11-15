import type { ConversationBranchReceipt } from '../bridge/generated/conversationBranch.gen';
import type { OmittedParts } from './TranscriptMessageActions';

function size(bytes: number): string {
  if (bytes >= 1 << 20) return `${(bytes / (1 << 20)).toFixed(1)} MB`;
  if (bytes >= 1 << 10) return `${Math.round(bytes / (1 << 10))} KB`;
  return `${bytes} bytes`;
}

function plural(count: number, one: string, many: string): string {
  return `${count} ${count === 1 ? one : many}`;
}

/**
 * What the new branch tab tells the operator before the first send: what was
 * copied, which model it runs on, and what the host could not carry over.
 * Built only from the host's branch receipt and the source message's parts.
 */
export function branchNoticeText(title: string, throughGeneration: number, receipt: ConversationBranchReceipt | undefined,
  omitted: OmittedParts | undefined, editing: boolean): string {
  const parts: string[] = [];
  const copied = receipt?.copied_exchanges ?? throughGeneration;
  parts.push(copied === 0 ? `Opened ${title} with no earlier messages.`
    : `Opened ${title} with ${plural(copied, 'exchange', 'exchanges')}${receipt ? ` (about ${size(receipt.copied_bytes)} of history)` : ''}.`);
  if (editing) parts.push('Edit the message in the composer and send it; nothing is sent until you do.');
  if (omitted && omitted.images > 0) parts.push(`${plural(omitted.images, 'image', 'images')} from the original message ${omitted.images === 1 ? 'was' : 'were'} not carried over; attach ${omitted.images === 1 ? 'it' : 'them'} again if needed.`);
  if (omitted && omitted.files > 0) parts.push(`${plural(omitted.files, 'file', 'files')} from the original message ${omitted.files === 1 ? 'was' : 'were'} not carried over; attach ${omitted.files === 1 ? 'it' : 'them'} again if needed.`);
  if (omitted && omitted.other > 0) parts.push(`${plural(omitted.other, 'other attached part', 'other attached parts')} of the original message ${omitted.other === 1 ? 'was' : 'were'} not carried over.`);
  if (receipt?.model_choice_source === 'last_accepted' && receipt.vendor_model_id) parts.push(`It runs on ${receipt.vendor_model_id}, the model the source last used.`);
  if (receipt?.model_choice_source === 'none') parts.push('The source had no recorded model, so this branch uses your default model; check the model before sending.');
  if ((receipt?.source_checkpoint_generation ?? 0) > 0) {
    parts.push(`The source's context summary (through exchange ${receipt!.source_checkpoint_generation}) was not carried over, so the first message here sends the whole copied history; use Summarize context first if it is long.`);
  }
  return parts.join(' ');
}
