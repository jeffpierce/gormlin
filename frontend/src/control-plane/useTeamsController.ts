import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { subscribePushedRead } from '../bridge/stateTopic';
import type { TeamsChannelKind, TeamsProjection, TeamsSendCommand } from '../bridge/teamsClient';
import type { RouteModelChoice } from '../bridge/routeModelChoiceClient';
import { teamsErrorMessage } from './teamsErrorMessage';

type SendInput = { readonly channel: TeamsChannelKind; readonly target_agent_id?: string; readonly channel_id?: string; readonly body: string; readonly route_model: RouteModelChoice };
type PendingSend = { readonly input: TeamsSendCommand & { readonly route_model: RouteModelChoice }; readonly channel: TeamsChannelKind; readonly targetAgent: string; readonly channelId: string; readonly body: string; attempts: number; nextRetryAt: number; inFlight: boolean };
export type TeamsSendResolution = Pick<PendingSend, 'channel' | 'targetAgent' | 'channelId' | 'body'> & { readonly commandID: string };
type Page = { readonly before_sequence?: number; readonly after_sequence?: number };
export type TeamsHistoryAction = 'older' | 'newer' | 'latest';
const definitiveCodes = new Set(['ERR-ADMISSION-QUEUE-FULL', 'ERR-TEAMS-VALIDATION']);
const errorCode = (cause: unknown): string | undefined => cause && typeof cause === 'object' && 'code' in cause && typeof (cause as { code?: unknown }).code === 'string' ? (cause as { code: string }).code : undefined;
const isDefinitive = (cause: unknown): boolean => { const code = errorCode(cause); return code !== undefined && definitiveCodes.has(code); };
const sameSend = (pending: PendingSend, next: SendInput): boolean => pending.channel === next.channel && pending.targetAgent === (next.target_agent_id ?? '') && pending.channelId === (next.channel_id ?? '') && pending.body === next.body && pending.input.route_model.account_id === next.route_model.account_id && pending.input.route_model.route_instance_id === next.route_model.route_instance_id && pending.input.route_model.route_type_id === next.route_model.route_type_id && pending.input.route_model.billing_lane_id === next.route_model.billing_lane_id && pending.input.route_model.vendor_model_id === next.route_model.vendor_model_id && pending.input.route_model.execution_mode === next.route_model.execution_mode;
const samePage = (a: Page, b: Page): boolean => a.before_sequence === b.before_sequence && a.after_sequence === b.after_sequence;

