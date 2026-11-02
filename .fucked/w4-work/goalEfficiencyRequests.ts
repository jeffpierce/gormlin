import { Schema } from './schemaNames';
import type { GoalEfficiencyAcceptanceEvent, GoalEfficiencyAssessment, GoalEfficiencyHistoryReply, GoalEfficiencyRubricVersion } from './generated/goalEfficiency.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
type Obj = Record<string, unknown>;

function object(value: unknown, label: string): Obj {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed ${label}.`);
  return value as Obj;
}
function text(value: unknown, label: string): string {
  if (typeof value !== 'string') throw new Error(`Malformed ${label}.`);
  return value;
}
function integer(value: unknown, label: string): number {
  if (!Number.isSafeInteger(value) || (value as number) < 0) throw new Error(`Malformed ${label}.`);
  return value as number;
}
function array(value: unknown, label: string): unknown[] {
  if (!Array.isArray(value)) throw new Error(`Malformed ${label}.`);
  return value;
}
function refs(value: unknown, label: string): readonly string[] { return array(value, label).map((item) => text(item, label)); }

function rubric(value: unknown): GoalEfficiencyRubricVersion {
  const row = object(value, 'efficiency rubric');
  const token = row.token_baseline === undefined ? undefined : object(row.token_baseline, 'token baseline');
  const money = row.money_baseline === undefined ? undefined : object(row.money_baseline, 'money baseline');
  return {
    rubric_id: text(row.rubric_id, 'rubric id'), version: integer(row.version, 'rubric version'),
    ...(row.previous_version === undefined ? {} : { previous_version: integer(row.previous_version, 'previous rubric version') }),
    name: text(row.name, 'rubric name'), comparable_scope_key: text(row.comparable_scope_key, 'comparable scope'),
    complexity_label: text(row.complexity_label, 'complexity label'),
    ...(token ? { token_baseline: { metric: text(token.metric, 'token metric'), value: text(token.value, 'token baseline value'), evidence_refs: refs(token.evidence_refs, 'token baseline evidence') } } : {}),
    ...(money ? { money_baseline: { kind: text(money.kind, 'money kind'), currency: text(money.currency, 'currency'), value: text(money.value, 'money baseline value'), evidence_refs: refs(money.evidence_refs, 'money baseline evidence') } } : {}),
    principal_id: text(row.principal_id, 'principal'), actor: text(row.actor, 'actor'), created_at: text(row.created_at, 'created at'),
  };
}

function acceptance(value: unknown): GoalEfficiencyAcceptanceEvent {
  const row = object(value, 'efficiency acceptance');
  const action = text(row.action, 'acceptance action');
  if (!['accept', 'revoke', 'rework'].includes(action)) throw new Error('Malformed acceptance action.');
  return {
    acceptance_id: text(row.acceptance_id, 'acceptance id'), command_id: text(row.command_id, 'command id'), action: action as GoalEfficiencyAcceptanceEvent['action'],
    goal_id: text(row.goal_id, 'goal id'), goal_revision: integer(row.goal_revision, 'goal revision'), spec_digest: text(row.spec_digest, 'spec digest'),
    ...(row.completion_receipt_id === undefined ? {} : { completion_receipt_id: text(row.completion_receipt_id, 'completion receipt') }),
    ...(row.comparable_scope_key === undefined ? {} : { comparable_scope_key: text(row.comparable_scope_key, 'comparable scope') }),
    ...(row.complexity_label === undefined ? {} : { complexity_label: text(row.complexity_label, 'complexity label') }),
    ...(row.summary === undefined ? {} : { summary: text(row.summary, 'summary') }), evidence_refs: refs(row.evidence_refs, 'acceptance evidence'),
    ...(row.related_acceptance_id === undefined ? {} : { related_acceptance_id: text(row.related_acceptance_id, 'related acceptance') }),
    ...(row.supersedes_acceptance_id === undefined ? {} : { supersedes_acceptance_id: text(row.supersedes_acceptance_id, 'superseded acceptance') }),
    principal_id: text(row.principal_id, 'principal'), actor: text(row.actor, 'actor'),
    ...(row.source_conversation_id === undefined ? {} : { source_conversation_id: text(row.source_conversation_id, 'source conversation') }),
    created_at: text(row.created_at, 'created at'),
  };
}

function metric(value: unknown): GoalEfficiencyAssessment['token'] {
  const row = object(value, 'efficiency metric');
  const states = ['eligible', 'incomplete', 'unavailable', 'incomparable', 'unconfigured'];
  if (typeof row.state !== 'string' || !states.includes(row.state)) throw new Error('Malformed efficiency state.');
  const nullableText = (field: string): string | null | undefined => {
    if (row[field] === undefined) return undefined;
    if (row[field] === null) return null;
    return text(row[field], field);
  };
  return {
    state: row.state as GoalEfficiencyAssessment['token']['state'],
    ...(row.metric === undefined ? {} : { metric: text(row.metric, 'metric') }),
    ...(row.kind === undefined ? {} : { kind: text(row.kind, 'kind') }),
    ...(row.currency === undefined ? {} : { currency: text(row.currency, 'currency') }),
    ...(nullableText('baseline') === undefined ? {} : { baseline: nullableText('baseline') }),
    ...(nullableText('observed') === undefined ? {} : { observed: nullableText('observed') }),
    ...(nullableText('ratio') === undefined ? {} : { ratio: nullableText('ratio') }),
    coverage: text(row.coverage, 'coverage'), ...(row.reason === undefined ? {} : { reason: text(row.reason, 'reason') }),
    accounting_snapshot_ids: refs(row.accounting_snapshot_ids, 'accounting snapshots'),
  };
}

function assessment(value: unknown): GoalEfficiencyAssessment {
  const row = object(value, 'efficiency assessment');
  const states = ['eligible', 'incomplete', 'unavailable', 'incomparable', 'unconfigured'];
  if (typeof row.eligibility !== 'string' || !states.includes(row.eligibility)) throw new Error('Malformed assessment eligibility.');
  return {
    assessment_id: text(row.assessment_id, 'assessment id'), command_id: text(row.command_id, 'command id'), acceptance_id: text(row.acceptance_id, 'acceptance id'),
    rubric_id: text(row.rubric_id, 'rubric id'), rubric_version: integer(row.rubric_version, 'rubric version'), goal_id: text(row.goal_id, 'goal id'),
    goal_revision: integer(row.goal_revision, 'goal revision'), spec_digest: text(row.spec_digest, 'spec digest'), completion_receipt_id: text(row.completion_receipt_id, 'completion receipt'),
    comparable_scope_key: text(row.comparable_scope_key, 'comparable scope'), complexity_label: text(row.complexity_label, 'complexity'), evidence_fingerprint: text(row.evidence_fingerprint, 'evidence fingerprint'),
    eligibility: row.eligibility as GoalEfficiencyAssessment['eligibility'], ...(row.eligibility_reason === undefined ? {} : { eligibility_reason: text(row.eligibility_reason, 'eligibility reason') }),
    token: metric(row.token), money: metric(row.money),
    linked_completions: array(row.linked_completions, 'linked completions').map((value) => {
      const item = object(value, 'linked completion');
      return {
        goal_id: text(item.goal_id, 'linked goal id'), goal_revision: integer(item.goal_revision, 'linked goal revision'),
        spec_digest: text(item.spec_digest, 'linked spec digest'),
        completion_receipt_id: text(item.completion_receipt_id, 'linked completion receipt'),
        accounting_snapshot_ids: refs(item.accounting_snapshot_ids, 'linked accounting snapshots'),
      };
    }),
    created_at: text(row.created_at, 'created at'),
  };
}

function history(value: unknown): GoalEfficiencyHistoryReply {
  const row = object(value, 'efficiency history');
  return { owner_revision: integer(row.owner_revision, 'owner revision'), rubrics: array(row.rubrics, 'rubrics').map(rubric),
    acceptances: array(row.acceptances, 'acceptances').map(acceptance), assessments: array(row.assessments, 'assessments').map(assessment),
    ...(row.next_cursor === undefined ? {} : { next_cursor: text(row.next_cursor, 'next cursor') }) };
}

export function goalEfficiencyRequests(request: Request) {
  return {
    async saveGoalEfficiencyRubric(scope: { conversation_id: string; standing_agent_id: string }, command: Record<string, unknown>) {
      return rubric(await request('command', Schema.GoalEfficiencyRubric, { ...scope, command }, [Schema.GoalEfficiencyRubric], 30_000));
    },
    async recordGoalAcceptance(scope: { conversation_id: string; standing_agent_id: string }, command: Record<string, unknown>) {
      return acceptance(await request('command', Schema.GoalEfficiencyAcceptance, { ...scope, command }, [Schema.GoalEfficiencyAcceptance], 30_000));
    },
    async assessGoalEfficiency(scope: { conversation_id: string; standing_agent_id: string }, command: Record<string, unknown>) {
      return assessment(await request('command', Schema.GoalEfficiencyAssess, { ...scope, command }, [Schema.GoalEfficiencyAssess], 30_000));
    },
    async readGoalEfficiency(scope: { goal_id?: string; standing_agent_id?: string }, options: { limit?: number; cursor?: string } = {}) {
      return history(await request('query', Schema.GoalEfficiencyHistory, { schema_version: Schema.GoalEfficiencyHistory, ...scope, ...options }, [Schema.GoalEfficiencyHistory], 30_000));
    },
  };
}
