import {
  SchemaTeamsChannelsList, SchemaTeamsChannelsManage, SchemaTeamsMarkRead, SchemaTeamsRead, SchemaTeamsRecover, SchemaTeamsSend,
} from './generated/teams.gen';
import type {
  AgentRuntimeObservation, TeamsActivitySummary, TeamsChannelCommand, TeamsChannelKind, TeamsChannelList, TeamsChannelListQuery,
  TeamsChannelMutation, TeamsHistoryPage, TeamsMarkReadCommand, TeamsMarkReadReply, TeamsProjection as TeamsProjectionWire,
  TeamsReadQuery as TeamsReadQueryWire, TeamsRecoverReply, TeamsSendCommand, TeamsSendReply as TeamsSendReplyWire,
} from './generated/teams.gen';

export type {
  TeamsChannelAction, TeamsChannelCommand, TeamsChannelDisposition, TeamsChannelKind, TeamsChannelList, TeamsChannelListQuery,
  TeamsChannelMutation, TeamsDelivery, TeamsDeliveryReply, TeamsDeliveryState, TeamsMarkReadCommand, TeamsMarkReadReply, TeamsMember,
  TeamsMemberStatus, TeamsMessage, TeamsNamedChannel, TeamsRecoverReply, TeamsSendCommand,
} from './generated/teams.gen';
export type TeamsChannelSummary = TeamsActivitySummary;
export type TeamsHistory = TeamsHistoryPage;
export type TeamsRuntimeObservation = AgentRuntimeObservation;

/** Which destination a projection was read for; the page annotates it, the host does not send it. */
export interface TeamsActiveChannel { readonly kind: TeamsChannelKind; readonly target_agent_id?: string; readonly channel_id?: string }
export type TeamsProjection = TeamsProjectionWire & { readonly active_channel?: TeamsActiveChannel };
export interface TeamsSendReply { readonly projection: TeamsProjection }

/** A history read; the host defaults an absent cursor to 0 and the limit to 100. */
export type TeamsReadQuery = Omit<TeamsReadQueryWire, 'after_sequence' | 'limit'> & { readonly after_sequence?: number; readonly limit?: number };
export interface TeamsRecoverCommand { readonly limit?: number }

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;

export interface TeamsClient {
  readonly teamsRead: (query: TeamsReadQuery) => Promise<TeamsProjection>;
  readonly teamsSend: (command: TeamsSendCommand) => Promise<TeamsSendReply>;
  readonly teamsMarkRead: (command: TeamsMarkReadCommand) => Promise<TeamsMarkReadReply>;
  readonly teamsRecover: (command?: TeamsRecoverCommand) => Promise<TeamsRecoverReply>;
  readonly teamsChannelsList: (query?: TeamsChannelListQuery) => Promise<TeamsChannelList>;
  readonly teamsChannelsManage: (command: TeamsChannelCommand) => Promise<TeamsChannelMutation>;
}

const destination = (target: { readonly channel: TeamsChannelKind; readonly target_agent_id?: string; readonly channel_id?: string }): TeamsActiveChannel =>
  ({ kind: target.channel, ...(target.target_agent_id ? { target_agent_id: target.target_agent_id } : {}), ...(target.channel_id ? { channel_id: target.channel_id } : {}) });

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen), so they are not re-validated here. The host
// validates every request (cursors, limits, destinations, channel commands).
export function teamsRequests(request: Request): TeamsClient {
  return {
    async teamsRead(query) {
      const projection = (await request('query', SchemaTeamsRead, { ...query, limit: query.limit ?? 100 }, [SchemaTeamsRead], 30_000)) as TeamsProjectionWire;
      return { ...projection, active_channel: destination(query) };
    },
    async teamsSend(command) {
      const reply = (await request('command', SchemaTeamsSend, { ...command }, [SchemaTeamsSend], 30_000)) as TeamsSendReplyWire;
      return { projection: { ...reply.projection, active_channel: destination(command) } };
    },
    async teamsMarkRead(command) {
      const reply = (await request('command', SchemaTeamsMarkRead, { ...command }, [SchemaTeamsMarkRead], 15_000)) as TeamsMarkReadReply;
      if (!reply.applied) throw new Error('The host did not acknowledge the Teams read cursor.');
      return reply;
    },
    async teamsRecover(command = {}) {
      return (await request('command', SchemaTeamsRecover, { limit: command.limit ?? 100 }, [SchemaTeamsRecover], 30_000)) as TeamsRecoverReply;
    },
    async teamsChannelsList(query = {}) {
      return (await request('query', SchemaTeamsChannelsList, { ...query, limit: query.limit ?? 100 }, [SchemaTeamsChannelsList], 30_000)) as TeamsChannelList;
    },
    async teamsChannelsManage(command) {
      return (await request('command', SchemaTeamsChannelsManage, { ...command }, [SchemaTeamsChannelsManage], 30_000)) as TeamsChannelMutation;
    },
  };
}
