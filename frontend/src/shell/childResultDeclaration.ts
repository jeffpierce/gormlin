import type { InboxChildResultKind } from '../bridge/generated/conversationInbox.gen';
import { ChildResultDeliveryShape, ChildResultInputSchema, type ChildResultInput, type Outcome } from '../bridge/generated/childResult.gen';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import { resultBlocks, type ToolResultBlock } from './transcriptModel';

const KIND: InboxChildResultKind = 'child_result.v1';
// Exhaustive over the generated union, so a new host outcome fails tsc here.
const OUTCOMES: Record<Outcome, true> = { completed: true, failed: true, cancelled: true, held: true, interrupted: true };

/** What the card shows, derived from the item's own Content on each render. */
export interface ChildResultFacts {
  readonly resultID: string;
  readonly outcome: Outcome;
  readonly finalText: string;
  readonly images: readonly Extract<ToolResultBlock, { kind: 'image' }>[];
  readonly note: string;
  readonly toolCalls: number;
  /** Quiet turns the host folded into this result: turns the child ended with no text while its own work ran. */
  readonly quietTurns: number;
  /** The child's standing agent id, shown until its label is read. */
  readonly agentID: string;
  /** A recorded decision about one dispatch, not the child's overall state. */
  readonly admissionDecision?: { readonly label: string; readonly reason: string };
}

export type ChildResultDecode =
  | { readonly ok: true; readonly facts: ChildResultFacts }
  | { readonly ok: false; readonly cause: string; readonly resultID?: string };

type Delivered = ChildResultInput['observation'];
const object = (value: unknown): Record<string, unknown> | undefined =>
  typeof value === 'object' && value !== null && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
const shown = (value: unknown): string => (JSON.stringify(value) ?? String(value)).slice(0, 80);
const count = (value: unknown): value is number => typeof value === 'number' && Number.isSafeInteger(value) && value >= 0;

/** The host declared an inbox item a child result (InboxItem.child_result, or a
 * control link's inbox_child_result: kind and result_id only). Decode the
 * item's own Content as that declared kind, the host's ChildResultInput in the
 * final_text_only.v1 shape. Text without a declaration is never decoded. */
export function decodeChildResult(declaration: unknown, content: string): ChildResultDecode {
  const marker = object(declaration);
  if (marker === undefined) return { ok: false, cause: 'the declaration is not an object' };
  const id = marker.result_id;
  const resultID = typeof id === 'string' && id !== '' && id.length <= 512 ? id : undefined;
  const fail = (cause: string): ChildResultDecode => ({ ok: false, cause, resultID });
  if (marker.kind !== KIND) return fail(`unknown kind ${shown(marker.kind)}`);
  if (resultID === undefined) return fail('it has no result_id');
  let parsed: unknown;
  try { parsed = JSON.parse(content); } catch { return fail('its content is not the delivered JSON'); }
  const input = object(parsed) as Partial<ChildResultInput> | undefined;
  if (input?.schema_version !== ChildResultInputSchema) return fail(`its content has schema ${shown(input?.schema_version)}`);
  const observation = object(input.observation) as Partial<Delivered> | undefined;
  if (observation === undefined || observation.result_id !== resultID) return fail(`its content belongs to result ${shown(observation?.result_id)}`);
  const outcome = observation.outcome;
  if (typeof outcome !== 'string' || !Object.prototype.hasOwnProperty.call(OUTCOMES, outcome)) return fail(`unknown outcome ${shown(outcome)}`);
  const transcript = object(observation.transcript) as Partial<Delivered['transcript']> | undefined;
  if (transcript === undefined) return fail('it was delivered as the full transcript, before final_text_only.v1');
  if (transcript.delivery !== ChildResultDeliveryShape) return fail(`unknown delivery ${shown(transcript.delivery)}`);
  if (!count(transcript.tool_calls)) return fail('tool_calls is not a count');
  if (transcript.final_text_note !== undefined && typeof transcript.final_text_note !== 'string') return fail('final_text_note is not text');
  const quiet = observation.quiet_turns;
  if (quiet !== undefined && !count(object(quiet)?.count)) return fail('quiet_turns has no count');
  const blocks = object(observation.response)?.blocks;
  if (observation.response !== undefined && !Array.isArray(blocks)) return fail('its response has no blocks');
  const responseImages = resultBlocks(observation.response).filter((block): block is Extract<ToolResultBlock, { kind: 'image' }> => block.kind === 'image');
  const texts = (Array.isArray(blocks) ? blocks : []).map(object)
    .filter((block) => block?.type === 'text' && typeof block.text === 'string').map((block) => block!.text as string);
  const agentID = typeof object(observation.child)?.standing_agent_id === 'string' ? object(observation.child)!.standing_agent_id as string : '';
  const source = object(observation.source);
  let admissionDecision: ChildResultFacts['admissionDecision'];
  if (source?.kind === 'admission_decision') {
    if (typeof source.operation_id !== 'string' || !source.operation_id || typeof source.receipt_id !== 'string' || !source.receipt_id ||
        typeof source.decision_command_id !== 'string' || !source.decision_command_id || typeof observation.decision_id !== 'string' || !observation.decision_id) {
      return fail('its dispatch decision identity is incomplete');
    }
    if (outcome === 'completed' || observation.response !== undefined) return fail('its dispatch decision contains an unexpected completion or response');
    const error = object(observation.error);
    const hold = object(observation.hold);
    const errorMessage = typeof error?.message === 'string' ? error.message.trim() : '';
    const holdReason = typeof hold?.reason === 'string' ? hold.reason.trim() : '';
    const held = hold !== undefined && (outcome === 'held' || error === undefined);
    admissionDecision = { label: held ? 'Earlier dispatch held' : error !== undefined ? 'Earlier dispatch refused' : 'Earlier dispatch not admitted',
      reason: (held ? holdReason || errorMessage : errorMessage || holdReason) || 'No reason was recorded for this dispatch decision.' };
  }
  return { ok: true, facts: { resultID, outcome: outcome as Outcome, finalText: texts.join('\n'), images: responseImages, note: transcript.final_text_note ?? '', toolCalls: transcript.tool_calls, quietTurns: quiet?.count ?? 0, agentID, admissionDecision } };
}

const reported = new Set<string>();

/** WARN receipt for a declared child result the transcript cannot draw; once
 * per item and cause per session, at most 256 remembered. */
export function reportUndecodableChildResult(itemID: string, failure: { readonly cause: string; readonly resultID?: string }): void {
  const key = `${itemID}\u0000${failure.cause}`;
  if (reported.has(key)) return;
  if (reported.size >= 256) reported.delete(reported.values().next().value!);
  reported.add(key);
  reportActiveUIEvent({ level: 'warn', event: 'transcript.child_result_undecodable', surface: 'chat', cause: failure.cause,
    fields: { module: 'shell.transcript', result_id: failure.resultID ?? '', item_id: itemID, decision: 'show_cause_and_raw_text' } });
}
