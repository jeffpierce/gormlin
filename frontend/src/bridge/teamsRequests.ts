import { Schema } from './schemas';
import type {
  TeamsChannelKind, TeamsClient, TeamsDelivery, TeamsMarkReadCommand, TeamsProjection,
  TeamsReadQuery, TeamsRecoverCommand, TeamsRecoverReply, TeamsSendCommand, TeamsSendReply, TeamsHistory, TeamsChannelSummary,
  TeamsChannelList, TeamsChannelListQuery, TeamsChannelCommand, TeamsChannelMutation, TeamsNamedChannel, TeamsMember,
} from './teamsWire';
import type { TeamsActiveWork, TeamsActiveWorkState, TeamsRuntimeObservation, TeamsRuntimeRegistration } from './teamsWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;
type ObjectValue = Record<string, unknown>;
const object = (value: unknown, label: string): ObjectValue => { if (value === null || typeof value !== 'object' || Array.isArray(value)) throw new Error(`Malformed ${label} reply.`); return value as ObjectValue; };
const text = (value: unknown, label: string): string => { if (typeof value !== 'string' || value.length === 0) throw new Error(`Malformed ${label}.`); return value; };
const integer = (value: unknown, label: string): number => { if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < 0) throw new Error(`Malformed ${label}.`); return value; };
const channel = (value: unknown): TeamsChannelKind => value === 'broadcast' || value === 'agent' || value === 'team' ? value : (() => { throw new Error('Malformed Teams channel.'); })();
const state = (value: unknown): TeamsDelivery['state'] => value === 'pending' || value === 'accepted' || value === 'completed' || value === 'failed' || value === 'uncertain' ? value : (() => { throw new Error('Malformed Teams delivery state.'); })();
const executionOutcome = (value: unknown): TeamsDelivery['execution_outcome'] => value === 'completed' || value === 'failed' || value === 'cancelled' || value === 'held' || value === 'uncertain' ? value : (() => { throw new Error('Malformed Teams execution outcome.'); })();
const date = (value: unknown, label: string): string => { const result = text(value, label); if (Number.isNaN(Date.parse(result))) throw new Error(`Malformed ${label}.`); return result; };
const optionalText = (value: unknown): string | undefined => value == null ? undefined : text(value, 'Teams optional text');
const revision = (value: unknown, label: string): string | number => typeof value === 'string' && value.length > 0 ? value : integer(value, label);
const optionalDate = (value: unknown, label: string): string | undefined => value == null ? undefined : date(value, label);
const list = (value: unknown, label: string, max?: number): readonly unknown[] => { if (!Array.isArray(value) || (max !== undefined && value.length > max)) throw new Error(`Malformed ${label}.`); return value; };
const reply = (value: unknown): TeamsDelivery['reply'] | undefined => {
  if (value == null) return undefined;
  const row = object(value, 'Teams delivery reply');
  const blocks = list(object(row.response, 'Teams reply response').blocks, 'Teams reply blocks', 256).map((item) => { const block = object(item, 'Teams reply block'); return { type: text(block.type, 'Teams reply block type'), ...(block.text == null ? {} : { text: text(block.text, 'Teams reply block text') }) }; });
  return { operation_id: text(row.operation_id, 'Teams reply operation id'), receipt_id: text(row.receipt_id, 'Teams reply receipt id'), conversation_id: text(row.conversation_id, 'Teams reply conversation id'), conversation_head_id: text(row.conversation_head_id, 'Teams reply conversation head'), conversation_generation: integer(row.conversation_generation, 'Teams reply conversation generation'), observed_at: date(row.observed_at, 'Teams reply observed_at'), response: { blocks } };
};
const delivery = (item: unknown): TeamsDelivery => { const row = object(item, 'Teams delivery'); return { ...(row.execution_outcome == null ? {} : { execution_outcome: executionOutcome(row.execution_outcome) }), delivery_id: text(row.delivery_id, 'Teams delivery id'), message_id: text(row.message_id, 'Teams delivery message id'), target_agent_id: text(row.target_agent_id, 'Teams delivery target'), ...(row.work_origin_id == null ? {} : { work_origin_id: text(row.work_origin_id, 'Teams delivery work origin') }), state: state(row.state), ...(row.operation_id == null ? {} : { operation_id: text(row.operation_id, 'Teams operation id') }), ...(row.receipt_id == null ? {} : { receipt_id: text(row.receipt_id, 'Teams receipt id') }), ...(row.error == null ? {} : { error: text(row.error, 'Teams delivery error') }), created_at: date(row.created_at, 'Teams delivery created_at'), ...(row.settled_at == null ? {} : { settled_at: date(row.settled_at, 'Teams delivery settled_at') }), ...(row.reply == null ? {} : { reply: reply(row.reply) }) }; };
const runtimeRegistration = (value: unknown): TeamsRuntimeRegistration => {
  const row = object(value, 'Teams runtime registration'); const endpoint = object(row.endpoint, 'Teams runtime endpoint');
  return { registration_id: text(row.registration_id, 'Teams registration id'), principal_id: text(row.principal_id, 'Teams registration principal'), standing_agent_id: text(row.standing_agent_id, 'Teams registration agent'), route_id: text(row.route_id, 'Teams registration route'), route_revision: integer(row.route_revision, 'Teams registration route revision'), conversation_id: text(row.conversation_id, 'Teams registration conversation'), head_id: text(row.head_id, 'Teams registration head'), generation: integer(row.generation, 'Teams registration generation'), endpoint: { endpoint_id: text(endpoint.endpoint_id, 'Teams runtime endpoint id'), endpoint_generation: integer(endpoint.endpoint_generation, 'Teams runtime endpoint generation'), principal_id: text(endpoint.principal_id, 'Teams runtime endpoint principal'), host_id: text(endpoint.host_id, 'Teams runtime endpoint host') }, lease_revision: integer(row.lease_revision, 'Teams lease revision'), state: text(row.state, 'Teams runtime registration state'), expires_at: date(row.expires_at, 'Teams lease expiry'), renewed_at: date(row.renewed_at, 'Teams lease renewal'), ...(row.withdrawn_at == null ? {} : { withdrawn_at: optionalDate(row.withdrawn_at, 'Teams withdrawal time') }), observed_at: date(row.observed_at, 'Teams registration observation') };
};
const runtimeActivity = (value: unknown): NonNullable<TeamsRuntimeObservation['activity']> => {
  const row = object(value, 'Teams runtime activity');
  const operations = list(row.operations, 'Teams active operations', 100).map((item): TeamsActiveWork => { const op = object(item, 'Teams active operation'); const state = op.state; if (state !== 'queued' && state !== 'running' && state !== 'operator_wait' && state !== 'cancelling') throw new Error('Malformed Teams active operation state.'); return { operation_id: text(op.operation_id, 'Teams active operation id'), ...(op.attempt_id == null ? {} : { attempt_id: text(op.attempt_id, 'Teams active attempt id') }), config_revision: revision(op.config_revision, 'Teams active config revision'), standing_agent_id: text(op.standing_agent_id, 'Teams active agent'), conversation_id: text(op.conversation_id, 'Teams active conversation'), state: state as TeamsActiveWorkState, accepted_at: date(op.accepted_at, 'Teams active accepted_at') }; });
  const scope = text(row.scope, 'Teams activity scope'); const allConversations = row.all_conversations === true;
  const conversationID = allConversations && row.conversation_id === '' ? '' : text(row.conversation_id, 'Teams activity conversation');
  if (allConversations !== (scope === 'all_conversations') || (!allConversations && scope !== 'conversation') || (allConversations ? conversationID !== '' : conversationID === '')) throw new Error('Malformed Teams activity scope.');
  return { standing_agent_id: text(row.standing_agent_id, 'Teams activity agent'), conversation_id: conversationID, scope, all_conversations: allConversations, operations, observed_at: date(row.observed_at, 'Teams activity observed_at'), available: row.available === true, closing: row.closing === true, truncated: row.truncated === true };
};
const runtime = (value: unknown): TeamsRuntimeObservation => { const row = object(value, 'Teams runtime observation'); return { scope: text(row.scope, 'Teams runtime scope'), observed_at: date(row.observed_at, 'Teams runtime observed_at'), ...(row.registration == null ? {} : { registration: runtimeRegistration(row.registration) }), ...(row.activity == null ? {} : { activity: runtimeActivity(row.activity) }) }; };
const diagnostics = (value: unknown): TeamsProjection['diagnostics'] => { const row = object(value, 'Teams diagnostics'); return { observed_at: date(row.observed_at, 'Teams diagnostics observed_at'), messages_admitted: integer(row.messages_admitted, 'Teams messages admitted'), pending_deliveries: integer(row.pending_deliveries, 'Teams pending deliveries'), uncertain_deliveries: integer(row.uncertain_deliveries, 'Teams uncertain deliveries'), ...(row.last_error == null ? {} : { last_error: text(row.last_error, 'Teams diagnostics error') }) }; };
const member = (value: unknown): TeamsMember => { const item = object(value, 'Teams member'); return { standing_agent_id: text(item.standing_agent_id, 'Teams member id'), display_name: text(item.display_name, 'Teams member name'), definition_revision: integer(item.definition_revision, 'Teams definition revision'), enabled: item.enabled === true, ...(item.role == null ? {} : { role: text(item.role, 'Teams member role') }), ...(item.status == null ? {} : { status: item.status as never }), ...(item.status_reason == null ? {} : { status_reason: text(item.status_reason, 'Teams status reason') }), target_available: item.target_available === true, ...(item.unavailable == null ? {} : { unavailable: text(item.unavailable, 'Teams unavailable') }), observed_at: date(item.observed_at, 'Teams observed_at'), ...(item.runtime == null ? {} : { runtime: runtime(item.runtime) }) }; };

