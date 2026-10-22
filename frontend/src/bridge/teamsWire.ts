import type { Schema } from './schemaNames';
import type { RouteModelChoice } from './routeModelChoiceWire';

export type TeamsChannelKind = 'broadcast' | 'agent' | 'team';
export type TeamsDeliveryState = 'pending' | 'accepted' | 'completed' | 'failed' | 'uncertain';
export type TeamsMemberStatus = 'available' | 'working' | 'held' | 'needs_attention' | 'unknown';
export type TeamsActiveWorkState = 'queued' | 'running' | 'operator_wait' | 'cancelling';

export interface TeamsRuntimeRegistration {
  readonly registration_id: string; readonly principal_id: string; readonly standing_agent_id: string;
  readonly route_id: string; readonly route_revision: number; readonly conversation_id: string;
  readonly head_id: string; readonly generation: number;
  readonly endpoint: { readonly endpoint_id: string; readonly endpoint_generation: number; readonly principal_id: string; readonly host_id: string };
  readonly lease_revision: number; readonly state: string; readonly expires_at: string; readonly renewed_at: string;
  readonly withdrawn_at?: string; readonly observed_at: string;
}

export interface TeamsActiveWork {
  readonly operation_id: string; readonly attempt_id?: string; readonly config_revision: string | number;
  readonly standing_agent_id: string; readonly conversation_id: string; readonly state: TeamsActiveWorkState; readonly accepted_at: string;
}

export interface TeamsRuntimeObservation {
  readonly scope: string; readonly observed_at: string;
  readonly registration?: TeamsRuntimeRegistration;
  readonly activity?: {
    readonly standing_agent_id: string; readonly conversation_id: string; readonly scope: string; readonly all_conversations: boolean;
    readonly operations: readonly TeamsActiveWork[]; readonly observed_at: string; readonly available: boolean; readonly closing: boolean; readonly truncated: boolean;
  };
}

export interface TeamsMember {
  readonly standing_agent_id: string;
  readonly display_name: string;
  readonly definition_revision: number;
  readonly enabled: boolean;
  readonly role?: string;
  readonly status?: TeamsMemberStatus;
  readonly status_reason?: string;
  readonly target_available: boolean;
  readonly unavailable?: string;
  readonly observed_at: string;
  readonly runtime?: TeamsRuntimeObservation;
}

export interface TeamsMessage {
  readonly sequence: number;
  readonly message_id: string;
  readonly command_id: string;
  readonly sender_id: string;
  readonly channel: TeamsChannelKind;
  readonly target_agent_id?: string;
  readonly channel_id?: string;
  readonly body: string;
  readonly created_at: string;
  readonly state: TeamsDeliveryState;
}

export interface TeamsHistory {
  readonly oldest_sequence: number; readonly newest_sequence: number;
  readonly has_older: boolean; readonly has_newer: boolean;
}
export interface TeamsChannelSummary {
  readonly channel: TeamsChannelKind; readonly target_agent_id?: string; readonly channel_id?: string;
  readonly unread_count: number; readonly read_activity_sequence: number; readonly latest_activity_sequence: number;
}

export interface TeamsDelivery {
  readonly execution_outcome?: 'completed' | 'failed' | 'cancelled' | 'held' | 'uncertain';
  readonly delivery_id: string;
  readonly message_id: string;
  readonly target_agent_id: string;
  readonly work_origin_id?: string;
  readonly state: TeamsDeliveryState;
  readonly operation_id?: string;
  readonly receipt_id?: string;
  readonly error?: string;
  readonly created_at: string;
  readonly settled_at?: string;
  readonly reply?: TeamsDeliveryReply;
}

export interface TeamsDeliveryReply {
  readonly operation_id: string;
  readonly receipt_id: string;
  readonly conversation_id: string;
  readonly conversation_head_id: string;
  readonly conversation_generation: number;
  readonly observed_at: string;
  readonly response?: { readonly blocks: readonly { readonly type: string; readonly text?: string }[] };
}

