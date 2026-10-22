import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { TeamsChannelKind, TeamsProjection, TeamsSendCommand } from '../bridge/teamsWire';
import type { RouteModelChoice } from '../bridge/routeModelChoiceWire';
import { teamsErrorMessage } from './teamsErrorMessage';

type SendInput = { readonly channel: TeamsChannelKind; readonly target_agent_id?: string; readonly channel_id?: string; readonly body: string; readonly route_model: RouteModelChoice };
type OwnerScope = { readonly principalId: string; readonly hostId: string; readonly endpointKey: string };
type PendingSend = { readonly ownerKey: string; readonly input: TeamsSendCommand; readonly channel: TeamsChannelKind; readonly targetAgent: string; readonly channelId: string; readonly body: string; attempts: number; nextRetryAt: number; inFlight: boolean };
export type TeamsSendResolution = Pick<PendingSend, 'channel' | 'targetAgent' | 'channelId' | 'body'> & { readonly commandID: string };
type Page = { readonly before_sequence?: number; readonly after_sequence?: number };
export type TeamsHistoryAction = 'older' | 'newer' | 'latest';
const definitiveCodes = new Set(['ERR-ADMISSION-QUEUE-FULL', 'ERR-TEAMS-VALIDATION']);
const errorCode = (cause: unknown): string | undefined => cause && typeof cause === 'object' && 'code' in cause && typeof (cause as { code?: unknown }).code === 'string' ? (cause as { code: string }).code : undefined;
const isDefinitive = (cause: unknown): boolean => { const code = errorCode(cause); return code !== undefined && definitiveCodes.has(code); };
const sameSend = (pending: PendingSend, next: SendInput): boolean => pending.channel === next.channel && pending.targetAgent === (next.target_agent_id ?? '') && pending.channelId === (next.channel_id ?? '') && pending.body === next.body && pending.input.route_model.account_id === next.route_model.account_id && pending.input.route_model.route_instance_id === next.route_model.route_instance_id && pending.input.route_model.route_type_id === next.route_model.route_type_id && pending.input.route_model.billing_lane_id === next.route_model.billing_lane_id && pending.input.route_model.vendor_model_id === next.route_model.vendor_model_id && pending.input.route_model.execution_mode === next.route_model.execution_mode;
const samePage = (a: Page, b: Page): boolean => a.before_sequence === b.before_sequence && a.after_sequence === b.after_sequence;
const ownerKeyFor = (scope: OwnerScope): string => scope.principalId && scope.hostId ? JSON.stringify([scope.principalId, scope.hostId]) : '';

