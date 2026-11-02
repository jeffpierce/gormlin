import { Schema } from './schemaNames';
import type { GoalAction, GoalBlocker, GoalBudget, GoalBudgetBasis, GoalBudgetKind, GoalCompletion, GoalCoordinate, GoalProgress, GoalReadReply, GoalReceipt, GoalState, GoalTargetSuccessor, GoalView } from './generated/goals.gen';
import type { GoalCommandDraft, GoalsClient } from './goalsClient';
import { parseGoalAccounting, parseGoalAccountingSnapshot } from './goalAccountingParse';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
type Obj = Record<string, unknown>;
const states: readonly GoalState[] = ['active', 'paused', 'stopped', 'blocked', 'budget_exhausted', 'completed'];
const actions: readonly GoalAction[] = ['create', 'revise', 'progress', 'block', 'complete', 'pause', 'stop', 'resume', 'boundary_observation'];

function object(value: unknown, label: string): Obj {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed ${label}.`);
  return value as Obj;
}

function text(value: unknown, label: string): string {
  if (typeof value !== 'string') throw new Error(`Malformed ${label}.`);
  return value;
}

function integer(value: unknown, label: string): number {
  if (!Number.isSafeInteger(value)) throw new Error(`Malformed ${label}.`);
  return value as number;
}

function array(value: unknown, label: string): unknown[] {
  if (!Array.isArray(value)) throw new Error(`Malformed ${label}.`);
  return value;
}

function strings(value: unknown, label: string): readonly string[] {
  return array(value, label).map((item) => text(item, label));
}

function choice<T extends string>(value: unknown, options: readonly T[], label: string): T {
  if (typeof value !== 'string' || !options.includes(value as T)) throw new Error(`Malformed ${label}.`);
  return value as T;
}

function coordinate(value: unknown): GoalCoordinate {
  const point = object(value, 'goal coordinate');
  return {
    conversation_id: text(point.conversation_id, 'conversation id'),
    standing_agent_id: text(point.standing_agent_id, 'standing agent id'),
    head_id: text(point.head_id, 'conversation head id'),
    generation: integer(point.generation, 'conversation generation'),
  };
}

function budget(value: unknown): GoalBudget {
  const item = object(value, 'goal budget');
  const kind = choice(item.kind, ['elapsed_time', 'observed_tokens', 'spend'] as const, 'budget kind') as GoalBudgetKind;
  const basis = item.basis === undefined ? undefined : choice(item.basis, ['estimated_api_cost', 'actual_billed_cost'] as const, 'budget basis') as GoalBudgetBasis;
  return {
    budget_id: text(item.budget_id, 'budget id'), kind, limit: text(item.limit, 'budget limit'), unit: text(item.unit, 'budget unit'),
    ...(basis === undefined ? {} : { basis }),
  };
}

function progress(value: unknown): GoalProgress {
  const item = object(value, 'goal progress');
  return { summary: text(item.summary, 'progress summary'), reported_at: text(item.reported_at, 'progress time'),
    ...(item.evidence_refs === undefined ? {} : { evidence_refs: strings(item.evidence_refs, 'progress evidence') }) };
}

function completion(value: unknown): GoalCompletion {
  const item = object(value, 'goal completion');
  return { summary: text(item.summary, 'completion summary'),
    ...(item.evidence_refs === undefined ? {} : { evidence_refs: strings(item.evidence_refs, 'completion evidence') }) };
}

function parseBlocker(value: unknown): GoalBlocker {
  const item = object(value, 'goal blocker');
  return { kind: text(item.kind, 'blocker kind'), cause: text(item.cause, 'blocker cause'),
    ...(item.missing_coverage === undefined ? {} : { missing_coverage: strings(item.missing_coverage, 'missing coverage') }) };
}

function receipt(value: unknown): GoalReceipt {
  const item = object(value, 'goal receipt');
  const followUpFailure = item.follow_up_failure === undefined || item.follow_up_failure === null
    ? undefined : object(item.follow_up_failure, 'goal follow-up failure');
  const refs = item.operation_refs === undefined ? undefined : array(item.operation_refs, 'receipt operation references').map((value) => {
    const ref = object(value, 'operation reference');
    return { operation_id: text(ref.operation_id, 'operation id'),
      ...(ref.work_origin_id === undefined ? {} : { work_origin_id: text(ref.work_origin_id, 'work origin id') }),
      role: text(ref.role, 'operation role') };
  });
  const childRefs = item.child_origin_refs === undefined ? undefined : array(item.child_origin_refs, 'receipt child origin references').map(childOrigin);
  return {
    receipt_id: text(item.receipt_id, 'receipt id'), command_id: text(item.command_id, 'command id'),
    goal_id: text(item.goal_id, 'goal id'), revision: integer(item.revision, 'goal revision'),
    state: choice(item.state, states, 'goal state'), action: choice(item.action, actions, 'goal action'),
    actor: text(item.actor, 'receipt actor'), created_at: text(item.created_at, 'receipt time'),
    observed_goal_revision: integer(item.observed_goal_revision, 'observed goal revision'),
    cancellationObservation: text(item.cancellation_observation, 'cancellation observation'),
    ...(followUpFailure ? { follow_up_failure: { code: text(followUpFailure.code, 'follow-up failure code'), cause: text(followUpFailure.cause, 'follow-up failure cause') } } : {}),
    ...(item.source_operation_id === undefined ? {} : { source_operation_id: text(item.source_operation_id, 'source operation id') }),
    ...(item.source_command_id === undefined ? {} : { source_command_id: text(item.source_command_id, 'source command id') }),
    ...(item.source_conversation_id === undefined ? {} : { source_conversation_id: text(item.source_conversation_id, 'source conversation id') }),
    ...(item.source_human_message_id === undefined ? {} : { source_human_message_id: text(item.source_human_message_id, 'source human message id') }),
    ...(item.completion === undefined || item.completion === null ? {} : { completion: completion(item.completion) }),
    ...(item.blocker === undefined || item.blocker === null ? {} : { blocker: parseBlocker(item.blocker) }),
    ...(refs === undefined ? {} : { operation_refs: refs }),
    ...(childRefs === undefined ? {} : { child_origin_refs: childRefs }),
  };
}

function targetSuccessor(value: unknown): GoalTargetSuccessor {
  const item = object(value, 'goal target successor');
  return { rollover_command_id: text(item.rollover_command_id, 'rollover command id'), predecessor: coordinate(item.predecessor),
    successor: coordinate(item.successor), committed_at: text(item.committed_at, 'rollover commit time') };
}

function goalTarget(value: unknown): GoalView['target'] {
  const target = object(value, 'goal target');
  return {
    principal_id: text(target.principal_id, 'goal principal id'),
    standing_agent_id: text(target.standing_agent_id, 'goal standing agent id'),
    original: coordinate(target.original), current: coordinate(target.current),
    successor_links: array(target.successor_links, 'goal successor links').map(targetSuccessor),
    chain_state: text(target.chain_state, 'chain state'),
    ...(target.chain_reason === undefined ? {} : { chain_reason: text(target.chain_reason, 'chain reason') }),
  };
}

function childOrigin(value: unknown): { work_origin_id: string; parent_operation_id?: string; state: string } {
  const ref = object(value, 'child origin reference');
  return { work_origin_id: text(ref.work_origin_id, 'work origin id'),
    ...(ref.parent_operation_id === undefined ? {} : { parent_operation_id: text(ref.parent_operation_id, 'parent operation id') }),
    state: text(ref.state, 'child origin state') };
}

function budgetObservation(value: unknown): GoalView['budget_observations'][number] {
  const entry = object(value, 'budget observation');
  const amount = entry.observed_value;
  return { budget_id: text(entry.budget_id, 'observed budget id'), state: text(entry.state, 'budget state'),
    ...(amount === undefined ? {} : { observed_value: amount === null ? null : text(amount, 'observed value') }),
    unit: text(entry.unit, 'observed unit'), coverage: text(entry.coverage, 'budget coverage'),
    observed_at: text(entry.observed_at, 'budget observation time'),
    ...(entry.reason === undefined ? {} : { reason: text(entry.reason, 'budget reason') }) };
}

function continuation(value: unknown): GoalView['continuations'][number] {
  const item = object(value, 'goal continuation');
  const admission = item.admission === undefined || item.admission === null ? undefined : object(item.admission, 'continuation admission');
  const binding = item.inbox_binding === undefined || item.inbox_binding === null ? undefined : object(item.inbox_binding, 'continuation inbox binding');
  const recovery = item.recovery_observations === undefined ? undefined : array(item.recovery_observations, 'continuation recovery observations').map((value) => {
    const entry = object(value, 'continuation recovery observation');
    const route = entry.route === undefined || entry.route === null ? undefined : object(entry.route, 'recovery route');
    return { disposition: text(entry.disposition, 'recovery disposition'),
      ...(entry.cause_code === undefined ? {} : { cause_code: text(entry.cause_code, 'recovery cause code') }),
      ...(entry.cause === undefined ? {} : { cause: text(entry.cause, 'recovery cause') }), target: coordinate(entry.target),
      ...(route ? { route: { account_id: text(route.account_id, 'recovery account id'), route_instance_id: text(route.route_instance_id, 'recovery route id'),
        route_type_id: text(route.route_type_id, 'recovery route type'), billing_lane_id: text(route.billing_lane_id, 'recovery billing lane'),
        vendor_model_id: text(route.vendor_model_id, 'recovery model id'), execution_mode: text(route.execution_mode, 'recovery execution mode'),
        configuration_revision: integer(route.configuration_revision, 'recovery configuration revision') } } : {}),
      observed_at: text(entry.observed_at, 'recovery observation time') };
  });
  return {
    decision_id: text(item.decision_id, 'decision id'), goal_id: text(item.goal_id, 'continuation goal id'),
    goal_revision: integer(item.goal_revision, 'continuation revision'), boundary_operation_id: text(item.boundary_operation_id, 'boundary operation id'),
    outcome: text(item.outcome, 'continuation outcome'), target: goalTarget(item.target),
    budget_observations: array(item.budget_observations, 'continuation budget observations').map(budgetObservation),
    recorded_at: text(item.recorded_at, 'continuation time'),
    ...(item.boundary_command_id === undefined ? {} : { boundary_command_id: text(item.boundary_command_id, 'boundary command id') }),
    ...(item.reason === undefined ? {} : { reason: text(item.reason, 'continuation reason') }),
    ...(item.existing_inbox_items === undefined ? {} : { existing_inbox_items: strings(item.existing_inbox_items, 'existing inbox items') }),
    ...(item.continuation_command_id === undefined ? {} : { continuation_command_id: text(item.continuation_command_id, 'continuation command id') }),
    ...(recovery === undefined ? {} : { recovery_observations: recovery }),
    ...(admission ? { admission: { goal_id: text(admission.goal_id, 'admission goal id'), decision_id: text(admission.decision_id, 'admission decision id'),
      goal_revision: integer(admission.goal_revision, 'admission revision'), inbox_item_id: text(admission.inbox_item_id, 'admission inbox item'),
      operation_id: text(admission.operation_id, 'admission operation id'), receipt_id: text(admission.receipt_id, 'admission receipt id') } } : {}),
    ...(binding ? { inbox_binding: { goal_id: text(binding.goal_id, 'binding goal id'), decision_id: text(binding.decision_id, 'binding decision id'), inbox_item_id: text(binding.inbox_item_id, 'binding inbox item') } } : {}),
  };
}

function goal(value: unknown): GoalView {
  const item = object(value, 'goal');
  const spec = object(item.spec, 'goal specification');
  const goalBlocker = item.blocker === undefined || item.blocker === null ? undefined : item.blocker;
  const budgets = spec.budgets === undefined ? undefined : array(spec.budgets, 'goal budgets').map(budget);
  const ref = (value: unknown) => {
    const entry = object(value, 'operation reference');
    return { operation_id: text(entry.operation_id, 'operation id'),
      ...(entry.work_origin_id === undefined ? {} : { work_origin_id: text(entry.work_origin_id, 'work origin id') }), role: text(entry.role, 'operation role') };
  };
  const cancellations = array(item.cancellations, 'goal cancellations').map((value) => {
    const entry = object(value, 'cancellation observation');
    return { operation_id: text(entry.operation_id, 'operation id'), state: text(entry.state, 'cancellation state'),
      ...(entry.cause === undefined ? {} : { cause: text(entry.cause, 'cancellation cause') }), observed_at: text(entry.observed_at, 'cancellation time') };
  });
  const memberships = array(item.usage_memberships, 'usage memberships').map((value) => {
    const membership = object(value, 'usage membership');
    return { attempt_id: text(membership.attempt_id, 'attempt id'), goal_revision: integer(membership.goal_revision, 'membership revision'), work_role: text(membership.work_role, 'work role') };
  });
  const childRefs = array(item.child_origin_refs, 'goal child origin references').map(childOrigin);
  const accounting = item.accounting === undefined || item.accounting === null ? undefined : parseGoalAccounting(item.accounting);
  return {
    goal_id: text(item.goal_id, 'goal id'), revision: integer(item.revision, 'goal revision'), state: choice(item.state, states, 'goal state'),
    spec: { objective: text(spec.objective, 'objective'), completion_criteria: strings(spec.completion_criteria, 'completion criteria'),
      constraints: strings(spec.constraints, 'constraints'), permissions: strings(spec.permissions, 'permissions'), ...(budgets === undefined ? {} : { budgets }) },
    target: goalTarget(item.target),
    progress: array(item.progress, 'goal progress').map(progress),
    ...(goalBlocker === undefined ? {} : { blocker: parseBlocker(goalBlocker) }),
    budget_observations: array(item.budget_observations, 'budget observations').map(budgetObservation),
    usage_memberships: memberships, ...(accounting ? { accounting } : {}),
    completion_accounting: array(item.completion_accounting, 'completion accounting').map(parseGoalAccountingSnapshot),
    child_work_origins: strings(item.child_work_origins, 'child work origins'), child_origin_refs: childRefs,
    operation_refs: array(item.operation_refs, 'goal operations').map(ref),
    usage_attempt_ids: strings(item.usage_attempt_ids, 'usage attempt ids'),
    unallocated_usage_attempt_ids: strings(item.unallocated_usage_attempt_ids, 'unallocated usage attempts'),
    receipts: array(item.receipts, 'goal receipts').map(receipt), cancellations,
    continuations: array(item.continuations, 'goal continuations').map(continuation),
    history_has_more: typeof item.history_has_more === 'boolean' ? item.history_has_more : (() => { throw new Error('Malformed goal history flag.'); })(),
    created_at: text(item.created_at, 'goal creation time'), updated_at: text(item.updated_at, 'goal update time'),
  };
}

function parseRead(value: unknown): GoalReadReply {
  const reply = object(value, 'goal read reply');
  return { owner_revision: integer(reply.owner_revision, 'goal owner revision'), goals: array(reply.goals, 'goals').map(goal),
    ...(reply.next_cursor === undefined ? {} : { next_cursor: text(reply.next_cursor, 'goal cursor') }) };
}

export function goalsRequests(request: Request): GoalsClient {
  return {
    async readGoals(scope, options = {}) {
      const goals: GoalView[] = [];
      const cursors = new Set<string>();
      let cursor: string | undefined;
      let ownerRevision = 0;
      do {
        const result = parseRead(await request('query', Schema.GoalsRead,
          { ...scope, limit: 50, ...(cursor ? { cursor } : {}) }, [Schema.GoalsRead], 30_000));
        ownerRevision = result.owner_revision;
        goals.push(...result.goals);
        cursor = result.next_cursor;
        if (options.allPages === false) return { owner_revision: ownerRevision, goals, ...(cursor ? { next_cursor: cursor } : {}) };
        if (cursor && cursors.has(cursor)) throw new Error('Goal history returned a repeating cursor; refresh and try again.');
        if (cursor) cursors.add(cursor);
      } while (cursor);
      return { owner_revision: ownerRevision, goals };
    },
    async applyGoal(scope, command) {
      return receipt(await request('command', Schema.GoalsApply, { ...scope, command }, [Schema.GoalsApply], 30_000));
    },
  };
}
