import type { TranscriptMessage, TranscriptSegment } from './Transcript';

const STOPPED_NOTE = '\n\nThis turn was stopped before it finished. The completed work above is kept.';

function outcomeValue(segment: TranscriptSegment): string | undefined {
  if (segment.kind !== 'tool-call' || !segment.toolCall || typeof segment.toolCall !== 'object') return undefined;
  const call = segment.toolCall as { kind?: string; outcome?: string };
  return call.kind === 'outcome' ? call.outcome : undefined;
}
const stoppedOutcome = (segment: TranscriptSegment): boolean => ['cancelled', 'interrupted'].includes(outcomeValue(segment) ?? '');

/** Omit only the exact host suffix corroborated by the same operation's typed
 * failed outcome. Assistant prose, user quotes and canonical records stay intact. */
function compactFailedMessages<T>(messages: readonly TranscriptMessage<T>[]): readonly TranscriptMessage<T>[] {
  const suffixes = new Map<string, string[]>();
  for (const message of messages) for (const segment of message.segments) {
    const operation = message.chronology?.operationId;
    if (!operation || segment.kind !== 'tool-call' || typeof segment.toolCall !== 'object' || segment.toolCall === null) continue;
    const call = segment.toolCall as { kind?: string; outcome?: string; error?: {
      code?: string; cause?: { type?: string }; references?: { operationId?: string };
    } };
    if (call.kind !== 'outcome') continue;
    suffixes.delete(operation);
    if (call.outcome !== 'failed' || !call.error?.code || call.error.references?.operationId !== operation) continue;
    // Every host note seam.RetainedInterruptedContent writes for a failed turn.
    const base = `\n\nThis turn ended with ${call.error.code} (${call.error.cause?.type || 'unknown'})`;
    suffixes.set(operation, [`${base}. The completed work above is kept.`, `${base} before any reply arrived.`,
      `${base}. The refused partial reply was discarded.`,
      `${base}. The refused partial reply was discarded. The completed work above is kept.`]);
  }
  return messages.flatMap((message): TranscriptMessage<T>[] => {
    const candidates = message.chronology?.operationId ? suffixes.get(message.chronology.operationId) : undefined;
    if (!candidates || message.role !== 'assistant') return [message];
    const segments = message.segments.flatMap((segment): TranscriptSegment<T>[] => {
      const suffix = segment.kind === 'text' ? candidates.find((candidate) => segment.text.endsWith(candidate)) : undefined;
      if (segment.kind !== 'text' || !suffix) return [segment];
      const text = segment.text.slice(0, -suffix.length);
      return text ? [{ ...segment, text }] : [];
    });
    return segments.length ? [{ ...message, segments }] : [];
  });
}

/** Join the saved terminal outcome to the existing message heading. The saved
 * transcript remains unchanged; only the exact old host-authored cancellation
 * suffix is omitted, and only for an operation with a recorded stop outcome. */
export function compactStoppedMessages<T>(messages: readonly TranscriptMessage<T>[]): {
  messages: readonly TranscriptMessage<T>[]; stoppedMessageIDs: ReadonlySet<string>;
} {
  const visibleMessages = compactFailedMessages(messages);
  const latestOutcomes = new Map<string, string>();
  for (const message of visibleMessages) for (const segment of message.segments) {
    const outcome = outcomeValue(segment);
    if (outcome !== undefined && message.chronology?.operationId) latestOutcomes.set(message.chronology.operationId, outcome);
  }
  const stoppedOperations = new Set([...latestOutcomes].filter(([, outcome]) => ['cancelled', 'interrupted'].includes(outcome)).map(([id]) => id));
  const stoppedMessageIDs = new Set<string>();
  const output: TranscriptMessage<T>[] = [];
  for (const message of visibleMessages) {
    const operation = message.chronology?.operationId;
    const stopped = operation !== undefined && stoppedOperations.has(operation);
    if (!stopped) { output.push(message); continue; }
    const segments = message.segments.filter((segment) => !stoppedOutcome(segment)).flatMap((segment): TranscriptSegment<T>[] => {
      if (message.role !== 'assistant' || segment.kind !== 'text' || !segment.text.endsWith(STOPPED_NOTE)) return [segment];
      const text = segment.text.slice(0, -STOPPED_NOTE.length);
      return text ? [{ ...segment, text }] : [];
    });
    if (segments.length > 0 || message.role === 'assistant') output.push({ ...message, segments });
  }
  for (const operation of stoppedOperations) {
    const candidates = output.filter((message) => message.role === 'assistant' && message.chronology?.operationId === operation);
    const content = candidates.filter((message) => message.segments.length > 0);
    const last = content[content.length - 1] ?? candidates[0];
    if (last) stoppedMessageIDs.add(last.id);
  }
  return { messages: output.filter((message) => message.segments.length > 0 || stoppedMessageIDs.has(message.id)), stoppedMessageIDs };
}

/** Inbox identity survives acceptance even when a single human input paints as
 * normal prose. Text equality is never used to suppress a message. */
export function representedInboxIDs(messages: readonly TranscriptMessage[]): ReadonlySet<string> {
  const ids = new Set<string>();
  const visit = (segments: readonly TranscriptSegment[]) => {
    for (const segment of segments) {
      if (segment.kind === 'inbox') segment.itemIDs.forEach((id) => ids.add(id));
      if (segment.kind === 'input-item') { ids.add(segment.itemID); visit(segment.segments); }
    }
  };
  for (const message of messages) { message.inboxItemIDs?.forEach((id) => ids.add(id)); visit(message.segments); }
  return ids;
}