/** Exact send commands survive endpoint reconnects and are replayed under their original command id. */
export function useTeamsController(client: HostClient, enabled: boolean, active: boolean) {
  const [projection, setProjection] = useState<TeamsProjection>();
  const [channel, setChannel] = useState<TeamsChannelKind>('broadcast'); const [targetAgent, setTargetAgent] = useState(''); const [channelId, setChannelId] = useState('');
  const [page, setPageState] = useState<Page>({}); const pageRef = useRef<Page>({});
  const selectionRef = useRef<{ channel: TeamsChannelKind; target: string; channelId: string; page: Page }>({ channel: 'broadcast', target: '', channelId: '', page: {} });
  const [error, setError] = useState(''); const [resolvedSend, setResolvedSend] = useState<TeamsSendResolution | null>(null); const [pendingCount, setPendingCount] = useState(0);
  const lastReadOk = useRef(true); const generation = useRef(0); const pendingSends = useRef(new Map<string, PendingSend>());
  const pendingChanged = useCallback(() => { setPendingCount(pendingSends.current.size); }, []);
  const setPage = useCallback((next: Page) => { generation.current++; pageRef.current = next; selectionRef.current = { ...selectionRef.current, page: next }; setPageState(next); }, []);
  const refresh = useCallback(async (nextChannel: TeamsChannelKind, nextTarget = '', nextChannelID = '', requestedPage: Page = pageRef.current) => {
    const current = ++generation.current;
    try {
      const next = await client.teamsRead({ channel: nextChannel, ...(nextTarget ? { target_agent_id: nextTarget } : {}), ...(nextChannelID ? { channel_id: nextChannelID } : {}), ...requestedPage, limit: 100 });
      const selected = selectionRef.current;
      if (current === generation.current && selected.channel === nextChannel && selected.target === nextTarget && selected.channelId === nextChannelID && samePage(selected.page, requestedPage)) {
        for (const message of next.messages) {
          const pending = pendingSends.current.get(message.command_id);
          if (pending && message.channel === pending.channel && (message.channel_id ?? '') === pending.channelId && (message.target_agent_id ?? '') === pending.targetAgent) {
            pendingSends.current.delete(message.command_id); pendingChanged();
            setResolvedSend({ channel: pending.channel, targetAgent: pending.targetAgent, channelId: pending.channelId, body: pending.body, commandID: message.command_id });
          }
        }
        setProjection({ ...next, active_channel: { kind: nextChannel, ...(nextTarget ? { target_agent_id: nextTarget } : {}), ...(nextChannelID ? { channel_id: nextChannelID } : {}) } });
      }
      lastReadOk.current = true;
    } catch { lastReadOk.current = false; /* A failed background read keeps the last observed projection; the bridge already logged the cause. */ }
  }, [client, pendingChanged]);
  const replayPending = useCallback(async () => {
    for (const pending of pendingSends.current.values()) {
      if (pending.inFlight || Date.now() < pending.nextRetryAt) continue;
      pending.inFlight = true;
      try {
        await client.teamsSend(pending.input);
        pendingSends.current.delete(pending.input.command_id); pendingChanged();
        setResolvedSend({ channel: pending.channel, targetAgent: pending.targetAgent, channelId: pending.channelId, body: pending.body, commandID: pending.input.command_id });
        const selected = selectionRef.current;
        if (selected.channel === pending.channel && selected.target === pending.targetAgent && selected.channelId === pending.channelId) await refresh(pending.channel, pending.targetAgent, pending.channelId, selected.page);
      } catch (cause) {
        if (isDefinitive(cause)) { pendingSends.current.delete(pending.input.command_id); pendingChanged(); setError(teamsErrorMessage(cause, 'Teams send was refused.')); }
        else { pending.attempts++; pending.nextRetryAt = Date.now() + Math.min(30_000, 1000 * 2 ** Math.min(pending.attempts, 5)); }
      } finally { pending.inFlight = false; }
      break;
    }
  }, [client, pendingChanged, refresh]);
  useEffect(() => {
    if (!enabled || !active) return;
    // The host pushes 'teams' when a message, delivery, read position or channel changes, 'config' when the agent
    // directory (members, names, enabled) changes and 'conversation.catalog' when a member's conversation route moves;
    // each push re-reads once. The only timer left is the retry of a failed read or an unsent message (below).
    let disposed = false; let retry: ReturnType<typeof setTimeout> | undefined;
    const observe = async () => {
      if (retry !== undefined) { clearTimeout(retry); retry = undefined; }
      await refresh(channel, targetAgent, channelId, pageRef.current);
      if (disposed) return;
      await replayPending();
      if (disposed) return;
      // A failed read, or a send waiting out its backoff, has no push coming: retry at the earliest moment one is due.
      let delay: number | undefined = lastReadOk.current ? undefined : 2000;
      for (const pending of pendingSends.current.values()) delay = Math.min(delay ?? Infinity, Math.max(250, pending.nextRetryAt - Date.now()));
      if (delay !== undefined) retry = setTimeout(() => void observe(), delay);
    };
    const unsubscribe = subscribePushedRead(client, ['teams', 'config', 'conversation.catalog'], observe, { minGapMs: 500 });
    return () => { disposed = true; generation.current++; unsubscribe(); if (retry !== undefined) clearTimeout(retry); };
  }, [active, channel, channelId, client, enabled, page, refresh, replayPending, targetAgent]);
  const history = useCallback((action: TeamsHistoryAction) => {
    const bounds = projection?.history; if (!bounds) return;
    if (action === 'latest') { setPage({}); return; }
    if (action === 'older' && bounds.has_older && bounds.oldest_sequence > 0) setPage({ before_sequence: bounds.oldest_sequence });
    if (action === 'newer' && bounds.has_newer && bounds.newest_sequence > 0) setPage({ after_sequence: bounds.newest_sequence });
  }, [projection, setPage]);
  const send = useCallback(async (command: SendInput) => {
    setError('');
    let pending = [...pendingSends.current.values()].find((item) => sameSend(item, command));
    if (pending?.inFlight) throw new Error('Teams is checking whether this message was sent.');
    if (!pending) {
      const command_id = globalThis.crypto?.randomUUID?.(); if (!command_id) throw new Error('Teams command identity is unavailable.');
      const input: PendingSend["input"] = { command_id, channel: command.channel, ...(command.target_agent_id ? { target_agent_id: command.target_agent_id } : {}), ...(command.channel_id ? { channel_id: command.channel_id } : {}), body: command.body, route_model: command.route_model };
      pending = { input, channel: command.channel, targetAgent: command.target_agent_id ?? '', channelId: command.channel_id ?? '', body: command.body, attempts: 0, nextRetryAt: 0, inFlight: false };
      pendingSends.current.set(command_id, pending); pendingChanged();
    }
    pending.inFlight = true;
    try {
      await client.teamsSend(pending.input); pendingSends.current.delete(pending.input.command_id); pendingChanged();
      setResolvedSend({ channel: pending.channel, targetAgent: pending.targetAgent, channelId: pending.channelId, body: pending.body, commandID: pending.input.command_id });
    } catch (cause) {
      if (!pendingSends.current.has(pending.input.command_id)) return;
      if (isDefinitive(cause)) { pendingSends.current.delete(pending.input.command_id); pendingChanged(); }
      else { pending.attempts++; pending.nextRetryAt = Date.now() + Math.min(30_000, 1000 * 2 ** Math.min(pending.attempts, 5)); }
      throw cause;
    } finally { pending.inFlight = false; }
    const selected = selectionRef.current; if (selected.channel === command.channel && selected.target === (command.target_agent_id ?? '') && selected.channelId === (command.channel_id ?? '')) await refresh(command.channel, command.target_agent_id ?? '', command.channel_id ?? '', selected.page);
  }, [client, pendingChanged, refresh]);
  const markRead = useCallback(async (nextChannel: TeamsChannelKind, nextTarget: string | undefined, nextChannelID: string | undefined, sequence: number, activitySequence = sequence) => {
    await client.teamsMarkRead({ channel: nextChannel, ...(nextTarget ? { target_agent_id: nextTarget } : {}), ...(nextChannelID ? { channel_id: nextChannelID } : {}), sequence, activity_sequence: activitySequence });
    const selected = selectionRef.current; if (selected.channel === nextChannel && selected.target === (nextTarget ?? '') && selected.channelId === (nextChannelID ?? '')) await refresh(nextChannel, nextTarget ?? '', nextChannelID ?? '', selected.page);
  }, [client, refresh]);
  const refreshDirectory = useCallback(async () => {
    const current = ++generation.current;
    try {
      const next = await client.teamsRead({ channel: 'broadcast', limit: 100 });
      if (current !== generation.current) return;
      const selected = selectionRef.current;
      setProjection((previous) => previous ? { ...previous, directory: next.directory } : { ...next, active_channel: { kind: selected.channel, ...(selected.target ? { target_agent_id: selected.target } : {}), ...(selected.channelId ? { channel_id: selected.channelId } : {}) } });
    } catch { /* A failed background read keeps the last observed directory; the bridge already logged the cause. */ }
  }, [client]);
  const selectChannel = useCallback((nextChannel: TeamsChannelKind, nextTarget = '', nextChannelID = '') => { generation.current++; setError(''); selectionRef.current = { channel: nextChannel, target: nextTarget, channelId: nextChannelID, page: {} }; setChannel(nextChannel); setTargetAgent(nextTarget); setChannelId(nextChannelID); setPage({}); setProjection(undefined); setError(''); }, [setPage]);
  return { projection, error, resolvedSend, pendingCount, channel, targetAgent, channelId, refresh, refreshDirectory, onTeamsSelectChannel: selectChannel, onTeamsHistory: history, onTeamsSend: send, onTeamsMarkRead: markRead };
}
