import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import type { HostClient } from '../bridge/client';
import type { RouteModelChoice } from '../bridge/routeModelChoiceWire';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import type { ControlPlane } from './useControlPlane';
import type { TeamsChannelKind, TeamsMember, TeamsNamedChannel, TeamsProjection, TeamsSendInput } from './TeamsViewTypes';
import type { TeamsHistoryAction, TeamsSendResolution } from './useTeamsController';
import { TeamsAvatar } from './TeamsAvatar';
import { TeamsStream } from './TeamsStream';
import { TeamsRuntimeDetails } from './TeamsRuntimeDetails';
import { TeamsHistoryMenu } from './TeamsHistoryMenu';
import { teamsErrorMessage } from './teamsErrorMessage';
import './TeamsSurface.css';

export interface TeamsSurfaceProps {
  plane: ControlPlane; client: HostClient; onOpenConversation: (id: string) => Promise<void>; onOpenJobs: () => void; projection?: TeamsProjection; teamsError?: string;
  onTeamsSelectChannel?: (channel: TeamsChannelKind, targetAgentId?: string, channelId?: string) => void; onTeamsSend?: (input: TeamsSendInput) => Promise<void>;
  onTeamsHistory?: (action: TeamsHistoryAction) => void;
  resolvedSend?: TeamsSendResolution | null;
  pendingSendCount?: number;
  onTeamsMarkRead?: (channel: TeamsChannelKind, targetAgentId: string | undefined, channelId: string | undefined, sequence: number, activitySequence: number) => Promise<void>; observationControls?: ReactNode;
  selectedRouteModel?: RouteModelChoice | null; onChooseModel?: () => void;
  namedChannels?: readonly TeamsNamedChannel[];
}

// Contract (teams-collaboration.v1.md "Destinations and identity"): status must come
// from an explicit host observation, or the surface reports the member unavailable —
// so an undeclared/missing status renders "Unavailable", not the generic "Unknown"
// that an explicitly host-reported 'unknown' status still earns.
const memberState = (member: TeamsMember) => member.status === 'needs_attention' ? 'failed' : member.status === 'working' ? 'running' : member.status === 'held' ? 'holding' : member.status === 'available' ? 'healthy' : member.status === 'unknown' ? 'unknown' : 'unavailable';
const memberLabel = (member: TeamsMember): string => member.status === 'needs_attention' ? 'Needs attention' : member.status === 'working' ? 'Working' : member.status === 'held' ? 'Held' : member.status === 'available' ? 'Available' : member.status === 'unknown' ? 'Unknown' : 'Unavailable';
const bodyBytes = (value: string): number => (typeof TextEncoder === 'undefined' ? value.length : new TextEncoder().encode(value).length);
const TEAMS_BODY_BYTE_LIMIT = 8192;

