import { SchemaPolicyParkRule, SchemaPolicyParksRead } from './generated/policyPark.gen';
import type { PolicyParkRuleReply, PolicyParkRuleRequest, PolicyParksReadReply } from './generated/policyPark.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

export interface PolicyParkClient {
  readonly readPolicyParks: (after?: string) => Promise<PolicyParksReadReply['page']>;
  readonly rulePolicyPark: (command: PolicyParkRuleRequest) => Promise<PolicyParkRuleReply['receipt']>;
}

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen), so their shape is not re-validated here.
export function policyParkRequests(request: Request): PolicyParkClient {
  return {
    async readPolicyParks(after) {
      const payload = { schema_version: SchemaPolicyParksRead, ...(after ? { after } : {}), limit: 32 };
      const reply = (await request('query', SchemaPolicyParksRead, payload, [SchemaPolicyParksRead], 30_000)) as PolicyParksReadReply;
      if (reply.schema_version !== SchemaPolicyParksRead) throw new Error('The policy park reply had the wrong schema.');
      return reply.page;
    },
    async rulePolicyPark(command) {
      const reply = (await request('command', SchemaPolicyParkRule, { ...command }, [SchemaPolicyParkRule], 30_000)) as PolicyParkRuleReply;
      if (reply.schema_version !== SchemaPolicyParkRule) throw new Error('The policy park ruling reply had the wrong schema.');
      return reply.receipt;
    },
  };
}
