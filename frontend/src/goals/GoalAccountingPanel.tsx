import type { GoalAccountingSnapshot, GoalAccountingView, UsageCounters } from '../bridge/generated/goals.gen';
import { hasOllamaVendor, OLLAMA_RATE_PROVENANCE } from '../usage/usageOllamaProvenance';

const count = (value: number | null): string => value === null ? 'Not reported' : value.toLocaleString();
const when = (value?: string): string => value ? new Date(value).toLocaleString() : 'Not observed';
const spendName: Record<string, string> = {
  api_equivalent: 'API-equivalent estimate (counterfactual)',
  estimated_api_cost: 'Estimated API cost',
  actual_billed_cost: 'Actual billed cost',
};

function Counters({ value }: { readonly value: UsageCounters }) {
  return <dl className="goals__counters">
    <div><dt>Total tokens</dt><dd>{count(value.total_tokens)}</dd></div>
    <div><dt>Input</dt><dd>{count(value.input_tokens)}</dd></div>
    <div><dt>Output</dt><dd>{count(value.output_tokens)}</dd></div>
    <div><dt>Cache read</dt><dd>{count(value.cache_read_tokens)}</dd></div>
    <div><dt>Cache write</dt><dd>{count(value.cache_write_tokens)}</dd></div>
    <div><dt>Reasoning</dt><dd>{count(value.reasoning_tokens)}</dd></div>
  </dl>;
}

function Spend({ accounting }: { readonly accounting: GoalAccountingView }) {
  if (!accounting.spend.length) return <p>No monetary valuation is available.</p>;
  return <ul className="goals__accounting-list">{accounting.spend.map((entry, index) => <li key={`${entry.kind}:${entry.currency ?? ''}:${index}`}>
    <strong>{spendName[entry.kind] ?? entry.kind}</strong>: {entry.amount === undefined || entry.amount === null ? 'Amount not reported' : `${entry.amount} ${entry.currency ?? 'currency not reported'}`}
    {entry.valued_subtotal != null && ` · Valued subtotal ${entry.valued_subtotal} ${entry.currency ?? ''}`}
    {` · ${entry.coverage}`}{entry.reason ? ` · ${entry.reason}` : ''}
    {entry.kind === 'estimated_api_cost' && entry.valued_subtotal != null && hasOllamaVendor(entry.vendor_ids ?? []) && <span> · {OLLAMA_RATE_PROVENANCE}</span>}
    {entry.estimate_ids.length > 0 && <span> · Estimate refs: {entry.estimate_ids.join(', ')}</span>}
  </li>)}</ul>;
}

function Attempts({ accounting }: { readonly accounting: GoalAccountingView }) {
  if (!accounting.attempts.length) return <p>No attributed usage attempts are observed yet.</p>;
  return <ul className="goals__accounting-list">{accounting.attempts.map((attempt) => <li key={attempt.membership.attempt_id}>
    <details><summary>{attempt.membership.work_role} · {attempt.outcome} · {attempt.coverage}</summary>
      <p>Attempt {attempt.membership.attempt_id}; goal revision {attempt.membership.goal_revision}; dispatch {attempt.dispatch_ordinal}</p>
      <p>Vendor {attempt.vendor_id ?? 'Not reported'} · model {attempt.model_id ?? 'Not reported'} · account {attempt.account_id ?? 'Not reported'}</p>
      <p>Route {attempt.route_id ?? 'Not reported'} generation {attempt.route_generation ?? 'Not reported'} · billing lane {attempt.billing_lane_id ?? 'Not reported'} · intended class {attempt.intended_class ?? 'Not reported'}</p>
      <p>Operation {attempt.operation_id}; trace {attempt.trace_id}</p>
      <p>Effect {when(attempt.effect_at)} · dispatched {when(attempt.dispatched_at)} · finished {when(attempt.finished_at)}</p>
      <p>Evidence count {attempt.evidence_count} · {attempt.usage_evidence_class ?? 'evidence class not reported'} · no-effect qualified: {attempt.no_effect_qualified ? 'yes' : 'no'}</p>
      <p>Last observed {when(attempt.last_observed_at)}</p>
      {attempt.reason && <p>Reason: {attempt.reason}</p>}
      <Counters value={attempt.counters} />
      {attempt.valuations.map((valuation, index) => <p key={`${valuation.attempt_id}:${index}`}>
        Valuation {valuation.kind ?? 'untyped'} · {valuation.state}{valuation.reason ? ` · ${valuation.reason}` : ''}
        {valuation.estimate && ` · ${valuation.estimate.amount ?? valuation.estimate.valued_subtotal ?? 'Not reported'} ${valuation.estimate.currency ?? ''}; ${valuation.estimate.coverage}; price snapshot ${valuation.estimate.pricing_snapshot_id ?? 'Not reported'}; calculated ${when(valuation.estimate.calculated_at)}; calculation ${valuation.estimate.calculation_version}; estimate ${valuation.estimate.estimate_id}`}
      </p>)}
    </details>
  </li>)}</ul>;
}

