import type { ConversationCatalogEntry } from '../bridge/generated/conversation.gen';

/** Branch titles name their source; Duplicate never copies transcript bytes. */
export const branchTitle = (sourceTitle: string): string => `Branch of ${sourceTitle.replace(/ · Main$/, '')}`;

/** The empty-transcript line for a conversation made by the tab menu's
 * branch action (parent set, not a spawned worker): it names the source and
 * says plainly that earlier messages were not copied. Otherwise undefined,
 * so the ordinary empty text stays. */
export function branchEmptyMessage(conversationId: string | undefined, catalog: readonly ConversationCatalogEntry[],
  tabs: readonly { readonly id: string; readonly title: string }[]): string | undefined {
  const entry = conversationId ? catalog.find((row) => row.conversation_id === conversationId) : undefined;
  const source = entry && !entry.spawned_child ? entry.parent_conversation_id : null;
  if (!source) return undefined;
  const title = catalog.find((row) => row.conversation_id === source)?.title ?? tabs.find((tab) => tab.id === source)?.title;
  const named = title ? `“${title.replace(/ · Main$/, '')}”` : `conversation ${source.slice(0, 8)}…`;
  return `Branched from ${named}. Earlier messages were not copied: this conversation starts empty with the same agent, model and workspace. `
    + 'To carry context forward instead, keep working in the source conversation: “Hand off and continue in this chat” in its Context panel compacts it without leaving it.';
}
