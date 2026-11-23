import type { HostClient, HostReady } from '../bridge/client';

type TimelineFields = Readonly<Record<string, string | number | boolean | null>>;
// One baseline per host connection: a later HostReady object for the same host and endpoint keeps it.
let baseline: { readonly key: string; readonly at: number } | null = null;

function readyKey(ready: HostReady | null): string {
  return `${ready?.host_incarnation ?? ''}|${ready?.endpoint?.endpoint_id ?? ''}`;
}

/** Records the moment this host connection was first observed; later calls for the same connection keep it. */
export function markReady(ready: HostReady | null): number {
  const key = readyKey(ready);
  if (baseline === null || baseline.key !== key) baseline = { key, at: performance.now() };
  return baseline.at;
}

export function msSinceReady(ready: HostReady | null): number {
  return Math.max(0, Math.round(performance.now() - markReady(ready)));
}

/**
 * Emits one restart-attach timeline receipt (client.uiEvent, surface 'chat', info) carrying ms_since_ready,
 * so the host log orders the UI's attach steps against the moment the host became ready.
 */
export function attachEvent(client: Pick<HostClient, 'uiEvent'>, ready: HostReady | null, event: string,
  fields: TimelineFields = {}, conversationId?: string): void {
  const input = { level: 'info' as const, event, surface: 'chat' as const,
    ...(conversationId === undefined ? {} : { conversation_id: conversationId }),
    fields: { ...fields, ms_since_ready: msSinceReady(ready) } };
  const dropped = (error: unknown) => console.warn('attach.timeline.emit_failed', event,
    error instanceof Error ? error.message : 'unknown', 'effect: timeline event not logged');
  try { void client.uiEvent(input).catch(dropped); } catch (error) { dropped(error); }
}
