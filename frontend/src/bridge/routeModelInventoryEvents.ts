import type { SourceModelsReply } from './generated/providers.gen';

// Admin and Chat share one page/client. A completed provider listing replaces
// the route's current observation even when configuration revisions do not move.
const listeners = new Set<(reply: SourceModelsReply) => void>();

export function publishRouteModelInventory(reply: SourceModelsReply): void {
  if (!reply.account_id || !reply.route_instance_id || !reply.observation_id) return;
  for (const listener of listeners) listener(reply);
}

export function subscribeRouteModelInventory(listener: (reply: SourceModelsReply) => void): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}