export interface TeamsProjection {
  readonly schema_version: string;
  readonly directory: { readonly revision: number; readonly members: readonly TeamsMember[] };
  readonly messages: readonly TeamsMessage[];
  readonly deliveries: Readonly<Record<string, readonly TeamsDelivery[]>>;
  readonly history: TeamsHistory;
  readonly channels: readonly TeamsChannelSummary[];
  readonly read_sequence: number;
  readonly diagnostics: { readonly observed_at: string; readonly messages_admitted: number; readonly pending_deliveries: number; readonly uncertain_deliveries: number; readonly last_error?: string };
  readonly active_channel?: { readonly kind: TeamsChannelKind; readonly target_agent_id?: string; readonly channel_id?: string };
  readonly active_team_channel?: TeamsNamedChannel;
  readonly channel_members?: readonly TeamsMember[];
}

export interface TeamsNamedChannel {
  readonly channel_id: string; readonly sequence: number; readonly name: string; readonly state: 'active' | 'archived';
  readonly revision: number; readonly member_agent_ids: readonly string[]; readonly created_at: string; readonly updated_at: string;
}
export interface TeamsChannelListQuery { readonly after_sequence?: number; readonly limit?: number; readonly include_archived?: boolean }
export interface TeamsChannelList { readonly revision: number; readonly channels: readonly TeamsNamedChannel[]; readonly has_more: boolean; readonly next_after_sequence?: number }
export type TeamsChannelAction = 'create' | 'rename' | 'archive' | 'assign' | 'remove';
export interface TeamsChannelCommand {
  readonly command_id: string; readonly action: TeamsChannelAction; readonly channel_id?: string;
  readonly expected_revision?: number; readonly name?: string; readonly standing_agent_id?: string;
}
export interface TeamsChannelMutation {
  readonly command_id: string; readonly channel: TeamsNamedChannel;
  readonly disposition: 'created' | 'renamed' | 'archived' | 'assigned' | 'removed' | 'unchanged'; readonly replayed: boolean;
}
export interface TeamsReadQuery { readonly channel: TeamsChannelKind; readonly target_agent_id?: string; readonly channel_id?: string; readonly before_sequence?: number; readonly after_sequence?: number; readonly limit?: number }
export interface TeamsSendCommand { readonly command_id: string; readonly channel: TeamsChannelKind; readonly target_agent_id?: string; readonly channel_id?: string; readonly body: string; readonly route_model: RouteModelChoice }
export interface TeamsMarkReadCommand { readonly channel: TeamsChannelKind; readonly target_agent_id?: string; readonly channel_id?: string; readonly sequence: number; readonly activity_sequence?: number }
export interface TeamsRecoverCommand { readonly limit?: number }
export interface TeamsSendReply { readonly projection: TeamsProjection; readonly replayed: boolean }
export interface TeamsRecoverReply { readonly settled: number; readonly diagnostics: TeamsProjection['diagnostics'] }

export interface TeamsClient {
  readonly teamsRead: (query: TeamsReadQuery) => Promise<TeamsProjection>;
  readonly teamsSend: (command: TeamsSendCommand) => Promise<TeamsSendReply>;
  readonly teamsMarkRead: (command: TeamsMarkReadCommand) => Promise<{ readonly applied: boolean; readonly sequence: number; readonly activity_sequence: number }>;
  readonly teamsRecover: (command?: TeamsRecoverCommand) => Promise<TeamsRecoverReply>;
  readonly teamsChannelsList: (query?: TeamsChannelListQuery) => Promise<TeamsChannelList>;
  readonly teamsChannelsManage: (command: TeamsChannelCommand) => Promise<TeamsChannelMutation>;
}

export type TeamsSchema = typeof Schema.TeamsRead | typeof Schema.TeamsSend | typeof Schema.TeamsMarkRead | typeof Schema.TeamsRecover | typeof Schema.TeamsChannelsList | typeof Schema.TeamsChannelsManage;