const namedChannel = (value: unknown): TeamsNamedChannel => {
  const row = object(value, 'Teams named channel');
  if (row.state !== 'active' && row.state !== 'archived') throw new Error('Malformed Teams named channel state.');
  const members = list(row.member_agent_ids, 'Teams channel members', 256).map((id) => text(id, 'Teams channel member id'));
  if (new Set(members).size !== members.length) throw new Error('Malformed duplicate Teams channel member.');
  return { channel_id: text(row.channel_id, 'Teams channel id'), sequence: integer(row.sequence, 'Teams channel sequence'), name: text(row.name, 'Teams channel name'), state: row.state, revision: integer(row.revision, 'Teams channel revision'), member_agent_ids: members, created_at: date(row.created_at, 'Teams channel created_at'), updated_at: date(row.updated_at, 'Teams channel updated_at') };
};

function projection(value: unknown, active?: TeamsProjection['active_channel']): TeamsProjection {
  const root = object(value, 'Teams projection'), directory = object(root.directory, 'Teams directory');
  const members = list(directory.members, 'Teams members', 256).map(member);
  const messages = list(root.messages, 'Teams messages', 100).map((item) => { const row = object(item, 'Teams message'); return { sequence: integer(row.sequence, 'Teams message sequence'), message_id: text(row.message_id, 'Teams message id'), command_id: text(row.command_id, 'Teams command id'), sender_id: text(row.sender_id, 'Teams sender id'), channel: channel(row.channel), ...(row.target_agent_id == null ? {} : { target_agent_id: text(row.target_agent_id, 'Teams target agent') }), ...(row.channel_id == null ? {} : { channel_id: text(row.channel_id, 'Teams message channel id') }), body: text(row.body, 'Teams message body'), created_at: date(row.created_at, 'Teams created_at'), state: state(row.state) }; });
  const deliveryMap: Record<string, readonly TeamsDelivery[]> = {};
  const deliveries = object(root.deliveries, 'Teams deliveries');
  for (const [messageID, value] of Object.entries(deliveries)) deliveryMap[messageID] = list(value, 'Teams delivery rows', 256).map(delivery);
  const historyRow = object(root.history, 'Teams history');
  const history: TeamsHistory = { oldest_sequence: integer(historyRow.oldest_sequence, 'Teams history oldest'), newest_sequence: integer(historyRow.newest_sequence, 'Teams history newest'), has_older: historyRow.has_older === true, has_newer: historyRow.has_newer === true };
  if (history.newest_sequence !== 0 && history.oldest_sequence > history.newest_sequence) throw new Error('Malformed Teams history bounds.');
  const channels = list(root.channels, 'Teams channels').map((item): TeamsChannelSummary => { const row = object(item, 'Teams channel summary'); const kind = channel(row.channel); const target = row.target_agent_id == null ? undefined : text(row.target_agent_id, 'Teams channel target'); const channelID = row.channel_id == null ? undefined : text(row.channel_id, 'Teams channel id'); if ((kind === 'broadcast' && (target !== undefined || channelID !== undefined)) || (kind === 'agent' && (target === undefined || channelID !== undefined)) || (kind === 'team' && (target !== undefined || channelID === undefined))) throw new Error('Malformed Teams channel summary destination.'); return { channel: kind, ...(target === undefined ? {} : { target_agent_id: target }), ...(channelID === undefined ? {} : { channel_id: channelID }), unread_count: integer(row.unread_count, 'Teams unread count'), read_activity_sequence: integer(row.read_activity_sequence, 'Teams read activity'), latest_activity_sequence: integer(row.latest_activity_sequence, 'Teams latest activity') }; });
  const activeTeam = root.active_team_channel == null ? undefined : namedChannel(root.active_team_channel);
  const channelMembers = root.channel_members == null ? undefined : list(root.channel_members, 'Teams channel members', 256).map(member);
  const activeChannel = active === undefined ? undefined : { ...active };
  if (activeChannel?.kind === 'broadcast' && (activeChannel.target_agent_id !== undefined || activeChannel.channel_id !== undefined)
    || activeChannel?.kind === 'agent' && (!activeChannel.target_agent_id || activeChannel.channel_id !== undefined)
    || activeChannel?.kind === 'team' && (!activeChannel.channel_id || activeChannel.target_agent_id !== undefined)) throw new Error('Malformed active Teams destination.');
  return { schema_version: text(root.schema_version, 'Teams schema_version'), directory: { revision: integer(directory.revision, 'Teams directory revision'), members }, messages, deliveries: deliveryMap, history, channels, read_sequence: integer(root.read_sequence, 'Teams read sequence'), diagnostics: diagnostics(root.diagnostics), active_channel: activeChannel, ...(activeTeam ? { active_team_channel: activeTeam } : {}), ...(channelMembers ? { channel_members: channelMembers } : {}) };
}

