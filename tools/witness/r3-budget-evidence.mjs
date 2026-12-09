import { untilTrue } from './scenarios.mjs';

export async function dagChildEvidence({ log }, mark, rows) {
  let admission, result;
  const settled = () => {
    const records = log.after(mark);
    admission = records.find(row => row.msg === 'DAG attempt admitted');
    result = admission && records.find(row => row.unit_kind === 'dag.attempt.transition' &&
      row.fields?.attempt_id === admission.attempt_id && row.fields.transition === 'attempt_reconciled');
    return result;
  };
  await untilTrue(settled, 18000, 'admitted DAG child settled').catch(() => {});
  const records = log.after(mark);
  const firstTurn = result?.operation_id && records.find(row => row.msg === 'unit.end' &&
    row.unit_kind === 'message.turn' && row.operation_id === result.operation_id);
  const mock = rows().find(row => row.lane === 'dag-child');
  const grantRefusals = records.filter(row => row.cause?.type === 'operator_grant_missing' ||
    row.fields?.reason?.includes('operator_grant_missing'));
  const passed = result?.fields?.attempt_state === 'completed' &&
    firstTurn?.outcome === 'completed' && firstTurn?.effect_state === 'committed' && mock && !grantRefusals.length;
  return { status: passed ? 'pass' : result ? 'fail' : 'not-observed', admission, result, firstTurn, mock, grantRefusals };
}

export async function goalSpendEvidence({ page, log, shot }, mark, dag, mockRows, goalFrames) {
  const read = () => goalFrames().map(row => {
    const { payload } = JSON.parse(row.payload);
    const goal = payload?.payload?.goals?.find(candidate => candidate.accounting && candidate.spec.objective.startsWith('R3 prove child usage'));
    return goal && { time: row.time, correlationId: payload.correlation_id, goal };
  }).filter(Boolean).at(-1);
  const total = entries => entries.reduce((sum, { usage }) => ({
    tokens: sum.tokens + usage.input + usage.output,
    usd: sum.usd + 10 * usage.input + 20 * usage.output,
  }), { tokens: 0, usd: 0 });
  let goalRead, expected, delegated, budget, dagAttempt, delegatedMicroUSD;
  const inspect = () => {
    goalRead = read();
    // No goal work is sent before r3-2. Gated leaves have no usage until the pause/resume steps below.
    const settled = mockRows().filter(row => row.kind === 'usage-sent' && row.id !== 'r3-1');
    expected = total(settled);
    delegated = total(settled.filter(row => ['subagent', 'dag-child'].includes(row.lane)));
    const goal = goalRead?.goal;
    budget = goal?.budget_observations.find(row => row.budget_id === goal.spec.budgets[0].budget_id);
    dagAttempt = goal?.accounting.attempts.find(row => row.operation_id === dag.firstTurn?.operation_id);
    const delegatedCounters = goal?.accounting.role_totals.find(row => row.work_role === 'delegated')?.counters;
    delegatedMicroUSD = goal?.accounting.attempts.filter(row => row.membership.work_role === 'delegated')
      .flatMap(row => row.valuations.filter(valuation => valuation.kind === 'estimated_api_cost'))
      .reduce((sum, { estimate }) => sum + Math.round(Number(estimate?.amount ?? estimate?.valued_subtotal ?? 0) * 1e6), 0);
    return dagAttempt?.counters.total_tokens === 54 && delegatedCounters?.total_tokens === delegated.tokens &&
      delegatedMicroUSD === delegated.usd && goal.accounting.counters.total_tokens === expected.tokens &&
      budget?.unit === 'USD' && Number(budget.observed_value) === expected.usd / 1e6;
  };
  const matched = await untilTrue(inspect, 20000, 'parent goal USD and delegated tokens match completed mock replies').catch(() => false);
  const card = page.locator('.goals__item').filter({ hasText: 'R3 prove child usage' }).first();
  const ui = await card.innerText();
  await shot('K1c-parent-goal-read');
  const status = matched && ui.includes(`Budget: ${budget.observed_value} USD`) ? 'pass' : goalRead ? 'fail' : 'not-observed';
  return { status, expectedTokens: expected.tokens, expectedUSD: expected.usd / 1e6,
    delegatedTokens: delegated.tokens, expectedDelegatedUSD: delegated.usd / 1e6,
    measuredDelegatedUSD: delegatedMicroUSD === undefined ? undefined : delegatedMicroUSD / 1e6, budget, dagAttempt, ui,
    goalRead: goalRead && { time: goalRead.time, correlationId: goalRead.correlationId, id: goalRead.goal.goal_id,
      revision: goalRead.goal.revision, counters: goalRead.goal.accounting.counters,
      roleTotals: goalRead.goal.accounting.role_totals, spend: goalRead.goal.accounting.spend },
    budgetReceipts: log.after(mark).filter(row => /goal (child budget|continuation) boundary observed/.test(row.msg ?? '')),
  };
}
