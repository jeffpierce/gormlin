export type {
  TeamsChannelKind, TeamsDelivery, TeamsDeliveryState, TeamsMember, TeamsMemberStatus,
  TeamsMessage, TeamsProjection, TeamsChannelSummary, TeamsHistory,
  TeamsNamedChannel, TeamsChannelCommand, TeamsChannelList, TeamsChannelMutation,
} from '../bridge/teamsClient';
import type { TeamsChannelKind } from '../bridge/teamsClient';
import type { RouteModelChoice } from '../bridge/routeModelChoiceClient';

export interface TeamsSendInput {
  readonly channel: TeamsChannelKind;
  readonly target_agent_id?: string;
  readonly channel_id?: string;
  readonly body: string;
  readonly route_model: RouteModelChoice;
}
