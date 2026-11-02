import { SchemaAgentRestore, SchemaAgentRetire, SchemaAgentRetired } from './generated/agentLifecycle.gen';
import type { AgentLifecycleRequest, RetiredAgentsReply, RetiredStandingAgent, StandingAgentRetirement } from './generated/agentLifecycle.gen';
import type { ClientRequest } from './clientRequests';

export type { RetiredStandingAgent as RetiredAgent, StandingAgentRetirement as AgentRetirementReply } from './generated/agentLifecycle.gen';

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen), so they are not re-validated here.
// Retiring archives a standing agent's four Palace entries and takes it off the roster; restoring brings it back.
export function agentLifecycleRequests(request: ClientRequest) {
  const act = async (schema: string, standingAgentId: string): Promise<StandingAgentRetirement> => {
    const body: AgentLifecycleRequest = { standing_agent_id: standingAgentId };
    return (await request('command', schema, { ...body }, [schema], 15_000)) as StandingAgentRetirement;
  };
  return {
    agentRetire: (standingAgentId: string) => act(SchemaAgentRetire, standingAgentId),
    agentRestore: (standingAgentId: string) => act(SchemaAgentRestore, standingAgentId),
    agentRetired: async (): Promise<readonly RetiredStandingAgent[]> =>
      ((await request('query', SchemaAgentRetired, {}, [SchemaAgentRetired], 15_000)) as RetiredAgentsReply).retired_agents,
  };
}