function Snapshot({ value, unallocated }: { readonly value: GoalAccountingSnapshot; readonly unallocated: readonly string[] }) {
	const missing = unallocated.filter((id) => !value.accounting.unallocated_attempt_ids.includes(id));
  return <section className="goals__snapshot">
    <h4>{value.state === 'provisional' ? 'Provisional completion snapshot' : 'Settled completion snapshot'}</h4>
    {missing.length > 0 && <p className="goals__cause" role="status">This historical snapshot predates unresolved usage attribution. Its totals are not current; a newer accounting snapshot is needed to include the evidence.</p>}
    <p>Completion receipt {value.completion_receipt_id} · goal revision {value.goal_revision} · captured {when(value.created_at)}</p>
    <p>Snapshot {value.snapshot_id}{value.previous_snapshot_id ? ` · linked from ${value.previous_snapshot_id}` : ''}</p>
    <p>Evidence fingerprint: {value.evidence_fingerprint}{value.reason ? ` · ${value.reason}` : ''}</p>
    <p>{value.accounting.coverage} coverage · {value.accounting.attempts.length} attempts · {value.accounting.unallocated_attempt_ids.length} unallocated attempts</p>
    <Spend accounting={value.accounting} />
  </section>;
}

export function GoalAccountingPanel({ live, snapshots, unallocated }: { readonly live?: GoalAccountingView; readonly snapshots: readonly GoalAccountingSnapshot[]; readonly unallocated: readonly string[] }) {
  return <details className="goals__accounting">
    <summary>Usage, valuation, and completion snapshots</summary>
    {live ? <>
      <p>Observed {when(live.observed_at)} · revision {live.goal_revision} · {live.coverage}{live.reason ? ` · ${live.reason}` : ''}</p>
      <p>Elapsed time: {live.elapsed_seconds === null ? 'Not reported' : `${live.elapsed_seconds} seconds`}</p>
      <Counters value={live.counters} />
      <h4>Primary and delegated work</h4>
      {live.role_totals.length ? <ul className="goals__accounting-list">{live.role_totals.map((role) => <li key={role.work_role}>
        <strong>{role.work_role}</strong> · {role.coverage}<Counters value={role.counters} />
      </li>)}</ul> : <p>Role totals are not observed.</p>}
      <h4>Exact route breakdown</h4>
      <ul className="goals__accounting-list">{live.breakdowns.map((entry, index) => <li key={`${entry.work_role}:${entry.route_id}:${entry.model_id}:${index}`}>
        {entry.work_role} · {entry.vendor_id ?? 'Vendor not reported'} · {entry.model_id ?? 'Model not reported'} · account {entry.account_id ?? 'Not reported'} · route {entry.route_id ?? 'Not reported'} generation {entry.route_generation ?? 'Not reported'} · lane {entry.billing_lane_id ?? 'Not reported'} · {entry.coverage} · attempts {entry.attempt_ids.join(', ') || 'none'}
      </li>)}</ul>
      <h4>Valuation coverage</h4><Spend accounting={live} />
      {live.unallocated_attempt_ids.length > 0 && <p className="goals__cause">Usage attribution needs review: {live.unallocated_attempt_ids.join(', ')}</p>}
      <p>Efficiency assessments are shown separately in Goal efficiency. This usage view does not report their eligibility.</p>
      <h4>Attempt evidence</h4><Attempts accounting={live} />
    </> : <p>Live usage accounting has not been observed yet.</p>}
    <h4>Immutable completion accounting</h4>
    {snapshots.length ? snapshots.map((snapshot) => <Snapshot key={snapshot.snapshot_id} value={snapshot} unallocated={unallocated} />) : <p>No completion snapshot has been retained.</p>}
  </details>;
}
