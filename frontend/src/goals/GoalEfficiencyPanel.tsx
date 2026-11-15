import { CodedMessage } from '../shell/CodedMessage';
import { adminErrorText } from '../admin/adminErrorText';
import { useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { GoalView } from '../bridge/generated/goals.gen';
import type { GoalEfficiencyAcceptanceEvent, GoalEfficiencyAssessment, GoalEfficiencyRubricVersion } from '../bridge/generated/goalEfficiency.gen';
import { loadCursorPage, mergeRows } from './goalEfficiencyHistory';

type Scope = { readonly conversation_id: string; readonly standing_agent_id: string };
type Props = { readonly client: HostClient; readonly goal: GoalView; readonly scope: Scope; readonly onClose: () => void };
const id = () => globalThis.crypto.randomUUID();
const refs = (value: string) => value.split(',').map((part) => part.trim()).filter(Boolean);
const last = <T,>(items: readonly T[]): T | undefined => items[items.length - 1];
function showMetric(title: string, metric: GoalEfficiencyAssessment['token']) {
  return <section className="goals__efficiency-metric" aria-label={`${title} comparison`}>
    <h3>{title} · {metric.state}</h3>
    {metric.baseline !== undefined && <p>Baseline: {metric.baseline ?? 'Not reported'}{metric.currency ? ` ${metric.currency}` : ''}</p>}
    {metric.observed !== undefined && <p>Observed: {metric.observed ?? 'Not reported'}{metric.currency ? ` ${metric.currency}` : ''}</p>}
    {metric.ratio !== undefined && <p>Observed / baseline: {metric.ratio ?? 'Not reported'}{metric.state === 'eligible' ? ' (exact ratio)' : ''}</p>}
    <p>Coverage: {metric.coverage}{metric.reason ? ` · ${metric.reason}` : ''}</p>
  </section>;
}

export function GoalEfficiencyPanel({ client, goal, scope, onClose }: Props) {
  const [rubrics, setRubrics] = useState<readonly GoalEfficiencyRubricVersion[]>([]);
  const [acceptances, setAcceptances] = useState<readonly GoalEfficiencyAcceptanceEvent[]>([]);
  const [priorAcceptances, setPriorAcceptances] = useState<readonly GoalEfficiencyAcceptanceEvent[]>([]);
  const [assessments, setAssessments] = useState<readonly GoalEfficiencyAssessment[]>([]);
  const [rubricID, setRubricID] = useState('');
  const [rubricVersion, setRubricVersion] = useState(0);
  const [acceptanceID, setAcceptanceID] = useState('');
  const [name, setName] = useState('');
  const [scopeKey, setScopeKey] = useState('');
  const [complexity, setComplexity] = useState('');
  const [tokenMetric, setTokenMetric] = useState('');
  const [tokenBaseline, setTokenBaseline] = useState('');
  const [tokenEvidence, setTokenEvidence] = useState('');
  const [moneyKind, setMoneyKind] = useState('');
  const [currency, setCurrency] = useState('');
  const [moneyBaseline, setMoneyBaseline] = useState('');
  const [moneyEvidence, setMoneyEvidence] = useState('');
  const [summary, setSummary] = useState('');
  const [acceptEvidence, setAcceptEvidence] = useState('');
  const [acceptScope, setAcceptScope] = useState('');
  const [acceptComplexity, setAcceptComplexity] = useState('');
  const [eventTarget, setEventTarget] = useState<GoalEfficiencyAcceptanceEvent | null>(null);
  const [eventKind, setEventKind] = useState<'rework' | 'revoke'>('rework');
  const [eventSummary, setEventSummary] = useState('');
  const [eventEvidence, setEventEvidence] = useState('');
  const [historyCursor, setHistoryCursor] = useState('');
  const [priorCursor, setPriorCursor] = useState('');
  const [supersedesAcceptanceID, setSupersedesAcceptanceID] = useState('');
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const generation = useRef(0);
  const seenCursors = useRef(new Set<string>());
  const inFlightCursors = useRef(new Set<string>());
  const mutationGeneration = useRef(0);
  const backButton = useRef<HTMLButtonElement>(null);
  const completed = useMemo(() => [...goal.receipts].reverse().find((receipt) => receipt.action === 'complete' && receipt.completion), [goal.receipts]);

  const refresh = async (newScope = false): Promise<void> => {
    const expected = ++generation.current;
    setRefreshing(true); setLoadingOlder(false); inFlightCursors.current.clear(); setError('');
    if (newScope) {
      setRubrics([]); setAcceptances([]); setAssessments([]); setHistoryCursor('');
      setPriorAcceptances([]); setPriorCursor(''); setSupersedesAcceptanceID('');
      setRubricID(''); setRubricVersion(0); setAcceptanceID(''); setEventTarget(null);
      seenCursors.current.clear(); setNotice('');
    }
    try {
      const [result, prior] = await Promise.all([
        client.readGoalEfficiency({ goal_id: goal.goal_id }, { limit: 100 }),
        client.readGoalEfficiency({ standing_agent_id: scope.standing_agent_id }, { limit: 100 }),
      ]);
      if (generation.current !== expected) return;
      const mergedRubrics = mergeRows(result.rubrics, rubrics, (item) => `${item.rubric_id}:${item.version}`);
      const mergedAcceptances = mergeRows(result.acceptances, acceptances, (item) => item.acceptance_id);
      setRubrics(mergedRubrics);
      setAcceptances(mergedAcceptances);
      setAssessments((items) => mergeRows(result.assessments, items, (item) => item.assessment_id));
      setHistoryCursor(result.next_cursor ?? '');
      setPriorAcceptances((items) => mergeRows(prior.acceptances, items, (item) => item.acceptance_id));
      setPriorCursor(prior.next_cursor ?? '');
      seenCursors.current.clear();
      const selectedRubric = mergedRubrics.find((item) => item.rubric_id === rubricID && item.version === rubricVersion);
      const latestRubric = last(result.rubrics) ?? last(mergedRubrics);
      const chosenRubric = selectedRubric ?? latestRubric;
      setRubricID(chosenRubric?.rubric_id ?? ''); setRubricVersion(chosenRubric?.version ?? 0);
      const accepted = mergedAcceptances.filter((item) => item.action === 'accept');
      const selectedAcceptance = accepted.find((item) => item.acceptance_id === acceptanceID);
      const latestAcceptance = [...result.acceptances].reverse().find((item) => item.action === 'accept') ?? last(accepted);
      setAcceptanceID(selectedAcceptance?.acceptance_id ?? latestAcceptance?.acceptance_id ?? '');
    } catch (cause) {
      if (generation.current === expected) setError(adminErrorText(cause, 'Efficiency history could not be read.'));
    } finally { if (generation.current === expected) setRefreshing(false); }
  };
  useEffect(() => {
    void refresh(true);
    return () => { generation.current += 1; inFlightCursors.current.clear(); };
  }, [goal.goal_id, scope.conversation_id, scope.standing_agent_id]);

  useEffect(() => { backButton.current?.focus(); }, []);

  const run = async (work: () => Promise<unknown>, saved: string) => {
    const expected = generation.current;
    const operation = ++mutationGeneration.current;
    setBusy(true); setError(''); setNotice('');
    try {
      await work();
      if (generation.current !== expected) return;
      setNotice(saved);
      await refresh();
    } catch (cause) {
      if (generation.current === expected) setError(adminErrorText(cause, 'The efficiency record could not be saved.'));
    } finally { if (mutationGeneration.current === operation) setBusy(false); }
  };

  const saveRubric = () => {
    const selected = last(rubrics.filter((item) => item.rubric_id === rubricID));
    const token = tokenMetric ? { metric: tokenMetric, value: tokenBaseline, evidence_refs: refs(tokenEvidence) } : undefined;
    const money = moneyKind ? { kind: moneyKind, currency, value: moneyBaseline, evidence_refs: refs(moneyEvidence) } : undefined;
    const command = {
      schema_version: 'gormlin.goals.efficiency.rubric.v1', command_id: id(),
      ...(selected ? { rubric_id: selected.rubric_id } : {}), name,
      comparable_scope_key: scopeKey, complexity_label: complexity,
      ...(token ? { token_baseline: token } : {}), ...(money ? { money_baseline: money } : {}),
    };
    void run(() => client.saveGoalEfficiencyRubric(scope, command), 'Rubric version saved.');
  };

  const accept = () => {
    if (!completed) return;
    const command = {
      schema_version: 'gormlin.goals.efficiency.acceptance.v1', command_id: id(), action: 'accept' as const,
      goal_id: goal.goal_id, goal_revision: completed.revision, completion_receipt_id: completed.receipt_id,
      comparable_scope_key: acceptScope, complexity_label: acceptComplexity, summary,
      evidence_refs: refs(acceptEvidence),
      ...(supersedesAcceptanceID ? { supersedes_acceptance_id: supersedesAcceptanceID } : {}),
    };
    void run(() => client.recordGoalAcceptance(scope, command), 'Human acceptance recorded for this exact completion revision.');
  };

  const assess = () => {
    const rubric = rubrics.find((item) => item.rubric_id === rubricID && item.version === rubricVersion);
    if (!rubric || !acceptanceID) return;
    const command = {
      schema_version: 'gormlin.goals.efficiency.assess.v1', command_id: id(), acceptance_id: acceptanceID,
      rubric_id: rubric.rubric_id, rubric_version: rubric.version,
    };
    void run(() => client.assessGoalEfficiency(scope, command), 'Assessment receipt appended.');
  };

  const eventAction = () => {
    if (!eventTarget || !eventSummary.trim() || (eventKind === 'rework' && !refs(eventEvidence).length)) return;
    const command = {
      schema_version: 'gormlin.goals.efficiency.acceptance.v1', command_id: id(), action: eventKind,
      goal_id: eventTarget.goal_id, goal_revision: eventTarget.goal_revision,
      related_acceptance_id: eventTarget.acceptance_id, summary: eventSummary, evidence_refs: refs(eventEvidence),
    };
    void run(() => client.recordGoalAcceptance(scope, command), `Acceptance ${eventKind} event recorded.`);
    setEventTarget(null); setEventSummary(''); setEventEvidence('');
  };

  const loadOlder = () => loadCursorPage({ cursor: historyCursor, namespace: 'goal', generation: generation.current,
    currentGeneration: () => generation.current, consumed: seenCursors.current, inFlight: inFlightCursors.current,
    setLoading: setLoadingOlder, setError, formatFailure: adminErrorText, repeatedMessage: 'Efficiency history returned a repeating cursor.',
    failureMessage: 'Older efficiency history could not be read.',
    read: (cursor) => client.readGoalEfficiency({ goal_id: goal.goal_id }, { limit: 100, cursor }),
    onPage: (page) => {
      setRubrics((items) => mergeRows(items, page.rubrics, (item) => `${item.rubric_id}:${item.version}`));
      setAcceptances((items) => mergeRows(items, page.acceptances, (item) => item.acceptance_id));
      setAssessments((items) => mergeRows(items, page.assessments, (item) => item.assessment_id));
      setHistoryCursor(page.next_cursor ?? '');
    } });

  const loadOlderPriorAcceptances = () => loadCursorPage({ cursor: priorCursor, namespace: 'prior', generation: generation.current,
    currentGeneration: () => generation.current, consumed: seenCursors.current, inFlight: inFlightCursors.current,
    setLoading: setLoadingOlder, setError, formatFailure: adminErrorText, repeatedMessage: 'Prior acceptance history returned a repeating cursor.',
    failureMessage: 'Prior acceptance history could not be read.',
    read: (cursor) => client.readGoalEfficiency({ standing_agent_id: scope.standing_agent_id }, { limit: 100, cursor }),
    onPage: (page) => {
      setPriorAcceptances((items) => mergeRows(items, page.acceptances, (item) => item.acceptance_id));
      setPriorCursor(page.next_cursor ?? '');
    } });

  const selectedPrior = priorAcceptances.find((item) => item.acceptance_id === supersedesAcceptanceID);

  return <section className="goals__efficiency" aria-label="Goal efficiency comparison">
    <header><div><p className="goals__eyebrow">Goal comparison</p><h2>{goal.spec.objective}</h2></div><button ref={backButton} type="button" className="goals__button" onClick={onClose}>Back to goals</button></header>
    <p>Efficiency metrics stay separate. A saved assessment can still be incomplete or unavailable; the UI does not combine them into a score.</p>
    {error && <p className="goals__error" role="alert"><CodedMessage text={error} /></p>}{notice && <p role="status">{notice}</p>}
    <fieldset disabled={busy || refreshing} className="goals__efficiency-form">
      <legend>Versioned comparison rules</legend>
      <label>Rubric name<input value={name} onChange={(event) => setName(event.target.value)} /></label>
      <label>Comparable scope key<input value={scopeKey} onChange={(event) => setScopeKey(event.target.value)} /></label>
      <label>Complexity label<input value={complexity} onChange={(event) => setComplexity(event.target.value)} /></label>
      <label>Rubric to inspect or revise
        <select value={rubricID ? `${rubricID}:${rubricVersion}` : ''} onChange={(event) => {
          const chosen = rubrics.find((item) => `${item.rubric_id}:${item.version}` === event.target.value);
          setRubricID(chosen?.rubric_id ?? ''); setRubricVersion(chosen?.version ?? 0);
          if (chosen) {
            setName(chosen.name); setScopeKey(chosen.comparable_scope_key); setComplexity(chosen.complexity_label);
            setTokenMetric(chosen.token_baseline?.metric ?? ''); setTokenBaseline(chosen.token_baseline?.value ?? '');
            setTokenEvidence(chosen.token_baseline?.evidence_refs.join(', ') ?? '');
            setMoneyKind(chosen.money_baseline?.kind ?? ''); setCurrency(chosen.money_baseline?.currency ?? '');
            setMoneyBaseline(chosen.money_baseline?.value ?? ''); setMoneyEvidence(chosen.money_baseline?.evidence_refs.join(', ') ?? '');
          }
        }}>
          <option value="">New rubric</option>
          {rubrics.map((item) => <option key={`${item.rubric_id}:${item.version}`} value={`${item.rubric_id}:${item.version}`}>{item.name} · v{item.version}</option>)}
        </select>
      </label>
      <label>Token counter<select value={tokenMetric} onChange={(event) => setTokenMetric(event.target.value)}><option value="">Not configured</option>{['input_tokens','output_tokens','cache_read_tokens','cache_write_tokens','cache_write_5m_tokens','cache_write_1h_tokens','reasoning_tokens','total_tokens'].map((item) => <option key={item}>{item}</option>)}</select></label>
      {tokenMetric && <><label>Token baseline<input inputMode="numeric" value={tokenBaseline} onChange={(event) => setTokenBaseline(event.target.value)} /></label><label>Baseline evidence references, comma separated<input value={tokenEvidence} onChange={(event) => setTokenEvidence(event.target.value)} /></label></>}
      <label>Monetary measure<select value={moneyKind} onChange={(event) => setMoneyKind(event.target.value)}><option value="">Not configured</option><option value="estimated_api_cost">Estimated API cost</option>{moneyKind === 'actual_billed_cost' && <option value="actual_billed_cost">Actual billed cost (not measurable; a new version cannot keep it)</option>}</select></label>
      {moneyKind && <><label>Currency code<input value={currency} onChange={(event) => setCurrency(event.target.value.toUpperCase())} /></label><label>Money baseline<input inputMode="decimal" value={moneyBaseline} onChange={(event) => setMoneyBaseline(event.target.value)} /></label><label>Baseline evidence references, comma separated<input value={moneyEvidence} onChange={(event) => setMoneyEvidence(event.target.value)} /></label></>}
      <button type="button" className="goals__button goals__button--primary" disabled={!name || !scopeKey || !complexity || (!tokenMetric && !moneyKind)} onClick={saveRubric}>Save new version</button>
    </fieldset>
    <fieldset disabled={busy || refreshing || !completed} className="goals__efficiency-form">
      <legend>Human acceptance</legend>
      {completed ? <p>Completion receipt {completed.receipt_id} · goal revision {completed.revision}</p> : <p>No completed goal receipt is available to accept.</p>}
      <label>Acceptance scope key<input value={acceptScope} onChange={(event) => setAcceptScope(event.target.value)} /></label>
      <label>Acceptance complexity label<input value={acceptComplexity} onChange={(event) => setAcceptComplexity(event.target.value)} /></label>
      <label>Acceptance summary<textarea value={summary} onChange={(event) => setSummary(event.target.value)} /></label>
      <label>Evidence references, comma separated<input value={acceptEvidence} onChange={(event) => setAcceptEvidence(event.target.value)} /></label>
      <label>Optional earlier accepted work to include in full
        <select value={supersedesAcceptanceID} onChange={(event) => setSupersedesAcceptanceID(event.target.value)}>
          <option value="">No linked prior acceptance</option>
          {priorAcceptances.filter((item) => item.action === 'accept' && item.goal_id !== goal.goal_id).map((item) =>
            <option key={item.acceptance_id} value={item.acceptance_id}>{item.summary ?? item.acceptance_id} · {item.goal_id} · r{item.goal_revision}</option>)}
        </select>
      </label>
      {selectedPrior && <p>Accepting this completion will link and include the full prior workload: goal {selectedPrior.goal_id}, revision {selectedPrior.goal_revision}, spec {selectedPrior.spec_digest}, receipt {selectedPrior.completion_receipt_id ?? 'none'}.</p>}
      <button type="button" className="goals__button" disabled={!completed || !acceptScope.trim() || !acceptComplexity.trim() || !summary.trim() || !refs(acceptEvidence).length} onClick={accept}>Accept this completion</button>
    </fieldset>
    <fieldset disabled={busy || refreshing} className="goals__efficiency-form">
      <legend>Assess accepted completion</legend>
      <label>Acceptance<select value={acceptanceID} onChange={(event) => setAcceptanceID(event.target.value)}><option value="">Choose an accepted completion</option>{acceptances.filter((item) => item.action === 'accept').map((item) => <option key={item.acceptance_id} value={item.acceptance_id}>{item.summary ?? item.acceptance_id} · r{item.goal_revision}</option>)}</select></label>
      <button type="button" className="goals__button" disabled={!acceptanceID || !rubricID} onClick={assess}>Append assessment</button>
    </fieldset>
    <h3>Assessment history</h3>
    {assessments.map((item) => <article key={item.assessment_id} className="goals__efficiency-result">
      <h4>{new Date(item.created_at).toLocaleString()} · {item.eligibility}</h4>
      <p>{item.eligibility_reason}</p>{showMetric('Tokens', item.token)}{showMetric('Money', item.money)}
      <details><summary>Evidence provenance</summary><p>Spec SHA-256: {item.spec_digest}</p><p>Evidence fingerprint: {item.evidence_fingerprint}</p>
        <p>Linked accepted completions:</p><ul>{item.linked_completions.map((linked) => <li key={`${linked.goal_id}:${linked.goal_revision}:${linked.completion_receipt_id}`}>
          Goal {linked.goal_id} · revision {linked.goal_revision} · spec {linked.spec_digest} · receipt {linked.completion_receipt_id} · accounting snapshots {linked.accounting_snapshot_ids.join(', ') || 'Not reported'}
        </li>)}</ul>
        <p>Token accounting snapshots: {item.token.accounting_snapshot_ids.join(', ') || 'None'}</p>
        <p>Money accounting snapshots: {item.money.accounting_snapshot_ids.join(', ') || 'None'}</p>
      </details>
    </article>)}
    <h3>Rubric versions</h3>
    {rubrics.map((item) => <details key={`${item.rubric_id}:${item.version}`}>
      <summary>{item.name} · v{item.version} · {item.comparable_scope_key} / {item.complexity_label}</summary>
      {item.token_baseline && <p>Token baseline: {item.token_baseline.metric} = {item.token_baseline.value}; evidence {item.token_baseline.evidence_refs.join(', ')}</p>}
      {item.money_baseline && <p>Money baseline: {item.money_baseline.kind} = {item.money_baseline.value} {item.money_baseline.currency}; evidence {item.money_baseline.evidence_refs.join(', ')}</p>}
      <p>Published {new Date(item.created_at).toLocaleString()} · operator {item.actor}</p>
    </details>)}
    <h3>Acceptance history</h3>
    {acceptances.map((item) => {
      const inactive = acceptances.some((event) => event.related_acceptance_id === item.acceptance_id || event.supersedes_acceptance_id === item.acceptance_id);
      return <article key={item.acceptance_id}>
        <p>{item.action} · {item.summary} · revision {item.goal_revision}{inactive ? ' · no longer current' : ''}</p>
        <details><summary>Acceptance evidence</summary><p>Spec SHA-256: {item.spec_digest}</p><p>Completion receipt: {item.completion_receipt_id ?? 'Not applicable'}</p>
          <p>Scope: {item.comparable_scope_key ?? 'Not applicable'} · complexity: {item.complexity_label ?? 'Not applicable'}</p>
          <p>Evidence references: {item.evidence_refs.join(', ') || 'None'}</p><p>Operator: {item.actor} · {new Date(item.created_at).toLocaleString()}</p>
        </details>
        {item.action === 'accept' && !inactive && <div className="goals__actions">
          <button type="button" className="goals__button" disabled={busy || refreshing} onClick={() => { setEventKind('rework'); setEventTarget(item); }}>Record later rework</button>
          <button type="button" className="goals__button" disabled={busy || refreshing} onClick={() => { setEventKind('revoke'); setEventTarget(item); }}>Revoke acceptance</button>
        </div>}
      </article>;
    })}
    {eventTarget && <fieldset className="goals__efficiency-form" disabled={busy || refreshing}>
      <legend>{eventKind === 'rework' ? 'Record later rework' : 'Revoke acceptance'}</legend>
      <label>{eventKind === 'rework' ? 'Later work summary' : 'Reason for revocation'}<textarea value={eventSummary} onChange={(event) => setEventSummary(event.target.value)} /></label>
      {eventKind === 'rework' && <label>Later-work evidence references<input value={eventEvidence} onChange={(event) => setEventEvidence(event.target.value)} /></label>}
      <div className="goals__actions"><button type="button" className="goals__button" disabled={!eventSummary.trim() || (eventKind === 'rework' && !refs(eventEvidence).length)} onClick={eventAction}>Save event</button>
        <button type="button" className="goals__button" onClick={() => setEventTarget(null)}>Cancel</button></div>
    </fieldset>}
    {historyCursor && <button type="button" className="goals__button" disabled={busy || loadingOlder || refreshing} onClick={() => void loadOlder()}>{loadingOlder ? 'Loading…' : 'Load older efficiency history'}</button>}
    {priorCursor && <button type="button" className="goals__button" disabled={busy || loadingOlder || refreshing} onClick={() => void loadOlderPriorAcceptances()}>{loadingOlder ? 'Loading…' : 'Load older accepted work'}</button>}
    <button type="button" className="goals__button" aria-busy={refreshing} disabled={busy || refreshing} onClick={() => void refresh()}>{refreshing ? 'Refreshing efficiency history.' : 'Refresh efficiency history'}</button>
  </section>;
}
