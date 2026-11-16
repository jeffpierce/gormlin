import type { HostReady } from '../bridge/client';
import type { ConversationCatalogEntry } from '../bridge/generated/conversation.gen';
import type { ConversationController } from './conversationControllerState';
import { chatTabState, chatTabStateWord } from './backgroundTabSignals';

export function activeReadyFor(ready: HostReady | null, active: ConversationController | null): HostReady | null {
  if (ready === null || active === null) return null;
  return { ...ready,
    conversation_id: active.coordinate.conversation_id, conversation_head_id: active.coordinate.head_id,
    conversation_generation: active.coordinate.generation, attachment: active.attachment ?? undefined,
    standing_agent_id: active.coordinate.standing_agent_id,
    standing: { ...ready.standing, standing_agent_id: active.coordinate.standing_agent_id, conversation_id: active.coordinate.conversation_id,
      head_id: active.coordinate.head_id, generation: active.coordinate.generation } } as HostReady;
}

export function tabsFor(controllers: Record<string, ConversationController>, catalog: readonly ConversationCatalogEntry[], order: readonly string[],
  activeId: string | null = null) {
  return order.map((id) => controllers[id]).filter((item): item is ConversationController => item !== undefined && item.attachment !== null).map((item) => {
    const isAgentMain = catalog.find((entry) => entry.conversation_id === item.id)?.is_current_agent_main === true;
    const baseTitle = item.title.replace(/ · Main$/, '');
    const title = `${baseTitle}${isAgentMain && baseTitle !== 'Main' ? ' · Main' : ''}`;
    // Every tab shows its state glyph; background tabs also carry the state
    // word and unread count in the accessible name, since the active tab is the one being read.
    const signal = chatTabState(item) ?? undefined;
    const unread = item.muted ? 0 : item.unread;
    const details = [item.id !== activeId && signal ? chatTabStateWord(signal) : '', unread > 0 ? `${unread} unread` : '', item.muted ? 'muted' : ''].filter(Boolean);
    return { id: item.id, title, ariaLabel: details.length > 0 ? `${title}, ${details.join(', ')}` : title,
      unread, muted: item.muted, signal };
  });
}
