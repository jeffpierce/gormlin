import { SchemaGoalEfficiencyAcceptance, SchemaGoalEfficiencyAssess, SchemaGoalEfficiencyHistory, SchemaGoalEfficiencyRubric } from './generated/goalEfficiency.gen';
import type {
  GoalEfficiencyAcceptanceCommand, GoalEfficiencyAcceptanceEvent, GoalEfficiencyAssessCommand, GoalEfficiencyAssessment,
  GoalEfficiencyHistoryReply, GoalEfficiencyRubricCommand, GoalEfficiencyRubricVersion,
} from './generated/goalEfficiency.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
type Scope = { conversation_id: string; standing_agent_id: string };

// Replies come from Gormlin's own host and are typed by the generated wire layer
// (go run ./tools/wiregen), so they are not re-validated here.
export function goalEfficiencyRequests(request: Request) {
  return {
    async saveGoalEfficiencyRubric(scope: Scope, command: GoalEfficiencyRubricCommand) {
      return (await request('command', SchemaGoalEfficiencyRubric, { ...scope, command }, [SchemaGoalEfficiencyRubric], 30_000)) as GoalEfficiencyRubricVersion;
    },
    async recordGoalAcceptance(scope: Scope, command: GoalEfficiencyAcceptanceCommand) {
      return (await request('command', SchemaGoalEfficiencyAcceptance, { ...scope, command }, [SchemaGoalEfficiencyAcceptance], 30_000)) as GoalEfficiencyAcceptanceEvent;
    },
    async assessGoalEfficiency(scope: Scope, command: GoalEfficiencyAssessCommand) {
      return (await request('command', SchemaGoalEfficiencyAssess, { ...scope, command }, [SchemaGoalEfficiencyAssess], 30_000)) as GoalEfficiencyAssessment;
    },
    async readGoalEfficiency(scope: { goal_id?: string; standing_agent_id?: string }, options: { limit?: number; cursor?: string } = {}) {
      return (await request('query', SchemaGoalEfficiencyHistory, { schema_version: SchemaGoalEfficiencyHistory, ...scope, ...options }, [SchemaGoalEfficiencyHistory], 30_000)) as GoalEfficiencyHistoryReply;
    },
  };
}
