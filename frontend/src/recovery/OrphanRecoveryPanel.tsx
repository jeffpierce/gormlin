import { useEffect, useRef, useState } from 'react';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import type { HostClient, HostReady } from '../bridge/client';
import type { ConversationCoordinate } from '../bridge/generated/conversation.gen';
import type { OrphanInspection, OrphanReleaseAction, OrphanReleaseInput } from '../bridge/orphanRecoveryClient';
import './orphanRecovery.css';
import { adminErrorText } from '../admin/adminErrorText';

export interface RetainedDispatch {
  readonly operation_id: string; readonly state: string; readonly active: boolean;
  readonly expected_head_id: string; readonly expected_generation: number;
}
export interface OrphanRecoveryPanelProps {
  readonly client: HostClient; readonly ready: HostReady | null; readonly coordinate: ConversationCoordinate | null;
  readonly dispatches: readonly RetainedDispatch[]; readonly onReleased: () => Promise<void>;
  /** Exact current host activity from GlobalWorkCounts. Durable active rows
   * remain unresolved until this qualified projection names their operation. */
  readonly qualifiedLiveOperationIds?: readonly string[];
}
type RowState = { inspection?: OrphanInspection; error?: string; releasing?: boolean; released?: string; pending_command?: OrphanReleaseInput; pending_action?: OrphanReleaseAction };
const messageOf = (value: unknown): string => adminErrorText(value, 'The owner check could not be completed.');
const definitiveCodes = new Set(['ERR-ORPHAN-HELD', 'ERR-DAG-CONFLICT', 'ERR-DAG-INVALID', 'ERR-DAG-HELD', 'ERR-GENERATION-STALE', 'ERR-ATTACHMENT-STALE', 'ERR-CONVERSATION-MISSING', 'ERR-CONVERSATION-ACTION-CONFLICT', 'ERR-CONVERSATION-BUSY', 'ERR-BINDING-MISSING', 'ERR-BINDING-AMBIGUOUS', 'ERR-MODEL-SELECTION-HOLD', 'ERR-ADMISSION-QUEUE-FULL', 'ERR-COMMIT-CONFLICT', 'ERR-CONFIG-STALE', 'ERR-CONFIG-INVALID', 'ERR-AGENT-DISABLED', 'ERR-AGENT-UNAVAILABLE']);
const certainRefusal = (value: unknown): boolean => {
  if (typeof value !== 'object' || value === null) return false;
  const { code, delivery } = value as { code?: unknown; delivery?: unknown };
  return delivery !== 'uncertain' && typeof code === 'string' && definitiveCodes.has(code);
};
const releaseTarget = (ready: HostReady | null, coordinate: ConversationCoordinate | null, dispatch: RetainedDispatch): Omit<OrphanReleaseInput, 'command_id'> | null => {
  const attachment = ready?.attachment;
  if (attachment === undefined || coordinate === null || attachment.conversation_id !== coordinate.conversation_id) return null;
  return { attachment_id: attachment.attachment_id, attachment_revision: attachment.attachment_revision, conversation_id: coordinate.conversation_id, operation_id: dispatch.operation_id };
};
const qualifiedAction = (inspection?: OrphanInspection): OrphanReleaseAction | undefined => {
  if (!inspection?.release_allowed || inspection.owner.state !== 'dead') return undefined;
  const action = inspection.release_action ?? 'release_ordinary';
  return action === 'release_ordinary' || action === 'abandon_native' ? action : undefined;
};

