import type { ConversationCoordinate, StandingRoute } from '../bridge/conversationWire';
import type { BrowserAnswerPrimePreparation, BrowserAnswerPrimeState } from './browserAnswerPrimeWire';

function record(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}
function text(value: unknown): value is string { return typeof value === 'string' && value.trim() !== ''; }
function integer(value: unknown): value is number { return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0; }
function coordinate(value: unknown): ConversationCoordinate | null {
  if (!record(value) || !text(value.conversation_id) || !text(value.standing_agent_id) || !text(value.head_id) || !integer(value.generation)) return null;
  return { conversation_id: value.conversation_id, standing_agent_id: value.standing_agent_id, head_id: value.head_id, generation: value.generation };
}
function route(value: unknown): StandingRoute | null {
  if (!record(value) || !text(value.standing_route_id) || !text(value.route_key) || !integer(value.route_revision) || value.route_revision === 0) return null;
  const target = coordinate(value.target); return target === null ? null : { standing_route_id: value.standing_route_id, route_key: value.route_key, route_revision: value.route_revision, target };
}
function preparation(value: unknown): BrowserAnswerPrimePreparation | undefined {
  if (!record(value) || !record(value.forward) || !text(value.forward.answer_id) || !text(value.forward.standing_route_id) || !integer(value.forward.expected_route_revision)) return undefined;
  const input = value.input; if (!record(input)) return undefined;
  const target = route(value.target); const blocks = input.blocks;
  if (target === null || !Array.isArray(blocks) || blocks.length !== 1 || !record(blocks[0]) || blocks[0].type !== 'text' || !text(blocks[0].text)) return undefined;
  if (value.forward.standing_route_id !== target.standing_route_id || value.forward.expected_route_revision !== target.route_revision) return undefined;
  return { forward: { answer_id: value.forward.answer_id, standing_route_id: value.forward.standing_route_id, expected_route_revision: value.forward.expected_route_revision }, target,
    input: { blocks: [{ type: 'text', text: blocks[0].text }] } };
}
export function readBrowserAnswerPrime(value: unknown): BrowserAnswerPrimeState | null {
  if (!record(value) || !text(value.answer_id) || !['not_sent', 'sent'].includes(value.state as string)) return null;
  const source = value.source;
  if (!record(source) || !text(source.principal_id) || !text(source.conversation_id) || !text(source.operation_id) || !text(source.message_id)) return null;
  const destination = coordinate(value.destination); if (destination === null) return null;
  const parsedPreparation = value.preparation === undefined || value.preparation === null ? undefined : preparation(value.preparation);
  if (value.preparation !== undefined && value.preparation !== null && parsedPreparation === undefined) return null;
  if (parsedPreparation && (parsedPreparation.forward.answer_id !== value.answer_id
    || parsedPreparation.target.target.conversation_id !== destination.conversation_id
    || parsedPreparation.target.target.standing_agent_id !== destination.standing_agent_id
    || parsedPreparation.target.target.head_id !== destination.head_id
    || parsedPreparation.target.target.generation !== destination.generation)) return null;
  if (value.state === 'sent' && (!text(value.operation_id) || !text(value.operation_state) || !text(value.accepted_at) || !Number.isFinite(Date.parse(value.accepted_at)) || parsedPreparation)) return null;
  return { answer_id: value.answer_id, source: { principal_id: source.principal_id, conversation_id: source.conversation_id, operation_id: source.operation_id, message_id: source.message_id },
    state: value.state as BrowserAnswerPrimeState['state'], destination, operation_id: text(value.operation_id) ? value.operation_id : undefined,
    operation_state: typeof value.operation_state === 'string' ? value.operation_state : undefined, accepted_at: typeof value.accepted_at === 'string' ? value.accepted_at : undefined,
    preparation: parsedPreparation };
}
