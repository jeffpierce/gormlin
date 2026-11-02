import type { ConversationFrame } from '../bridge/generated/conversation.gen';

type ObjectValue = Record<string, unknown>;
const object = (value: unknown): ObjectValue => value !== null && typeof value === 'object' && !Array.isArray(value) ? value as ObjectValue : {};
const blocks = (content: unknown): readonly unknown[] => Array.isArray(object(content).blocks) ? object(content).blocks as unknown[] : [];
const turns = (working: unknown): readonly ObjectValue[] => Array.isArray(object(working).turns) ? (object(working).turns as unknown[]).map(object) : [];
const computerCallID = (value: unknown): string | undefined => {
  const block = object(value); const call = object(block.tool_call);
  return block.type === 'tool_use' && call.name === 'computer_use' && typeof call.id === 'string' && call.id !== '' ? call.id : undefined;
};
const isComputerCall = (value: unknown): boolean => computerCallID(value) !== undefined;

/** Only canonical assistant work establishes scope; accepted user input does not. */
export function hasComputerUseWork(content: unknown, working?: unknown): boolean {
  return blocks(content).some(isComputerCall) || turns(working).some((turn) => turn.role === 'assistant' && blocks(turn.content).some(isComputerCall));
}

/** Host-registered starts are distinct from a provider's unexecuted proposal.
 * Stop, native ownership state and wall-clock time never change presentation. */
export function computerUseFrameScopes(frames: readonly ConversationFrame[]): ReadonlyMap<string, ReadonlySet<string>> {
  const result = new Map<string, Set<string>>();
  for (const frame of frames) {
    const outer = object(frame.payload); const event = object(outer.payload ?? outer);
    const host = object(event.tool_event); const delta = object(event.delta);
    const callID = delta.tool_call_id ?? object(object(blocks(delta).find(isComputerCall)).tool_call).id;
    if (frame.schema_version === 'gormlin.message.stream.v1' && event.event_type === 'tool.started'
      && host.name === 'computer_use' && typeof host.tool_call_id === 'string' && host.tool_call_id !== ''
      && host.tool_call_id === callID) {
      const calls = result.get(frame.operation_id) ?? new Set<string>();
      calls.add(host.tool_call_id); result.set(frame.operation_id, calls);
    }
    if (frame.schema_version === 'gormlin.message.result.v1') {
      for (const block of [...blocks(event.response), ...turns(event.working_turns).filter((turn) => turn.role === 'assistant').flatMap((turn) => blocks(turn.content))]) {
        const id = computerCallID(block); if (id === undefined) continue;
        const calls = result.get(frame.operation_id) ?? new Set<string>();
        calls.add(id); result.set(frame.operation_id, calls);
      }
    }
  }
  return result;
}

function reportSelection(working: unknown, reference: unknown): (block: unknown) => boolean {
  const ref = object(reference);
  if (ref.kind === 'working_turn' && Number.isSafeInteger(ref.working_turn_sequence)
    && Number(ref.working_turn_sequence) >= 0 && ref.provider_item_ids === undefined) {
    const matches = turns(working).filter((turn) => turn.sequence === ref.working_turn_sequence && turn.role === 'assistant');
    const selected = new Set(matches.length === 1 ? blocks(matches[0].content) : []);
    return (block) => selected.has(block);
  }
  if (ref.kind === 'provider_items' && ref.working_turn_sequence === undefined && Array.isArray(ref.provider_item_ids)
    && ref.provider_item_ids.length > 0 && ref.provider_item_ids.every((id) => typeof id === 'string' && id !== '')
    && new Set(ref.provider_item_ids).size === ref.provider_item_ids.length) {
    const ids = new Set(ref.provider_item_ids);
    return (block) => ids.has(object(block).provider_item_id);
  }
  return () => false;
}

/** A render-only view of canonical content. Keep original objects/history intact;
 * select report bytes by host-qualified identity, never text or position guesses. */
export function computerUsePresentation(content: unknown, working: unknown, reference: unknown, outcome: unknown, established = false, observedCalls: ReadonlySet<string> = new Set()): {
  readonly computerUse: boolean; readonly content: unknown;
} {
  const computerUse = established || hasComputerUseWork(content, working);
  if (!computerUse) return { computerUse, content };
  // New completed operations always carry a reference, including explicit
  // unavailable. An absent legacy reference cannot identify its final report:
  // preserve access to the old reply rather than guessing or making it vanish.
  if (outcome === 'completed' && reference == null) return { computerUse, content };
  const source = blocks(content);
  const hiddenCalls = new Set<unknown>([...observedCalls, ...source.filter(isComputerCall).map(computerCallID)]);
  // Older control turns have command/receipt links rather than inbox item IDs.
  // Their actual user text/images remain visible without inventing inbox IDs.
  const controls = new Set(turns(working).filter((turn) => turn.role === 'user' && turn.sequence !== 0).flatMap((turn) => blocks(turn.content)));
  const report = outcome === 'completed' ? reportSelection(working, reference) : () => false;
  return { computerUse, content: { blocks: source.filter((raw) => {
    const block = object(raw);
    if (report(raw)) return block.type === 'text' || block.type === 'image';
    if (block.type === 'gormlin_inbox') return true;
    if (block.type === 'tool_use') return !isComputerCall(block);
    if (block.type === 'tool_result') return !hiddenCalls.has(object(block.tool_result).tool_call_id);
    return (block.type === 'text' || block.type === 'image') && controls.has(raw);
  }) } };
}
