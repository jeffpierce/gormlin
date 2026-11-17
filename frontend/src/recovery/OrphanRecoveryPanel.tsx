import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useRef, useState } from 'react';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import type { HostClient, HostReady } from '../bridge/client';
import type { ConversationCoordinate } from '../bridge/generated/conversation.gen';
import type { OrphanDispatchCoordinate, OrphanInspection, OrphanReleaseAction } from '../bridge/orphanRecoveryClient';
import { StatusIndicator } from '../primitives/status-indicator';
import { stateFor } from '../state-vocab';
import './orphanRecovery.css';
import { adminErrorText } from '../admin/adminErrorText';

export interface RetainedDispatch {
  readonly operation_id: string; readonly state: string; readonly active: boolean;
  readonly owning_endpoint_id: string;
  readonly expected_head_id: string; readonly expected_generation: number;
}
export interface OrphanRecoveryPanelProps {
  readonly client: HostClient; readonly ready: HostReady | null; readonly coordinate: ConversationCoordinate | null;
  readonly dispatches: readonly RetainedDispatch[]; readonly onReleased: () => Promise<void>;
  /** Exact current host activity from GlobalWorkCounts. Durable active rows
   * remain unresolved until this qualified projection names their operation. */
  readonly qualifiedLiveOperationIds?: readonly string[];
}
type ReleaseCommand = OrphanDispatchCoordinate & { readonly command_id: string; readonly observation_id: string; readonly acknowledge_uncertainty: true };
type RowState = { inspection?: OrphanInspection; error?: string; checking?: boolean; releasing?: boolean; acknowledged?: boolean; released?: string; pending_command?: ReleaseCommand; pending_action?: OrphanReleaseAction };
const messageOf = (value: unknown): string => adminErrorText(value, 'The owner check could not be completed.');
const definitiveCodes = new Set(['ERR-ORPHAN-HELD', 'ERR-DAG-CONFLICT', 'ERR-DAG-INVALID', 'ERR-DAG-HELD', 'ERR-GENERATION-STALE', 'ERR-ATTACHMENT-STALE', 'ERR-CONVERSATION-MISSING', 'ERR-CONVERSATION-ACTION-CONFLICT', 'ERR-CONVERSATION-BUSY', 'ERR-BINDING-MISSING', 'ERR-BINDING-AMBIGUOUS', 'ERR-MODEL-SELECTION-HOLD', 'ERR-ADMISSION-QUEUE-FULL', 'ERR-COMMIT-CONFLICT', 'ERR-CONFIG-STALE', 'ERR-CONFIG-INVALID', 'ERR-AGENT-DISABLED', 'ERR-AGENT-UNAVAILABLE']);
const certainRefusal = (value: unknown): boolean => typeof value === 'object' && value !== null && !Array.isArray(value) && typeof (value as { code?: unknown }).code === 'string' && definitiveCodes.has((value as { code: string }).code);
const coordinateOf = (ready: HostReady | null, coordinate: ConversationCoordinate | null, dispatch: RetainedDispatch): OrphanDispatchCoordinate | null => {
  const attachment = ready?.attachment;
  if (attachment === undefined || coordinate === null || attachment.conversation_id !== coordinate.conversation_id) return null;
  return { attachment_id: attachment.attachment_id, attachment_revision: attachment.attachment_revision, conversation_id: coordinate.conversation_id, operation_id: dispatch.operation_id, expected_head_id: dispatch.expected_head_id, expected_generation: dispatch.expected_generation };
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
    const coordinatePayload = coordinateOf(ready, coordinate, dispatch);
    if (coordinatePayload === null) return;
    checked.current.add(`${dispatch.operation_id}:${dispatch.expected_generation}`);
    const version = (checkVersions.current[dispatch.operation_id] ?? 0) + 1; checkVersions.current[dispatch.operation_id] = version;
    setRows((current) => ({ ...current, [dispatch.operation_id]: { ...current[dispatch.operation_id], checking: true, error: undefined, inspection: undefined } }));
    try {
      const inspection = await client.orphanInspect(coordinatePayload);
      if (checkVersions.current[dispatch.operation_id] !== version) return;
      setRows((current) => ({ ...current, [dispatch.operation_id]: { ...current[dispatch.operation_id], checking: false, inspection, acknowledged: false } }));
    } catch (error) {
      if (checkVersions.current[dispatch.operation_id] !== version) return;
      setRows((current) => ({ ...current, [dispatch.operation_id]: { ...current[dispatch.operation_id], checking: false } }));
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
    const action = row.pending_action ?? row.inspection?.release_action ?? 'release_ordinary';
    return row.pending_command !== undefined || row.released !== undefined || row.error !== undefined
      || (row.inspection?.owner.state === 'dead' && row.inspection.release_allowed && (action === 'abandon_native' || action === 'release_ordinary'));
  });
  if (shown.length === 0) return null;
  const release = async (dispatch: RetainedDispatch, inspection: OrphanInspection, acknowledged: boolean) => {
    if (releaseInFlight.current[dispatch.operation_id]) return;
    releaseInFlight.current[dispatch.operation_id] = true;
    const current = rows[dispatch.operation_id] ?? {};
    const savedCommand = current.pending_command;
    const savedAction = current.pending_action;
    const releaseAction = savedAction ?? inspection.release_action ?? 'release_ordinary';
    const coordinatePayload = savedCommand === undefined ? coordinateOf(ready, coordinate, dispatch) : savedCommand;
    if (coordinatePayload === null || (savedCommand === undefined && (inspection.owner.state !== 'dead' || !inspection.release_allowed || acknowledged !== true))
      || (releaseAction !== 'abandon_native' && releaseAction !== 'release_ordinary')) { releaseInFlight.current[dispatch.operation_id] = false; return; }
    const command: ReleaseCommand = savedCommand ?? { ...coordinatePayload, command_id: crypto.randomUUID(), observation_id: inspection.observation_id, acknowledge_uncertainty: true };
    if (savedCommand === undefined) {
      setRows((value) => ({ ...value, [dispatch.operation_id]: { ...value[dispatch.operation_id], pending_command: command, pending_action: releaseAction, releasing: true, error: undefined } }));
    } else {
      setRows((value) => ({ ...value, [dispatch.operation_id]: { ...value[dispatch.operation_id], releasing: true, error: undefined } }));
    }
    try {
      const reply = releaseAction === 'abandon_native'
        ? await client.orphanAbandonNative(command)
        : await client.orphanRelease(command);
      setRows((current) => ({ ...current, [dispatch.operation_id]: { ...current[dispatch.operation_id], pending_command: undefined, pending_action: undefined, releasing: false, released: reply.message } }));
      await onReleased();
    } catch (error) {
      setRows((current) => ({ ...current, [dispatch.operation_id]: { ...current[dispatch.operation_id], ...(certainRefusal(error) ? { pending_command: undefined, pending_action: undefined } : {}), releasing: false, error: messageOf(error) } }));
    } finally { releaseInFlight.current[dispatch.operation_id] = false; }
  };
  return <section className="orphanRecovery" aria-label="Retained request recovery">
    <h3>Retained requests</h3>
    <p className="orphanRecovery__intro">The process that sent this request is gone. Releasing it frees the conversation here; the remote result and external effects may remain unknown.</p>
    {shown.map((dispatch) => {
      const row = rows[dispatch.operation_id] ?? {}; const inspection = row.inspection;
      const releaseAction = row.pending_action ?? inspection?.release_action ?? 'release_ordinary';
      const replaying = row.pending_command !== undefined;
      const qualifiedDead = replaying || (inspection?.owner.state === 'dead' && inspection.release_allowed
        && (releaseAction === 'abandon_native' || releaseAction === 'release_ordinary'));
      return <article className="orphanRecovery__item" key={dispatch.operation_id}>
        <h4>Interrupted request</h4>
        <details><summary>Request details</summary><p><code>operation {dispatch.operation_id}</code><br />endpoint {dispatch.owning_endpoint_id}<br />expected head {dispatch.expected_head_id} generation {dispatch.expected_generation}</p></details>
        {row.error && <p className="orphanRecovery__error" role="alert"><CodedMessage text={row.error} /></p>}
        {inspection && <div className="orphanRecovery__observation" role="status">
          <p className="orphanRecovery__owner"><StatusIndicator state={inspection.owner.state === 'alive' ? stateFor('running') : inspection.owner.state === 'dead' ? stateFor('failed') : inspection.owner.state === 'failed' ? stateFor('failed') : inspection.owner.state === 'interrupted' ? stateFor('interrupted') : stateFor('unavailable')} /> <strong>Owner {inspection.owner.state}</strong> · observed {inspection.owner.observed_at}</p>
          <p>{inspection.owner.reason}. {inspection.message}</p>
          <p>Remote result: {inspection.remote_outcome || 'not reported'}.</p>
          {qualifiedDead && !replaying && <label className="orphanRecovery__ack"><input type="checkbox" checked={row.acknowledged === true} onChange={(event) => setRows((current) => ({ ...current, [dispatch.operation_id]: { ...current[dispatch.operation_id], acknowledged: event.target.checked } }))} disabled={row.releasing} /> I understand the remote result and external effects may remain unknown.</label>}
          {replaying && <p className="orphanRecovery__muted">A saved {releaseAction === 'abandon_native' ? 'local abandonment' : 'hold release'} command is unresolved. The next attempt replays its exact payload.</p>}
          {qualifiedDead && !row.released && <button type="button" onClick={() => void release(dispatch, inspection, row.acknowledged === true)} disabled={(!replaying && !row.acknowledged) || row.releasing}>{row.releasing ? (releaseAction === 'abandon_native' ? 'Abandoning…' : 'Releasing…') : replaying ? (releaseAction === 'abandon_native' ? 'Replay saved abandonment' : 'Replay saved release') : releaseAction === 'abandon_native' ? 'Abandon local request' : 'Release hold'}</button>}
          {row.released && <p className="orphanRecovery__released">{row.released} Refreshing saved conversation…</p>}
        </div>}
      </article>;
    })}
  </section>;
}

export default OrphanRecoveryPanel;