/** Exact send commands survive endpoint reconnects, but remain isolated by principal and host. */
export function useTeamsController(client: HostClient, enabled: boolean, active: boolean, ownerScope: OwnerScope = { principalId: '', hostId: '', endpointKey: '' }) {
  const ownerKey = ownerKeyFor(ownerScope);
  const [projection, setProjection] = useState<TeamsProjection>();
  const [channel, setChannel] = useState<TeamsChannelKind>('broadcast'); const [targetAgent, setTargetAgent] = useState(''); const [channelId, setChannelId] = useState('');
  const [page, setPageState] = useState<Page>({}); const pageRef = useRef<Page>({});
  const selectionRef = useRef<{ channel: TeamsChannelKind; target: string; channelId: string; page: Page }>({ channel: 'broadcast', target: '', channelId: '', page: {} });
  const [error, setError] = useState(''); const [resolvedSend, setResolvedSend] = useState<TeamsSendResolution | null>(null); const [pendingCount, setPendingCount] = useState(0);
  const generation = useRef(0); const pendingSends = useRef(new Map<string, PendingSend>());
  const previousOwner = useRef(ownerKey);
  const ownerRef = useRef({ ownerKey, endpointKey: ownerScope.endpointKey, principalId: ownerScope.principalId, hostId: ownerScope.hostId });
  ownerRef.current = { ownerKey, endpointKey: ownerScope.endpointKey, principalId: ownerScope.principalId, hostId: ownerScope.hostId };
  const pendingChanged = useCallback(() => {
    const key = ownerRef.current.ownerKey;
    setPendingCount(key ? [...pendingSends.current.values()].filter((item) => item.ownerKey === key).length : 0);
  }, []);
  useEffect(() => { pendingChanged(); }, [ownerKey, pendingChanged]);
  const setPage = useCallback((next: Page) => { generation.current++; pageRef.current = next; selectionRef.current = { ...selectionRef.current, page: next }; setPageState(next); }, []);
  useEffect(() => {
    if (previousOwner.current === ownerKey) return;
    previousOwner.current = ownerKey; generation.current++; pageRef.current = {};
    selectionRef.current = { channel: 'broadcast', target: '', channelId: '', page: {} };
    setChannel('broadcast'); setTargetAgent(''); setChannelId(''); setPageState({}); setProjection(undefined); setError(''); setResolvedSend(null);
  }, [ownerKey]);
  const refresh = useCallback(async (nextChannel: TeamsChannelKind, nextTarget = '', nextChannelID = '', requestedPage: Page = pageRef.current) => {
    const current = ++generation.current; const requestOwner = ownerKey; const endpointKey = ownerScope.endpointKey; setError('');
    try {
      const next = await client.teamsRead({ channel: nextChannel, ...(nextTarget ? { target_agent_id: nextTarget } : {}), ...(nextChannelID ? { channel_id: nextChannelID } : {}), ...requestedPage, limit: 100 });
      const selected = selectionRef.current; const latest = ownerRef.current;
      if (current === generation.current && latest.ownerKey === requestOwner && latest.endpointKey === endpointKey && selected.channel === nextChannel && selected.target === nextTarget && selected.channelId === nextChannelID && samePage(selected.page, requestedPage)) {
        for (const message of next.messages) {
          const pending = pendingSends.current.get(message.command_id);
          if (pending && pending.ownerKey === requestOwner && message.sender_id === ownerScope.principalId && message.channel === pending.channel && (message.channel_id ?? '') === pending.channelId && (message.target_agent_id ?? '') === pending.targetAgent) {
            pendingSends.current.delete(message.command_id); pendingChanged();
            setResolvedSend({ channel: pending.channel, targetAgent: pending.targetAgent, channelId: pending.channelId, body: pending.body, commandID: message.command_id });
          }
        }
        setProjection({ ...next, active_channel: { kind: nextChannel, ...(nextTarget ? { target_agent_id: nextTarget } : {}), ...(nextChannelID ? { channel_id: nextChannelID } : {}) } });
      }
    } catch (cause) { if (current === generation.current && ownerRef.current.endpointKey === endpointKey) setError(teamsErrorMessage(cause, 'Teams host authority could not be read.')); }
  }, [client, ownerKey, ownerScope.endpointKey, ownerScope.principalId, pendingChanged]);
  const replayPending = useCallback(async () => {
    if (!ownerKey || ownerRef.current.ownerKey !== ownerKey || previousOwner.current !== ownerKey) return;
    for (const pending of pendingSends.current.values()) {
      if (pending.ownerKey !== ownerKey || pending.inFlight || Date.now() < pending.nextRetryAt || ownerRef.current.endpointKey !== ownerScope.endpointKey) continue;
      pending.inFlight = true;
      try {
        await client.teamsSend(pending.input);
        pendingSends.current.delete(pending.input.command_id); pendingChanged();
        if (ownerRef.current.ownerKey === ownerKey) setResolvedSend({ channel: pending.channel, targetAgent: pending.targetAgent, channelId: pending.channelId, body: pending.body, commandID: pending.input.command_id });
        const selected = selectionRef.current;
        if (ownerRef.current.ownerKey === ownerKey && selected.channel === pending.channel && selected.target === pending.targetAgent && selected.channelId === pending.channelId) await refresh(pending.channel, pending.targetAgent, pending.channelId, selected.page);
      } catch (cause) {
        if (ownerRef.current.ownerKey === ownerKey && isDefinitive(cause)) { pendingSends.current.delete(pending.input.command_id); pendingChanged(); setError(teamsErrorMessage(cause, 'Teams send was refused.')); }
        else { pending.attempts++; pending.nextRetryAt = Date.now() + Math.min(30_000, 1000 * 2 ** Math.min(pending.attempts, 5)); }
      } finally { pending.inFlight = false; }
      break;
    }
  }, [client, ownerKey, ownerScope.endpointKey, pendingChanged, refresh]);
  useEffect(() => {
    if (!enabled || !active || !ownerKey || !ownerScope.endpointKey || previousOwner.current !== ownerKey) return;
    let disposed = false; let timer: ReturnType<typeof setTimeout> | undefined;
    const observe = async () => { await refresh(channel, targetAgent, channelId, pageRef.current); if (!disposed) void replayPending(); if (!disposed) timer = setTimeout(() => void observe(), 2000); };
    void observe(); return () => { disposed = true; generation.current++; if (timer !== undefined) clearTimeout(timer); };
  }, [active, channel, channelId, enabled, ownerKey, ownerScope.endpointKey, page, refresh, replayPending, targetAgent]);
  const history = useCallback((action: TeamsHistoryAction) => {
    const bounds = projection?.history; if (!bounds) return;
    if (action === 'latest') { setPage({}); return; }
    if (action === 'older' && bounds.has_older && bounds.oldest_sequence > 0) setPage({ before_sequence: bounds.oldest_sequence });
    if (action === 'newer' && bounds.has_newer && bounds.newest_sequence > 0) setPage({ after_sequence: bounds.newest_sequence });
  }, [projection, setPage]);
  const send = useCallback(async (command: SendInput) => {
    if (!ownerKey || ownerRef.current.ownerKey !== ownerKey || previousOwner.current !== ownerKey || !ownerScope.endpointKey) throw new Error('Teams principal is not currently observed.');
    let pending = [...pendingSends.current.values()].find((item) => item.ownerKey === ownerKey && sameSend(item, command));
    if (pending?.inFlight) throw new Error('Teams is checking whether this message was sent.');
    if (!pending) {
      const command_id = globalThis.crypto?.randomUUID?.(); if (!command_id) throw new Error('Teams command identity is unavailable.');
      const input: TeamsSendCommand = { command_id, channel: command.channel, ...(command.target_agent_id ? { target_agent_id: command.target_agent_id } : {}), ...(command.channel_id ? { channel_id: command.channel_id } : {}), body: command.body, route_model: command.route_model };
      pending = { ownerKey, input, channel: command.channel, targetAgent: command.target_agent_id ?? '', channelId: command.channel_id ?? '', body: command.body, attempts: 0, nextRetryAt: 0, inFlight: false };
      pendingSends.current.set(command_id, pending); pendingChanged();
    }
    pending.inFlight = true;
    try {
      if (ownerRef.current.ownerKey !== pending.ownerKey) throw new Error('Teams principal changed before the send was issued.');
      await client.teamsSend(pending.input); pendingSends.current.delete(pending.input.command_id); pendingChanged();
      if (ownerRef.current.ownerKey === pending.ownerKey) setResolvedSend({ channel: pending.channel, targetAgent: pending.targetAgent, channelId: pending.channelId, body: pending.body, commandID: pending.input.command_id });
    } catch (cause) {
      if (!pendingSends.current.has(pending.input.command_id)) return;
      if (isDefinitive(cause)) { pendingSends.current.delete(pending.input.command_id); pendingChanged(); }
      else { pending.attempts++; pending.nextRetryAt = Date.now() + Math.min(30_000, 1000 * 2 ** Math.min(pending.attempts, 5)); }
      throw cause;
    } finally { pending.inFlight = false; }
    const selected = selectionRef.current; if (ownerRef.current.ownerKey === ownerKey && selected.channel === command.channel && selected.target === (command.target_agent_id ?? '') && selected.channelId === (command.channel_id ?? '')) await refresh(command.channel, command.target_agent_id ?? '', command.channel_id ?? '', selected.page);
  }, [client, ownerKey, ownerScope.endpointKey, pendingChanged, refresh]);
  const markRead = useCallback(async (nextChannel: TeamsChannelKind, nextTarget: string | undefined, nextChannelID: string | undefined, sequence: number, activitySequence = sequence) => {
    if (!ownerKey || ownerRef.current.ownerKey !== ownerKey || previousOwner.current !== ownerKey || !ownerScope.endpointKey) return;
    await client.teamsMarkRead({ channel: nextChannel, ...(nextTarget ? { target_agent_id: nextTarget } : {}), ...(nextChannelID ? { channel_id: nextChannelID } : {}), sequence, activity_sequence: activitySequence });
    const selected = selectionRef.current; if (ownerRef.current.ownerKey === ownerKey && selected.channel === nextChannel && selected.target === (nextTarget ?? '') && selected.channelId === (nextChannelID ?? '')) await refresh(nextChannel, nextTarget ?? '', nextChannelID ?? '', selected.page);
  }, [client, ownerKey, ownerScope.endpointKey, refresh]);
  const refreshDirectory = useCallback(async () => {
    if (!ownerKey || !ownerScope.endpointKey) return;
    const current = ++generation.current; const endpointKey = ownerScope.endpointKey;
    try {
      const next = await client.teamsRead({ channel: 'broadcast', limit: 100 });
      if (current !== generation.current || ownerRef.current.ownerKey !== ownerKey || ownerRef.current.endpointKey !== endpointKey) return;
      const selected = selectionRef.current;
      setProjection((previous) => previous ? { ...previous, directory: next.directory } : { ...next, active_channel: { kind: selected.channel, ...(selected.target ? { target_agent_id: selected.target } : {}), ...(selected.channelId ? { channel_id: selected.channelId } : {}) } });
    } catch (cause) { if (current === generation.current && ownerRef.current.endpointKey === endpointKey) setError(teamsErrorMessage(cause, 'Teams directory could not be observed.')); }
  }, [client, ownerKey, ownerScope.endpointKey]);
  const selectChannel = useCallback((nextChannel: TeamsChannelKind, nextTarget = '', nextChannelID = '') => { generation.current++; selectionRef.current = { channel: nextChannel, target: nextTarget, channelId: nextChannelID, page: {} }; setChannel(nextChannel); setTargetAgent(nextTarget); setChannelId(nextChannelID); setPage({}); setProjection(undefined); setError(''); }, [setPage]);
  return { projection, error, resolvedSend, pendingCount, channel, targetAgent, channelId, refresh, refreshDirectory, onTeamsSelectChannel: selectChannel, onTeamsHistory: history, onTeamsSend: send, onTeamsMarkRead: markRead };
}
