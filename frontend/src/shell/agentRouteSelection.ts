import type { HostClient } from '../bridge/client';
import type { ConversationCoordinate } from '../bridge/generated/conversation.gen';

function commandID(): string {
  if (typeof globalThis.crypto?.randomUUID !== 'function') throw new Error('crypto.randomUUID is unavailable.');
  return globalThis.crypto.randomUUID();
}

/** Makes the conversation its agent's Main; the host applies it to the route as it is now. */
export async function selectAgentRoute(client: HostClient, coordinate: ConversationCoordinate): Promise<void> {
  await client.agentRouteSelect({ command_id: commandID(), standing_agent_id: coordinate.standing_agent_id,
    conversation_id: coordinate.conversation_id });
}
