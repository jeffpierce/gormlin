import type { HostClient } from '../bridge/client';
import type { ConversationCoordinate } from '../bridge/generated/conversation.gen';
import { typedErrorOf } from './transcriptModel';

function commandID(): string {
  if (typeof globalThis.crypto?.randomUUID !== 'function') throw new Error('crypto.randomUUID is unavailable.');
  return globalThis.crypto.randomUUID();
}

/** Selects a captured non-prime target without consulting the active tab later. */
export async function selectAgentRoute(client: HostClient, coordinate: ConversationCoordinate): Promise<void> {
  let expectedRouteRevision = 0;
  try {
    expectedRouteRevision = (await client.agentRouteRead(coordinate.standing_agent_id)).route_revision;
  } catch (error) {
    if (typedErrorOf(error)?.code !== 'ERR-AGENT-UNAVAILABLE') throw error;
  }
  await client.agentRouteSelect({ command_id: commandID(), standing_agent_id: coordinate.standing_agent_id,
    expected_route_revision: expectedRouteRevision, conversation_id: coordinate.conversation_id,
    expected_head_id: coordinate.head_id, expected_conversation_generation: coordinate.generation });
}
