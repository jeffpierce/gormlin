import type { InboxChildResult, InboxChildResultKind, Outcome } from '../bridge/generated/conversationInbox.gen';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';

const KIND: InboxChildResultKind = 'child_result.v1';
// Exhaustive over the generated union, so a new host outcome fails tsc here.
const OUTCOMES: Record<Outcome, true> = { completed: true, failed: true, cancelled: true, held: true, interrupted: true };

export type ChildResultDeclaration =
  | { readonly ok: true; readonly card: InboxChildResult }
  | { readonly ok: false; readonly cause: string; readonly resultID?: string };

const object = (value: unknown): Record<string, unknown> | undefined =>
  typeof value === 'object' && value !== null && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
const optionalText = (value: unknown): boolean => value === undefined || typeof value === 'string';
const shown = (value: unknown): string => (JSON.stringify(value) ?? String(value)).slice(0, 80);

/** The host declared an inbox item a child result (InboxItem.child_result or a
 * control link's inbox_child_result). Decode that declaration; the item's own
 * text is never read to find out what it is. */
export function decodeChildResult(value: unknown): ChildResultDeclaration {
  const marker = object(value);
  if (marker === undefined) return { ok: false, cause: 'the declaration is not an object' };
  const id = marker.result_id;
  const resultID = typeof id === 'string' && id !== '' && id.length <= 512 ? id : undefined;
  const fail = (cause: string): ChildResultDeclaration => ({ ok: false, cause, resultID });
  if (marker.kind !== KIND) return fail(`unknown kind ${shown(marker.kind)}`);
  if (resultID === undefined) return fail('it has no result_id');
  if (typeof marker.agent !== 'string' || marker.agent === '') return fail('it names no agent');
  if (typeof marker.outcome !== 'string' || !Object.prototype.hasOwnProperty.call(OUTCOMES, marker.outcome)) return fail(`unknown outcome ${shown(marker.outcome)}`);
  if (!optionalText(marker.title) || !optionalText(marker.final_text) || !optionalText(marker.final_text_note)) return fail('a text field is not text');
  if (typeof marker.tool_calls !== 'number' || !Number.isSafeInteger(marker.tool_calls) || marker.tool_calls < 0) return fail('tool_calls is not a count');
  return { ok: true, card: marker as unknown as InboxChildResult };
}

const reported = new Set<string>();

/** WARN receipt for a declared child result the transcript cannot draw; once per item and cause. */
export function reportUndecodableChildResult(itemID: string, failure: { readonly cause: string; readonly resultID?: string }): void {
  const key = `${itemID}\u0000${failure.cause}`;
  if (reported.has(key)) return;
  if (reported.size >= 256) reported.delete(reported.values().next().value!);
  reported.add(key);
  reportActiveUIEvent({ level: 'warn', event: 'transcript.child_result_undecodable', surface: 'chat', cause: failure.cause,
    fields: { module: 'shell.transcript', result_id: failure.resultID ?? '', item_id: itemID, decision: 'show_cause_and_raw_text' } });
}