export function TeamsSurface({ plane, client, onOpenConversation, onOpenJobs, projection, teamsError, onTeamsSelectChannel, onTeamsHistory, onTeamsSend, onTeamsMarkRead, resolvedSend, pendingSendCount = 0, observationControls, selectedRouteModel, onChooseModel, namedChannels = [] }: TeamsSurfaceProps) {
  const [channel, setChannel] = useState<TeamsChannelKind>(projection?.active_channel?.kind ?? 'broadcast');
  const [targetAgent, setTargetAgent] = useState(projection?.active_channel?.target_agent_id ?? ''); const [teamChannelId, setTeamChannelId] = useState(projection?.active_channel?.channel_id ?? ''); const [eventsOnly, setEventsOnly] = useState(false); const [agentFilter, setAgentFilter] = useState('');
  const [body, setBody] = useState(''); const [sendError, setSendError] = useState(''); const [sending, setSending] = useState(false); const sendingRef = useRef(false); const selectionRef = useRef({ channel, target: targetAgent, channelId: teamChannelId }); const [markError, setMarkError] = useState(''); const [marking, setMarking] = useState(false);
  const lastResolvedCommand = useRef('');
  useEffect(() => {
    if (!resolvedSend || lastResolvedCommand.current === resolvedSend.commandID) return;
    lastResolvedCommand.current = resolvedSend.commandID;
    if (selectionRef.current.channel === resolvedSend.channel && selectionRef.current.target === resolvedSend.targetAgent && selectionRef.current.channelId === resolvedSend.channelId) {
      if (body.trim() === resolvedSend.body) setBody('');
      setSendError('');
    }
  }, [body, resolvedSend]);
  const [recovering, setRecovering] = useState(false); const [recoverStatus, setRecoverStatus] = useState('');
  const bodyOverLimit = bodyBytes(body) > TEAMS_BODY_BYTE_LIMIT;
  useEffect(() => { const active = projection?.active_channel; if (active) { const nextTarget = active.target_agent_id ?? ''; const nextChannelId = active.channel_id ?? ''; selectionRef.current = { channel: active.kind, target: nextTarget, channelId: nextChannelId }; setChannel(active.kind); setTargetAgent(nextTarget); setTeamChannelId(nextChannelId); } }, [projection?.active_channel?.kind, projection?.active_channel?.target_agent_id, projection?.active_channel?.channel_id]);
  const snapshot = plane.snapshot; const run = snapshot?.run; const tasks = run?.tasks ?? []; const directoryMembers = projection?.directory.members ?? [];
  const selectedMember = directoryMembers.find((member) => member.standing_agent_id === targetAgent); const selectedTeam = projection?.active_team_channel?.channel_id === teamChannelId ? projection.active_team_channel : namedChannels.find((item) => item.channel_id === teamChannelId);
  const canSend = channel === 'broadcast' || channel === 'agent' ? channel === 'broadcast' || Boolean(targetAgent) : selectedTeam?.state === 'active';
  const activeProjection = projection?.active_channel?.kind === channel && (channel === 'broadcast' || channel === 'agent' ? (channel === 'broadcast' || projection.active_channel.target_agent_id === targetAgent) : projection.active_channel.channel_id === teamChannelId) ? projection : undefined;
  const messages = useMemo(() => (activeProjection?.messages ?? []).filter((message) => message.channel === channel && (channel === 'broadcast' || channel === 'agent' ? (channel === 'broadcast' || message.target_agent_id === targetAgent) : message.channel_id === teamChannelId)), [activeProjection, channel, targetAgent, teamChannelId]);
  const channelSummary = activeProjection?.channels.find((item) => item.channel === channel && (channel === 'broadcast' ? true : channel === 'agent' ? item.target_agent_id === targetAgent : item.channel_id === teamChannelId));
  const members = channel === 'team' ? projection?.channel_members ?? directoryMembers : directoryMembers;
  const observedMemberCount = channel === 'broadcast' ? directoryMembers.filter((member) => member.enabled).length : channel === 'agent' ? selectedMember ? 1 : 0 : selectedTeam?.member_agent_ids.length ?? 0;
  const railChannels = [...namedChannels];
  if (selectedTeam?.state === 'archived' && !railChannels.some((item) => item.channel_id === selectedTeam.channel_id)) railChannels.push(selectedTeam);
  const memberRows = channel === 'team'
    ? (selectedTeam?.member_agent_ids ?? []).map((id) => ({ id, member: members.find((item) => item.standing_agent_id === id) }))
    : directoryMembers.map((member) => ({ id: member.standing_agent_id, member }));
  const channelTitle = channel === 'broadcast' ? 'main' : channel === 'agent' ? selectedMember?.display_name ?? 'agent' : selectedTeam?.name ?? 'team';
  const channelSubtitle = channel === 'broadcast' ? 'Broadcast — every agent receives this'
    : channel === 'agent' ? 'Direct message'
      : selectedTeam?.state === 'archived' ? 'Archived channel'
        : `Team channel · ${observedMemberCount} assigned ${observedMemberCount === 1 ? 'agent' : 'agents'}`;
  const unreadCount = channelSummary?.unread_count ?? 0; const history = activeProjection?.history;
  const streamRef = useRef<HTMLDivElement>(null); const atBottomRef = useRef(true); const latestPageRef = useRef(false);
  const isLatestPage = Boolean(activeProjection && history && !history.has_newer);
  const latestPageKey = isLatestPage && history ? `${channel}:${targetAgent}:${teamChannelId}:${history.newest_sequence}:${messages.length}:${channelSummary?.latest_activity_sequence ?? 0}` : '';
  useEffect(() => {
    if (!isLatestPage || !history) { latestPageRef.current = false; return; }
    const enteredLatest = !latestPageRef.current;
    latestPageRef.current = true;
    if (!enteredLatest && !atBottomRef.current) return;
    const frame = requestAnimationFrame(() => { const element = streamRef.current; if (element) element.scrollTop = element.scrollHeight; });
    return () => cancelAnimationFrame(frame);
  }, [isLatestPage, latestPageKey]);
  const handleStreamScroll = () => { const element = streamRef.current; if (element) atBottomRef.current = element.scrollHeight - element.scrollTop - element.clientHeight < 24; };
  const agentIds = [...new Set(tasks.map((task) => task.spec.standing_agent_id))]; const selectedAgent = agentIds.includes(agentFilter) ? agentFilter : '';
  const name = (id: string): string => snapshot?.agents?.find((agent) => agent.standing_agent_id === id)?.display_name ?? directoryMembers.find((member) => member.standing_agent_id === id)?.display_name ?? id;
  const resultRows = tasks.filter((task) => !selectedAgent || task.spec.standing_agent_id === selectedAgent).flatMap((task) => task.attempts.flatMap((attempt) => attempt.results.map((result) => ({ task, attempt, result }))));
  const chooseChannel = (next: TeamsChannelKind, id = '') => { const target = next === 'agent' ? id : ''; const channelId = next === 'team' ? id : ''; selectionRef.current = { channel: next, target, channelId }; latestPageRef.current = false; atBottomRef.current = true; setChannel(next); setTargetAgent(target); setTeamChannelId(channelId); setSendError(''); setMarkError(''); onTeamsSelectChannel?.(next, target || undefined, channelId || undefined); };
  const send = async () => {
    if (sendingRef.current || !onTeamsSend || !body.trim() || !canSend || !selectedRouteModel) return;
    const sentChannel = channel; const sentTarget = targetAgent; const sentBody = body.trim();
    if (bodyBytes(sentBody) > TEAMS_BODY_BYTE_LIMIT) { setSendError(`This message is ${bodyBytes(sentBody)} UTF-8 bytes, over the ${TEAMS_BODY_BYTE_LIMIT}-byte limit.`); return; }
    sendingRef.current = true; setSending(true); setSendError('');
    try { await onTeamsSend({ channel: sentChannel, target_agent_id: sentChannel === 'agent' ? sentTarget : undefined, channel_id: sentChannel === 'team' ? teamChannelId : undefined, body: sentBody, route_model: selectedRouteModel }); if (selectionRef.current.channel === sentChannel && selectionRef.current.target === sentTarget && selectionRef.current.channelId === (sentChannel === 'team' ? teamChannelId : '')) setBody(''); }
    catch (error) { if (selectionRef.current.channel === sentChannel && selectionRef.current.target === sentTarget && selectionRef.current.channelId === (sentChannel === 'team' ? teamChannelId : '')) setSendError(teamsErrorMessage(error, 'The host rejected this message.')); } finally { sendingRef.current = false; setSending(false); }
  };
  // Contract's "Explicit recovery may retry only pending/accepted rows and
  // must leave uncertain rows visible for an operator decision" — teamsRecover
  // is bridge-exposed (client.teamsRecover) but had no UI call site.
  const recover = async () => {
    if (recovering) return; setRecovering(true); setRecoverStatus('');
    try { const reply = await client.teamsRecover(); setRecoverStatus(`Recovery settled ${reply.settled} pending ${reply.settled === 1 ? 'delivery' : 'deliveries'}.`); }
    catch (error) { setRecoverStatus(teamsErrorMessage(error, 'Teams recovery could not be completed.')); }
    finally { setRecovering(false); }
  };
  const markRead = async () => { if (!channelSummary || !onTeamsMarkRead || marking || channelSummary.unread_count === 0) return; const markedChannel = channel; const markedTarget = targetAgent; const markedChannelId = teamChannelId; const last = messages[messages.length - 1]; setMarking(true); setMarkError(''); try { await onTeamsMarkRead(markedChannel, markedChannel === 'agent' ? markedTarget : undefined, markedChannel === 'team' ? markedChannelId : undefined, last?.sequence ?? history?.newest_sequence ?? 0, channelSummary.latest_activity_sequence); } catch (error) { if (selectionRef.current.channel === markedChannel && selectionRef.current.target === markedTarget && selectionRef.current.channelId === markedChannelId) setMarkError(teamsErrorMessage(error, 'The Teams read position could not be saved.')); } finally { setMarking(false); } };
  const channelBadge = (kind: TeamsChannelKind, id?: string) => { const item = projection?.channels.find((candidate) => candidate.channel === kind && (kind === 'broadcast' ? true : kind === 'agent' ? candidate.target_agent_id === id : candidate.channel_id === id)); return item && item.unread_count > 0 ? <span className="teamsSurface__channelBadge" aria-label={`${item.unread_count} unread`}>{item.unread_count > 99 ? '99+' : item.unread_count}</span> : null; };
  return <section className="teamsSurface" aria-label="Teams collaboration"><div className="teamsSurface__layout">
    <aside className="teamsSurface__channels" aria-label="Teams channels"><div className="teamsSurface__channelScroll"><div className="teamsSurface__group">Broadcast</div><button type="button" className={channel === 'broadcast' ? 'is-selected' : ''} onClick={() => chooseChannel('broadcast')}><span className="teamsSurface__channelGlyph" aria-hidden="true">#</span><span>main</span>{channelBadge('broadcast')}</button>{railChannels.map((item) => <button type="button" key={item.channel_id} className={channel === 'team' && teamChannelId === item.channel_id ? 'is-selected' : ''} onClick={() => chooseChannel('team', item.channel_id)} aria-label={`${item.state === 'archived' ? 'Archived channel' : 'Team channel'} ${item.name}`}><span className="teamsSurface__channelGlyph" aria-hidden="true">#</span><span>{item.name}</span>{channelBadge('team', item.channel_id)}</button>)}<div className="teamsSurface__group">Agents</div>{directoryMembers.length === 0 && <p className="teamsSurface__empty">No observed agent membership.</p>}{directoryMembers.map((member) => <button type="button" key={member.standing_agent_id} className={channel === 'agent' && targetAgent === member.standing_agent_id ? 'is-selected' : ''} onClick={() => chooseChannel('agent', member.standing_agent_id)}><span className="teamsSurface__channelGlyph" aria-hidden="true">#</span><span>{member.display_name}</span>{channelBadge('agent', member.standing_agent_id)}</button>)}</div></aside>
    <div className="teamsSurface__room" data-context-menu-pane="teams">
      <header className="teamsSurface__roomHeader">
        <div className="teamsSurface__roomTitle">
          <h2># {channelTitle}</h2><span>{channelSubtitle}</span>
          {projection && <small className="teamsSurface__memberPill" aria-label={`${observedMemberCount} assigned ${observedMemberCount === 1 ? 'agent' : 'agents'}`}><i aria-hidden="true" />{observedMemberCount} {observedMemberCount === 1 ? 'agent' : 'agents'}</small>}
          {unreadCount > 0 && <small className="teamsSurface__unread">{unreadCount} unread</small>}
        </div>
        <button type="button" className="teamsSurface__eventsToggle" aria-pressed={eventsOnly} onClick={() => setEventsOnly((value) => !value)}>
          <svg viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" aria-hidden="true"><path d="M3 4.6h10M4.6 8h6.8M6.4 11.4h3.2" /></svg><span>Events only</span>
        </button>
        <details className="teamsSurface__observation">
          <summary>Run and host details</summary>
          <div>
            <label>Selected run<select value={plane.selectedRunId} onChange={(event) => { plane.selectRun(event.target.value); setAgentFilter(''); }}>{!snapshot?.runs.length && <option value="">No runs observed</option>}{run && !snapshot?.runs.some((item) => item.run_id === run.run_id) && <option value={run.run_id}>{run.title}</option>}{snapshot?.runs.map((item) => <option key={item.run_id} value={item.run_id}>{item.title} · {item.state}</option>)}</select></label>
            <label>Agent<select value={selectedAgent} onChange={(event) => setAgentFilter(event.target.value)}><option value="">All run agents</option>{agentIds.map((id) => <option key={id} value={id}>{name(id)}</option>)}</select></label>
            <button type="button" onClick={onOpenJobs}>Open selected run in Jobs</button>
            <p className="teamsSurface__routeModel">{selectedRouteModel ? `Model: ${selectedRouteModel.vendor_model_id}` : 'Choose a model in Chat before sending to agents.'}{onChooseModel && <button type="button" onClick={onChooseModel}>Open Chat</button>}</p>
            {observationControls}
          </div>
        </details>
        <TeamsHistoryMenu hasHistory={Boolean(history)} hasOlder={Boolean(history?.has_older)} hasNewer={Boolean(history?.has_newer)} canMarkRead={Boolean(channelSummary && onTeamsMarkRead && channelSummary.unread_count > 0)} marking={marking} recovering={recovering} onHistory={onTeamsHistory} onMarkRead={() => void markRead()} onRecover={() => void recover()} />
      </header>
      <div className="teamsSurface__streamArea" ref={streamRef} onScroll={handleStreamScroll}><div className="teamsSurface__diagnostics">{(teamsError || activeProjection?.diagnostics.last_error || markError) && <span role="alert">{teamsError || activeProjection?.diagnostics.last_error || markError}</span>}{!activeProjection && <span><StatusIndicator state={stateFor('unavailable')} /> Teams host authority is not observed.</span>}{recoverStatus && <span role="status">{recoverStatus}</span>}</div><TeamsStream messages={messages} run={run} tasks={tasks} selectedAgent={selectedAgent} members={directoryMembers} eventsOnly={eventsOnly} client={client} resultRows={resultRows} deliveries={activeProjection?.deliveries ?? {}} onOpenConversation={onOpenConversation} runTitle={run?.title ?? 'Selected run'} /></div>
      <div className="teamsSurface__composer">
        <div className="teamsSurface__composerFrame"><textarea id="teams-compose" data-context-menu-editable="" data-context-menu-composer="" rows={1} value={body} onChange={(event) => setBody(event.target.value)} maxLength={8192} placeholder={channel === 'team' ? selectedTeam?.state === 'archived' ? 'Archived channel · sending is disabled' : `Message #${selectedTeam?.name ?? 'team'} · ${observedMemberCount} assigned ${observedMemberCount === 1 ? 'agent' : 'agents'}` : channel === 'broadcast' ? 'Message every agent in #main…' : 'Message the selected agent…'} disabled={!onTeamsSend || sending || !canSend} aria-label="Teams message" /><button type="button" onClick={() => void send()} disabled={!onTeamsSend || !body.trim() || !canSend || !selectedRouteModel || sending || bodyOverLimit}>{channel === 'broadcast' ? (sending ? 'Broadcasting…' : 'Broadcast') : (sending ? 'Sending…' : 'Send')}</button></div>
        {(pendingSendCount > 0 || bodyOverLimit || Boolean(sendError)) && <div className="teamsSurface__composerFeedback">{pendingSendCount > 0 && <p role="status">Checking {pendingSendCount} Teams send {pendingSendCount === 1 ? 'outcome' : 'outcomes'} automatically.</p>}{bodyOverLimit && <p role="alert">{bodyBytes(body)} UTF-8 bytes; the limit is {TEAMS_BODY_BYTE_LIMIT}.</p>}{sendError && <p role="alert">{sendError}</p>}</div>}
      </div>
    </div>
    <aside className="teamsSurface__agents" aria-label="Members in this room">
      <div className="teamsSurface__membersHeading">IN THIS ROOM</div>
      <div className="teamsSurface__memberScroll">
        {memberRows.length === 0 && <p className="teamsSurface__empty">{channel === 'team' ? 'No agents are assigned to this team.' : 'No observed member authority.'}</p>}
        <ul>{memberRows.map(({ id, member }) => {
          const memberName = member?.display_name ?? id;
          return <li key={id}>
            <TeamsAvatar name={memberName} identity={id} size="sm" />
            <div>
              <div className="teamsSurface__memberLine"><strong>{memberName}</strong></div>
              <span className="teamsSurface__memberState">{member ? memberLabel(member) : 'Unavailable'}</span>
            </div>
            {member ? <details className="teamsSurface__memberDetails"><summary aria-label={`Observed details for ${memberName}`}><StatusIndicator state={stateFor(memberState(member))} showWord={false} /></summary><div><p>{member.role ?? member.standing_agent_id}</p>{member.status_reason && <p>{member.status_reason}</p>}{!member.target_available && <p className="teamsSurface__muted">Message target unavailable.</p>}<TeamsRuntimeDetails runtime={member.runtime} /></div></details> : <StatusIndicator state={stateFor('unavailable')} showWord={false} />}
          </li>;
        })}</ul>
      </div>
    </aside>
  </div></section>;
}