const limit = (value: number | undefined): number => { const result = value ?? 100; if (!Number.isSafeInteger(result) || result < 1 || result > 100) throw new Error('Teams read limit must be between 1 and 100.'); return result; };
const destination = (query: { readonly channel: TeamsChannelKind; readonly target_agent_id?: string; readonly channel_id?: string }) => {
  const kind = channel(query.channel); const target = query.target_agent_id === undefined ? undefined : text(query.target_agent_id, 'Teams target agent'); const channelID = query.channel_id === undefined ? undefined : text(query.channel_id, 'Teams channel id');
  if ((kind === 'broadcast' && (target !== undefined || channelID !== undefined)) || (kind === 'agent' && (target === undefined || channelID !== undefined)) || (kind === 'team' && (target !== undefined || channelID === undefined))) throw new Error('Teams channel target does not match its destination.');
  return { kind, ...(target === undefined ? {} : { target_agent_id: target }), ...(channelID === undefined ? {} : { channel_id: channelID }) };
};

export function teamsRequests(request: Request): TeamsClient {
  return {
    async teamsRead(query: TeamsReadQuery): Promise<TeamsProjection> {
      const active = destination(query); const before = query.before_sequence; const after = query.after_sequence;
      if (before !== undefined && (!Number.isSafeInteger(before) || before < 0) || after !== undefined && (!Number.isSafeInteger(after) || after < 0) || (before ?? 0) > 0 && (after ?? 0) > 0) throw new Error('Teams history cursors are invalid or simultaneous.');
      const payload: ObjectValue = { channel: active.kind, ...(active.target_agent_id === undefined ? {} : { target_agent_id: active.target_agent_id }), ...(active.channel_id === undefined ? {} : { channel_id: active.channel_id }), ...(before === undefined ? {} : { before_sequence: before }), ...(after === undefined ? {} : { after_sequence: after }), limit: limit(query.limit) };
      return projection(await request('query', Schema.TeamsRead, payload, [Schema.TeamsRead], 30_000), active);
    },
    async teamsSend(command: TeamsSendCommand): Promise<TeamsSendReply> {
      if (!text(command.command_id, 'Teams command_id') || !text(command.body, 'Teams body')) throw new Error('Teams send requires command_id and body.');
      const active = destination(command);
      const value = object(await request('command', Schema.TeamsSend, { command_id: command.command_id, channel: active.kind, ...(active.target_agent_id === undefined ? {} : { target_agent_id: active.target_agent_id }), ...(active.channel_id === undefined ? {} : { channel_id: active.channel_id }), body: command.body, route_model: command.route_model }, [Schema.TeamsSend], 30_000), 'Teams send reply');
      return { projection: projection(value.projection, active), replayed: value.replayed === true };
    },
    async teamsMarkRead(command: TeamsMarkReadCommand) {
      const active = destination(command); const payload = { channel: active.kind, ...(active.target_agent_id === undefined ? {} : { target_agent_id: active.target_agent_id }), ...(active.channel_id === undefined ? {} : { channel_id: active.channel_id }), sequence: integer(command.sequence, 'Teams read sequence'), ...(command.activity_sequence === undefined ? {} : { activity_sequence: integer(command.activity_sequence, 'Teams activity sequence') }) };
      const value = object(await request('command', Schema.TeamsMarkRead, payload, [Schema.TeamsMarkRead], 15_000), 'Teams mark-read reply');
      if (value.applied !== true) throw new Error('The host did not acknowledge the Teams read cursor.');
      return { applied: true, sequence: integer(value.sequence, 'Teams acknowledged sequence'), activity_sequence: integer(value.activity_sequence, 'Teams acknowledged activity sequence') };
    },
    async teamsRecover(command = {}): Promise<TeamsRecoverReply> {
      const value = object(await request('command', Schema.TeamsRecover, { limit: limit(command.limit) }, [Schema.TeamsRecover], 30_000), 'Teams recovery reply');
      return { settled: integer(value.settled, 'Teams recovery settled count'), diagnostics: diagnostics(value.diagnostics) };
    },
    async teamsChannelsList(query = {}): Promise<TeamsChannelList> {
      const after = query.after_sequence; if (after !== undefined && (!Number.isSafeInteger(after) || after < 0)) throw new Error('Teams channel cursor is invalid.');
      const payload = { ...(after === undefined ? {} : { after_sequence: after }), limit: query.limit ?? 100, ...(query.include_archived ? { include_archived: true } : {}) };
      if (!Number.isSafeInteger(payload.limit) || payload.limit < 1 || payload.limit > 100) throw new Error('Teams channel list limit must be between 1 and 100.');
      const value = object(await request('query', Schema.TeamsChannelsList, payload, [Schema.TeamsChannelsList], 30_000), 'Teams channel list');
      if (typeof value.has_more !== 'boolean') throw new Error('Malformed Teams channel page flag.');
      const hasMore = value.has_more; const next = value.next_after_sequence == null ? undefined : integer(value.next_after_sequence, 'Teams next channel sequence');
      const channels = list(value.channels, 'Teams named channels', payload.limit).map(namedChannel);
      if (hasMore !== (next !== undefined) || hasMore && (!channels.length || next !== channels[channels.length - 1].sequence) || next !== undefined && after !== undefined && next <= after) throw new Error('Malformed Teams channel page bounds.');
      return { revision: integer(value.revision, 'Teams channel catalog revision'), channels, has_more: hasMore, ...(next === undefined ? {} : { next_after_sequence: next }) };
    },
    async teamsChannelsManage(command: TeamsChannelCommand): Promise<TeamsChannelMutation> {
      const action = command.action;
      if (!['create', 'rename', 'archive', 'assign', 'remove'].includes(action)) throw new Error('Malformed Teams channel action.');
      const payload: ObjectValue = { command_id: text(command.command_id, 'Teams management command id'), action };
      if (action === 'create') {
        if (command.channel_id !== undefined || command.expected_revision !== undefined || command.standing_agent_id !== undefined || command.name === undefined) throw new Error('Malformed Teams create command.');
        payload.name = text(command.name, 'Teams channel name');
      } else {
        payload.channel_id = text(command.channel_id, 'Teams channel id'); payload.expected_revision = integer(command.expected_revision, 'Teams channel expected revision');
        if (action === 'rename') { if (command.name === undefined || command.standing_agent_id !== undefined) throw new Error('Malformed Teams rename command.'); payload.name = text(command.name, 'Teams channel name'); }
        else if (action === 'assign' || action === 'remove') { if (command.name !== undefined) throw new Error('Malformed Teams membership command.'); payload.standing_agent_id = text(command.standing_agent_id, 'Teams member id'); }
        else if (command.name !== undefined || command.standing_agent_id !== undefined) throw new Error('Malformed Teams archive command.');
      }
      const value = object(await request('command', Schema.TeamsChannelsManage, payload, [Schema.TeamsChannelsManage], 30_000), 'Teams channel mutation');
      const disposition = value.disposition;
      if (!['created', 'renamed', 'archived', 'assigned', 'removed', 'unchanged'].includes(String(disposition))) throw new Error('Malformed Teams channel mutation disposition.');
      const commandId = text(value.command_id, 'Teams mutation command id');
      if (commandId !== command.command_id || typeof value.replayed !== 'boolean') throw new Error('Teams mutation result does not match its command.');
      return { command_id: commandId, channel: namedChannel(value.channel), disposition: disposition as TeamsChannelMutation['disposition'], replayed: value.replayed };
    },
  };
}
