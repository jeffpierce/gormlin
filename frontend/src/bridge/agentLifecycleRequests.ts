/** Retiring archives a standing agent's four Palace entries and takes it off the roster; restoring brings it back. */
export const AGENT_RETIRE = 'gormlin.agent.retire.v1';
export const AGENT_RESTORE = 'gormlin.agent.restore.v1';
export const AGENT_RETIRED = 'gormlin.agent.retired.v1';

export interface AgentRetirementReply {
  readonly standing_agent_id: string;
  readonly action: 'retire' | 'restore';
  readonly display_name: string;
  readonly agent_def_entry: number;
  readonly entries: readonly number[];
}

export interface RetiredAgent {
  readonly standing_agent_id: string;
  readonly display_name: string;
  readonly agent_def_entry: number;
}

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;

function retirementReply(value: unknown, schema: string): AgentRetirementReply {
  const row = value as Record<string, unknown> | null;
  if (typeof row !== 'object' || row === null || typeof row.standing_agent_id !== 'string' || !Array.isArray(row.entries)) throw new Error(`Malformed ${schema} reply.`);
  return row as unknown as AgentRetirementReply;
}

export function agentLifecycleRequests(request: Request) {
  const act = async (schema: string, standingAgentId: string) =>
    retirementReply(await request('command', schema, { standing_agent_id: standingAgentId }, [schema], 15_000), schema);
  return {
    agentRetire: (standingAgentId: string) => act(AGENT_RETIRE, standingAgentId),
    agentRestore: (standingAgentId: string) => act(AGENT_RESTORE, standingAgentId),
    agentRetired: async (): Promise<readonly RetiredAgent[]> => {
      const reply = await request('query', AGENT_RETIRED, {}, [AGENT_RETIRED], 15_000) as Record<string, unknown> | null;
      if (typeof reply !== 'object' || reply === null || !Array.isArray(reply.retired_agents)) throw new Error(`Malformed ${AGENT_RETIRED} reply.`);
      return reply.retired_agents as RetiredAgent[];
    },
  };
}
