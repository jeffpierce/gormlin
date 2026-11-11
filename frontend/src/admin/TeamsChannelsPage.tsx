import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, type FormEvent } from 'react';
import type { TeamsMember } from '../bridge/teamsClient';
import type { TeamsChannelsController } from '../control-plane/useTeamsChannelsController';
import './teamsChannelsPage.css';

interface Props {
  readonly controller: TeamsChannelsController;
  readonly directory: readonly TeamsMember[];
  readonly onOpenTeamChannel: (channelId: string) => void;
  readonly onRefreshDirectory: () => Promise<void>;
}

const channelNameInput = (value: string): string => {
  const trimmed = value.trim();
  const name = Array.from(trimmed);
  if (name.length <= 256) return value;
  const leading = value.match(/^\s*/u)?.[0] ?? '';
  const trailing = value.match(/\s*$/u)?.[0] ?? '';
  return `${leading}${name.slice(0, 256).join('')}${trailing}`;
};

export function TeamsChannelsPage({ controller, directory, onOpenTeamChannel, onRefreshDirectory }: Props) {
  const { channels, activeChannels, archivedChannels, pending, loading, error, notice, createName, renameDrafts, memberDrafts, catalogRevision } = controller;
  useEffect(() => { void controller.refresh(); void onRefreshDirectory(); }, [controller.refresh, onRefreshDirectory]);
  const create = (event: FormEvent) => { event.preventDefault(); controller.create(); };
  const directoryName = (id: string) => directory.find((member) => member.standing_agent_id === id)?.display_name ?? id;
  return <section className="adminView__section teamsChannelsPage" aria-labelledby="admin-team-channels-heading">
    <header className="adminView__pageHeader"><h1 id="admin-team-channels-heading" tabIndex={-1}>Team channels</h1><p title="Create named Teams destinations, manage exact membership, and open retained history.">Create Teams channels and set which agents belong.</p></header>
    {error && <p className="adminRuntime__notice teamsChannelsPage__error" role="alert"><CodedMessage text={error} /></p>}
    {notice && <p className="adminRuntime__notice" role="status">{notice}</p>}
    <form className="adminRuntime__card teamsChannelsPage__create" onSubmit={create}>
      <div className="adminRuntime__cardHeader"><h2>Create a team channel</h2></div>
      <label className="adminRuntime__field">Channel name
        <input value={createName} maxLength={512} onChange={(event) => controller.setCreateName(channelNameInput(event.target.value))} />
      </label>
      <button type="submit" disabled={loading}>Create channel</button>
    </form>
    <section className="adminRuntime__card" aria-labelledby="teams-active-channels-heading">
      <div className="adminRuntime__cardHeader"><h2 id="teams-active-channels-heading">Active channels</h2><span>{catalogRevision === undefined ? 'Catalog revision unavailable' : `Catalog revision ${catalogRevision}`}</span></div>
      <button type="button" disabled={loading} onClick={() => void controller.refresh()}>{loading ? 'Refreshing…' : 'Refresh channels'}</button>
      {activeChannels.length === 0 && <p className="adminRuntime__help">{loading ? 'Reading team channels…' : 'No active team channels are observed.'}</p>}
      <ul className="teamsChannelsPage__list">{activeChannels.map((channel) => <li key={channel.channel_id}>
        <div className="teamsChannelsPage__identity"><strong>{channel.name}</strong><span title={channel.channel_id}>{channel.channel_id}</span><span>Channel revision {channel.revision} · {channel.member_agent_ids.length} assigned {channel.member_agent_ids.length === 1 ? 'agent' : 'agents'}</span></div>
        <label className="adminRuntime__field">Rename channel
          <input value={renameDrafts[channel.channel_id] ?? channel.name} maxLength={512} onChange={(event) => controller.setRenameDraft(channel.channel_id, channelNameInput(event.target.value))} />
        </label>
        <div className="teamsChannelsPage__membership"><span>Assigned agents</span>
          {channel.member_agent_ids.length === 0 ? <p className="adminRuntime__help">No agents assigned.</p> : <ul>{channel.member_agent_ids.map((id) => <li key={id}><span title={id}>{directoryName(id)} <code>{id}</code></span><button type="button" onClick={() => controller.remove(channel, id)}>Remove</button></li>)}</ul>}
          <label className="adminRuntime__field">Assign an agent
            <select value={memberDrafts[channel.channel_id] ?? ''} onChange={(event) => controller.setMemberDraft(channel.channel_id, event.target.value)}>
              <option value="">Select a configured agent</option>
              {directory.map((member) => <option key={member.standing_agent_id} value={member.standing_agent_id}>{member.display_name} · {member.standing_agent_id}</option>)}
            </select>
          </label>
          <button type="button" disabled={!memberDrafts[channel.channel_id] || channel.member_agent_ids.includes(memberDrafts[channel.channel_id])} onClick={() => controller.assign(channel, memberDrafts[channel.channel_id] ?? '')}>Assign agent</button>
        </div>
        <div className="teamsChannelsPage__actions"><button type="button" onClick={() => controller.rename(channel)}>Rename</button><button type="button" onClick={() => { controller.setSelectedChannelId(channel.channel_id); onOpenTeamChannel(channel.channel_id); }}>Open in Teams</button><button type="button" onClick={() => controller.archive(channel)}>Archive</button></div>
      </li>)}</ul>
    </section>
    <section className="adminRuntime__card" aria-labelledby="teams-archived-channels-heading">
      <div className="adminRuntime__cardHeader"><h2 id="teams-archived-channels-heading">Archived channels</h2><span>{archivedChannels.length} shown</span></div>
      {archivedChannels.length === 0 && <p className="adminRuntime__help">No archived team channels are observed.</p>}
      <ul className="teamsChannelsPage__list">{archivedChannels.map((channel) => <li key={channel.channel_id}>
        <div className="teamsChannelsPage__identity"><strong>{channel.name}</strong><span title={channel.channel_id}>{channel.channel_id}</span><span>Channel revision {channel.revision} · {channel.member_agent_ids.length} assigned {channel.member_agent_ids.length === 1 ? 'agent' : 'agents'}</span></div>
        <button type="button" onClick={() => { controller.setSelectedChannelId(channel.channel_id); onOpenTeamChannel(channel.channel_id); }}>Open history</button>
        <button type="button" onClick={() => controller.unarchive(channel)}>Unarchive</button>
      </li>)}</ul>
    </section>
    {controller.hasMore && <button type="button" disabled={loading} onClick={controller.loadMore}>{loading ? 'Loading…' : 'Load more channels'}</button>}
    {pending.map((item) => <div className="teamsChannelsPage__pending" key={item.command.command_id}>
      <p>Command {item.command.command_id} has no confirmed result yet.</p>{item.error && <p role="alert"><CodedMessage text={item.error} /></p>}
      <button type="button" onClick={() => controller.retry(item.command.command_id)}>Retry exact command</button>
    </div>)}
    <p className="adminRuntime__help">{channels.length} channel records currently retained in this loaded page set.</p>
  </section>;
}

export default TeamsChannelsPage;
