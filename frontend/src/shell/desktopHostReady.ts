import type { HostReady } from '../bridge/client';

export function isFullReadyUpgrade(previous: HostReady | null, next: HostReady | null): next is HostReady {
  if (previous?.chat_only !== true || next === null || next.chat_only === true
      || !previous.host_incarnation || previous.host_incarnation !== next.host_incarnation) return false;
  const a = previous.endpoint, b = next.endpoint;
  return !!a?.principal_id && !!a.host_id && !!a.endpoint_id && a.principal_id === b?.principal_id
    && a.host_id === b.host_id && a.endpoint_id === b.endpoint_id;
}

/** Finds deferred choice reads whether the early hydrate or the full ready arrived first. */
export function readDeferredStartupChoices(ready: HostReady | null, pending: Map<string, HostReady>,
  read: (conversationId: string) => void): void {
  if (ready === null || ready.chat_only === true) return;
  for (const [id, early] of pending) {
    pending.delete(id);
    if (isFullReadyUpgrade(early, ready)) read(id);
  }
}
