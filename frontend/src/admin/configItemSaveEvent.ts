import type { HostClient } from '../bridge/client';
import type { ConfigItemKind, ConfigItemOp } from '../bridge/generated/common.gen';

/** What one per-item save from Admin ended as, as the page saw it. */
export interface ConfigItemSave {
  readonly kind: ConfigItemKind;
  readonly op: ConfigItemOp;
  /** The saved item's key: MCP server name, pool id (or new pool name), schedule id (or 'new'). */
  readonly itemId: string;
  /** applied | already_removed | rejected | failed (no answer or a thrown host refusal). */
  readonly outcome: string;
  readonly startedAt: number;
  readonly errorCode?: string;
  readonly cause?: string;
  readonly commandId?: string;
  readonly revisionBefore?: number;
  readonly revisionAfter?: number | null;
}

/** Error code of a thrown bridge rejection, when it carries one. */
export const errorCodeOf = (cause: unknown): string | undefined =>
  cause && typeof cause === 'object' && typeof (cause as { code?: unknown }).code === 'string' ? (cause as { code: string }).code : undefined;

/**
 * One log line per Admin item save (gormlin:189: MCP servers, route pools and schedules save one item at a time).
 * The host logs its own 'configuration item patched' line; this one is the page's view of the same save, so a
 * save that never reached the host, or whose answer was lost, still shows up in the log with its cause.
 */
export function reportConfigItemSave(client: HostClient, save: ConfigItemSave): void {
  const ok = save.outcome === 'applied' || save.outcome === 'already_removed';
  void client.uiEvent({
    level: ok ? 'info' : 'warn', event: 'admin.config_item.save', surface: 'admin',
    ...(save.cause ? { cause: save.cause.slice(0, 400) } : {}),
    fields: {
      kind: save.kind, op: save.op, item_id: save.itemId, outcome: save.outcome,
      duration_ms: Math.round(performance.now() - save.startedAt),
      ...(save.errorCode ? { error_code: save.errorCode } : {}),
      ...(save.commandId ? { command_id: save.commandId } : {}),
      ...(save.revisionBefore !== undefined ? { revision_before: save.revisionBefore } : {}),
      ...(save.revisionAfter !== undefined ? { revision_after: save.revisionAfter } : {}),
    },
  }).catch((cause) => console.warn('admin.config_item.save_unlogged', { kind: save.kind, op: save.op, item_id: save.itemId,
    outcome: save.outcome, cause: cause instanceof Error ? cause.message : 'ui_event_refused' }));
}
