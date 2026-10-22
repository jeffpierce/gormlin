import { useCallback, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { TeamsChannelCommand, TeamsChannelMutation, TeamsNamedChannel } from '../bridge/teamsWire';
import { teamsErrorMessage } from './teamsErrorMessage';

interface PendingCommand { readonly command: TeamsChannelCommand; readonly error: string }
interface ChannelState {
  readonly channels: readonly TeamsNamedChannel[]; readonly catalogRevision?: number; readonly nextAfter?: number; readonly hasMore: boolean;
  readonly loading: boolean; readonly error: string; readonly notice: string;
  readonly createName: string; readonly renameDrafts: Readonly<Record<string, string>>;
  readonly memberDrafts: Readonly<Record<string, string>>;
  readonly selectedChannelId: string; readonly pending: readonly PendingCommand[];
}
const empty: ChannelState = { channels: [], hasMore: false, loading: false, error: '', notice: '', createName: '', renameDrafts: {}, memberDrafts: {}, selectedChannelId: '', pending: [] };
const message = (cause: unknown): string => teamsErrorMessage(cause, 'The Teams channel command could not be observed.');
const codeOf = (cause: unknown): string | undefined => cause && typeof cause === 'object' && 'code' in cause && typeof (cause as { code?: unknown }).code === 'string' ? (cause as { code: string }).code : undefined;
const nameValid = (name: string): boolean => Array.from(name.trim()).length > 0 && Array.from(name.trim()).length <= 256;

/** Catalogue, drafts and exact management commands persist per principal across endpoint reconnects. */
export function useTeamsChannelsController(client: HostClient, scopeKey: string, observationKey = scopeKey) {
  const [scopes, setScopes] = useState<ReadonlyMap<string, ChannelState>>(() => new Map());
  const scopesRef = useRef(scopes); scopesRef.current = scopes;
  const state = scopes.get(scopeKey) ?? empty;
  const generation = useRef(new Map<string, number>()); const allPagesInFlight = useRef(new Set<string>()); const commandInFlight = useRef(new Set<string>());
  const observationRef = useRef({ scopeKey, observationKey }); observationRef.current = { scopeKey, observationKey };
  const update = useCallback((change: (current: ChannelState) => ChannelState) => {
    setScopes((previous) => { const next = new Map(previous); next.set(scopeKey, change(next.get(scopeKey) ?? empty)); return next; });
  }, [scopeKey]);
  const nextGeneration = useCallback((key: string) => { const value = (generation.current.get(key) ?? 0) + 1; generation.current.set(key, value); return value; }, []);
  const currentRead = useCallback((key: string, value: number) => observationRef.current.observationKey === key && generation.current.get(key) === value, []);
  const refresh = useCallback(async (afterSequence?: number) => {
    if (!scopeKey || !observationKey) return;
    const key = observationKey; const requestGeneration = nextGeneration(key);
    update((current) => ({ ...current, loading: true, error: '' }));
    try {
      const page = await client.teamsChannelsList({ ...(afterSequence === undefined ? {} : { after_sequence: afterSequence }), limit: 100, include_archived: true });
      if (!currentRead(key, requestGeneration)) return;
      const observed = scopesRef.current.get(scopeKey) ?? empty;
      const restart = afterSequence !== undefined && observed.catalogRevision !== page.revision;
      if (restart) {
        update((current) => ({ ...current, loading: false }));
        if (currentRead(key, requestGeneration)) void refresh();
        return;
      }
      update((current) => {
        const rows = new Map((afterSequence === undefined ? [] : current.channels).map((item) => [item.channel_id, item]));
        for (const item of page.channels) rows.set(item.channel_id, item);
        return { ...current, channels: [...rows.values()].sort((a, b) => a.sequence - b.sequence), catalogRevision: page.revision,
          nextAfter: page.next_after_sequence, hasMore: page.has_more, loading: false, error: '' };
      });
    } catch (cause) {
      if (currentRead(key, requestGeneration)) update((current) => ({ ...current, loading: false, error: message(cause) }));
    }
  }, [client, currentRead, nextGeneration, observationKey, scopeKey, update]);
  const loadMore = useCallback(() => { if (!state.loading && state.hasMore && state.nextAfter !== undefined) void refresh(state.nextAfter); }, [refresh, state.hasMore, state.loading, state.nextAfter]);
  const refreshAll = useCallback(async () => {
    if (!scopeKey || !observationKey || allPagesInFlight.current.has(observationKey)) return;
    const key = observationKey; allPagesInFlight.current.add(key);
    const requestGeneration = nextGeneration(key);
    update((current) => ({ ...current, loading: true, error: '' }));
    try {
      let completed: Map<string, TeamsNamedChannel> | undefined;
      let catalogRevision = 0; let nextAfter: number | undefined; let hasMore = false;
      while (completed === undefined) {
        const rows = new Map<string, TeamsNamedChannel>(); let afterSequence: number | undefined; let revision: number | undefined; let restart = false;
        do {
          const page = await client.teamsChannelsList({ ...(afterSequence === undefined ? {} : { after_sequence: afterSequence }), limit: 100, include_archived: true });
          if (!currentRead(key, requestGeneration)) return;
          if (revision !== undefined && page.revision !== revision) { restart = true; break; }
          revision = page.revision; for (const item of page.channels) rows.set(item.channel_id, item);
          hasMore = page.has_more; nextAfter = page.next_after_sequence; afterSequence = page.next_after_sequence;
        } while (hasMore);
        if (!restart) { completed = rows; catalogRevision = revision ?? 0; }
      }
      if (currentRead(key, requestGeneration)) update((current) => ({ ...current, channels: [...completed!.values()].sort((a, b) => a.sequence - b.sequence), catalogRevision, nextAfter, hasMore, loading: false, error: '' }));
    } catch (cause) {
      if (currentRead(key, requestGeneration)) update((current) => ({ ...current, loading: false, error: message(cause) }));
    } finally { allPagesInFlight.current.delete(key); }
  }, [client, currentRead, nextGeneration, observationKey, scopeKey, update]);
  const dispatch = useCallback(async (command: TeamsChannelCommand): Promise<TeamsChannelMutation | undefined> => {
    if (!scopeKey || !observationKey || observationRef.current.scopeKey !== scopeKey) return;
    const key = `${scopeKey}:${command.command_id}`;
    if (commandInFlight.current.has(key)) return;
    commandInFlight.current.add(key);
    update((current) => ({ ...current, error: '', pending: current.pending.map((item) => item.command.command_id === command.command_id ? { ...item, error: '' } : item) }));
    try {
      const mutation = await client.teamsChannelsManage(command);
      update((current) => {
        const rows = new Map(current.channels.map((item) => [item.channel_id, item])); rows.set(mutation.channel.channel_id, mutation.channel);
        return { ...current, channels: [...rows.values()].sort((a, b) => a.sequence - b.sequence), pending: current.pending.filter((item) => item.command.command_id !== command.command_id), notice: `${mutation.channel.name} ${mutation.disposition}${mutation.replayed ? ' (replayed)' : ''}.`, error: '' };
      });
      if (observationRef.current.scopeKey === scopeKey) void refresh();
      return mutation;
    } catch (cause) {
      const code = codeOf(cause); const failure = message(cause);
      update((current) => ({ ...current, error: failure, pending: code?.startsWith('ERR-TEAMS-')
        ? current.pending.filter((item) => item.command.command_id !== command.command_id)
        : current.pending.map((item) => item.command.command_id === command.command_id ? { ...item, error: failure } : item) }));
    } finally { commandInFlight.current.delete(key); }
  }, [client, observationKey, refresh, scopeKey, update]);
  const begin = useCallback((action: TeamsChannelCommand['action'], fields: Omit<TeamsChannelCommand, 'command_id' | 'action'>) => {
    const commandId = globalThis.crypto?.randomUUID?.();
    if (!commandId) { update((current) => ({ ...current, error: 'Teams command identity is unavailable.' })); return; }
    const command = { ...fields, action, command_id: commandId } as TeamsChannelCommand;
    update((current) => ({ ...current, pending: [...current.pending, { command, error: '' }], error: '', notice: '' }));
    void dispatch(command);
  }, [dispatch, update]);
  const create = useCallback(() => {
    if (!nameValid(state.createName)) { update((current) => ({ ...current, error: 'Channel names must contain 1 to 256 characters.' })); return; }
    begin('create', { name: state.createName.trim() });
  }, [begin, state.createName, update]);
  const rename = useCallback((channel: TeamsNamedChannel) => {
    const name = (state.renameDrafts[channel.channel_id] ?? channel.name).trim();
    if (!nameValid(name)) { update((current) => ({ ...current, error: 'Channel names must contain 1 to 256 characters.' })); return; }
    begin('rename', { channel_id: channel.channel_id, expected_revision: channel.revision, name });
  }, [begin, state.renameDrafts, update]);
  const archive = useCallback((channel: TeamsNamedChannel) => begin('archive', { channel_id: channel.channel_id, expected_revision: channel.revision }), [begin]);
  const assign = useCallback((channel: TeamsNamedChannel, standingAgentId: string) => {
    if (!channel.member_agent_ids.includes(standingAgentId)) begin('assign', { channel_id: channel.channel_id, expected_revision: channel.revision, standing_agent_id: standingAgentId });
  }, [begin]);
  const remove = useCallback((channel: TeamsNamedChannel, standingAgentId: string) => {
    if (channel.member_agent_ids.includes(standingAgentId)) begin('remove', { channel_id: channel.channel_id, expected_revision: channel.revision, standing_agent_id: standingAgentId });
  }, [begin]);
  const retry = useCallback((commandId: string) => { const pending = state.pending.find((item) => item.command.command_id === commandId); if (pending) void dispatch(pending.command); }, [dispatch, state.pending]);
  const setCreateName = useCallback((value: string) => update((current) => ({ ...current, createName: value })), [update]);
  const setRenameDraft = useCallback((id: string, value: string) => update((current) => ({ ...current, renameDrafts: { ...current.renameDrafts, [id]: value } })), [update]);
  const setMemberDraft = useCallback((id: string, value: string) => update((current) => ({ ...current, memberDrafts: { ...current.memberDrafts, [id]: value } })), [update]);
  const setSelectedChannelId = useCallback((value: string) => update((current) => ({ ...current, selectedChannelId: value })), [update]);
  return { ...state, activeChannels: state.channels.filter((item) => item.state === 'active'), archivedChannels: state.channels.filter((item) => item.state === 'archived'), refresh, refreshAll, loadMore, create, rename, archive, assign, remove, retry, setCreateName, setRenameDraft, setMemberDraft, setSelectedChannelId };
}

export type TeamsChannelsController = ReturnType<typeof useTeamsChannelsController>;