export function OrphanRecoveryPanel({ client, ready, coordinate, dispatches, onReleased, qualifiedLiveOperationIds = [] }: OrphanRecoveryPanelProps) {
  const live = new Set(qualifiedLiveOperationIds);
  const retained = dispatches.filter((dispatch) => dispatch.active && !live.has(dispatch.operation_id));
  const [rows, setRows] = useState<Record<string, RowState>>({});
  const checkVersions = useRef<Record<string, number>>({});
  const releaseInFlight = useRef<Record<string, boolean>>({});
  const checked = useRef(new Set<string>());
  // The owner check is a read the application makes by itself, once per retained request it sees; a failed check is
  // logged, not drawn. Only a request whose owner is gone and may be released is shown: that decision is the person's.
  const inspect = async (dispatch: RetainedDispatch) => {
    if (rows[dispatch.operation_id]?.pending_command !== undefined) return;
    const target = releaseTarget(ready, coordinate, dispatch);
    if (target === null) return;
    checked.current.add(`${dispatch.operation_id}:${dispatch.expected_generation}`);
    const version = (checkVersions.current[dispatch.operation_id] ?? 0) + 1; checkVersions.current[dispatch.operation_id] = version;
    setRows((current) => ({ ...current, [dispatch.operation_id]: { ...current[dispatch.operation_id], error: undefined, inspection: undefined } }));
    try {
      const inspection = await client.orphanInspect({ ...target, expected_head_id: dispatch.expected_head_id, expected_generation: dispatch.expected_generation });
      if (checkVersions.current[dispatch.operation_id] !== version) return;
      setRows((current) => ({ ...current, [dispatch.operation_id]: { ...current[dispatch.operation_id], inspection } }));
    } catch (error) {
      if (checkVersions.current[dispatch.operation_id] !== version) return;
      reportActiveUIEvent({ level: 'warn', event: 'chat.state.orphan_check_failed', surface: 'chat', operation_id: dispatch.operation_id,
        ...(coordinate ? { conversation_id: coordinate.conversation_id } : {}), cause: messageOf(error) });
    }
  };
  const retainedKey = retained.map((dispatch) => `${dispatch.operation_id}:${dispatch.expected_generation}`).join(',');
  useEffect(() => {
    for (const dispatch of retained) if (!checked.current.has(`${dispatch.operation_id}:${dispatch.expected_generation}`)) void inspect(dispatch);
  // Runs when the retained set or the attachment the check needs changes; inspect reads the rest as it stands.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [retainedKey, ready?.attachment?.attachment_id, ready?.attachment?.attachment_revision, coordinate?.conversation_id]);
  const shown = retained.filter((dispatch) => {
    const row = rows[dispatch.operation_id] ?? {};
    return row.pending_command !== undefined || row.released !== undefined || row.error !== undefined
      || qualifiedAction(row.inspection) !== undefined;
  });
  if (shown.length === 0) return null;
  const release = async (dispatch: RetainedDispatch) => {
    if (releaseInFlight.current[dispatch.operation_id]) return;
    const current = rows[dispatch.operation_id] ?? {};
    const releaseAction = current.pending_action ?? qualifiedAction(current.inspection);
    const target = current.pending_command ?? releaseTarget(ready, coordinate, dispatch);
    if (target === null || releaseAction === undefined) return;
    const command = current.pending_command ?? { ...target, command_id: crypto.randomUUID() };
    releaseInFlight.current[dispatch.operation_id] = true;
    setRows((value) => ({ ...value, [dispatch.operation_id]: { ...value[dispatch.operation_id], pending_command: command, pending_action: releaseAction, releasing: true, error: undefined } }));
    try {
      if (releaseAction === 'abandon_native') await client.orphanAbandonNative(command);
      else await client.orphanRelease(command);
    } catch (error) {
      const refused = certainRefusal(error);
      reportActiveUIEvent({ level: 'warn', event: 'chat.state.orphan_release_failed', surface: 'chat', operation_id: command.operation_id,
        conversation_id: command.conversation_id, cause: messageOf(error), fields: { command_id: command.command_id, action: releaseAction, refused } });
      setRows((current) => ({ ...current, [dispatch.operation_id]: { ...current[dispatch.operation_id],
        ...(refused ? { pending_command: undefined, pending_action: undefined } : {}), releasing: false,
        error: refused ? 'The host could not complete this action.' : 'The host did not confirm this action.' } }));
      return;
    } finally { releaseInFlight.current[dispatch.operation_id] = false; }
    setRows((current) => ({ ...current, [dispatch.operation_id]: { ...current[dispatch.operation_id], pending_command: undefined, pending_action: undefined,
      releasing: false, released: releaseAction === 'abandon_native' ? 'Local request abandoned.' : 'Hold released.' } }));
    try { await onReleased(); }
    catch (error) {
      reportActiveUIEvent({ level: 'warn', event: 'chat.state.orphan_refresh_failed', surface: 'chat', operation_id: command.operation_id,
        conversation_id: command.conversation_id, cause: messageOf(error), fields: { command_id: command.command_id } });
      setRows((current) => ({ ...current, [dispatch.operation_id]: { ...current[dispatch.operation_id], error: 'The conversation could not refresh.' } }));
    }
  };
  return <section className="orphanRecovery" aria-label="Retained request recovery">
    <h3>Retained requests</h3>
    <p className="orphanRecovery__intro">The process that sent this request is gone. Releasing it lets you continue here. The remote result and external effects may remain unknown.</p>
    {shown.map((dispatch) => {
      const row = rows[dispatch.operation_id] ?? {};
      const releaseAction = row.pending_action ?? qualifiedAction(row.inspection);
      const replaying = row.pending_command !== undefined;
      const abandoning = releaseAction === 'abandon_native';
      const actionLabel = abandoning ? 'Abandon local request' : 'Release hold';
      const pendingLabel = abandoning ? 'Abandoning…' : 'Releasing…';
      const retryLabel = abandoning ? 'Retry abandonment' : 'Retry release';
      return <article className="orphanRecovery__item" key={dispatch.operation_id}>
        <h4>Interrupted request</h4>
        {row.error && <p className="orphanRecovery__error" role="alert">{row.error}</p>}
        {releaseAction !== undefined && !row.released && <button type="button" onClick={() => void release(dispatch)} disabled={row.releasing}>{row.releasing ? pendingLabel : replaying ? retryLabel : actionLabel}</button>}
        {row.released && <p className="orphanRecovery__released" role="status">{row.released}</p>}
      </article>;
    })}
  </section>;
}

export default OrphanRecoveryPanel;
