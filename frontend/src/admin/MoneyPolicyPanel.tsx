import { useEffect, useMemo, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { requestLimitScopeKey } from '../bridge/configClient';
import type { ConfigView, MoneyLimitRule, RequestTarget } from '../bridge/configClient';
import type { MoneyPolicyQuery, MoneyPolicySummary } from '../bridge/generated/moneyPolicy.gen';
import { compareMoneyDecimals, isFiniteMoneyDecimal } from '../bridge/moneyDecimal';
import { adminErrorText } from './adminErrorText';
import { billingClassWord, requestTargetScope } from './requestTargetWords';
import { CeilingPeriodField, MeasuredPeriod, periodField } from './CeilingPeriodField';
import { missingCostText, repeatsText, STILL_SENDS } from '../control-plane/ceilingPeriod';

interface Draft { policyId: string; enabled: boolean; amount: string; currency: string; windowStart: string; windowEnd: string; period: string }
interface Props {
  readonly client: HostClient; readonly config: ConfigView; readonly target: RequestTarget; readonly rules: readonly MoneyLimitRule[];
  readonly reload: () => Promise<void>; readonly onError: (message: string | null) => void; readonly onStatus: (message: string | null) => void;
}
const inputDate = (value: string): string => { const date = new Date(value); return Number.isNaN(date.valueOf()) ? '' : date.toISOString().slice(0, 19); };
const utcDate = (value: string): string | null => {
  if (!/^\d{4}-\d\d-\d\dT\d\d:\d\d(?::\d\d)?$/.test(value)) return null;
  const date = new Date(`${value.length === 16 ? `${value}:00` : value}Z`);
  return Number.isNaN(date.valueOf()) ? null : date.toISOString();
};
const draftFor = (rule?: MoneyLimitRule): Draft => rule ? {
  policyId: rule.policy_id, enabled: rule.enabled, amount: rule.limit_amount, currency: rule.currency,
  windowStart: inputDate(rule.window_start), windowEnd: inputDate(rule.window_end), period: rule.period ?? '',
} : { policyId: crypto.randomUUID(), enabled: false, amount: '', currency: '', windowStart: '', windowEnd: '', period: '' };
const measureQuery = (rule: MoneyLimitRule): MoneyPolicyQuery => ({ scope: rule.scope as MoneyPolicyQuery['scope'], window_start: rule.window_start, window_end: rule.window_end, currency: rule.currency, ...periodField(rule.period) });
const errorText = (error: unknown) => adminErrorText(error, 'The estimated-money policy host reply was unavailable.');

export function MoneyPolicyPanel({ client, config, target, rules, reload, onError, onStatus }: Props) {
  const [selected, setSelected] = useState('new');
  const [draft, setDraft] = useState<Draft>(() => draftFor());
  const [saved, setSaved] = useState<Draft>(() => draftFor());
  const [busy, setBusy] = useState(false);
  const [summary, setSummary] = useState<MoneyPolicySummary | null>(null);
  const selectedRule = useMemo(() => rules.find((item) => item.policy_id === selected), [rules, selected]);
  // The host says which lanes are priced per token (metered, and Ollama's cloud plan); only those have spend to show.
  const summaryIsMetered = summary !== null && target.priced_per_token;
  const summaryIsNonMetered = summary !== null && !target.priced_per_token && (summary.scope.intended_class === 'local' || summary.scope.intended_class === 'subscription');
  const missing = summary ? missingCostText(summary) : undefined;
  const reached = summary !== null && isFiniteMoneyDecimal(summary.valued_subtotal) && selectedRule !== undefined
    && compareMoneyDecimals(summary.valued_subtotal, selectedRule.limit_amount) >= 0;
  const dirty = JSON.stringify(draft) !== JSON.stringify(saved);
  const targetKey = requestLimitScopeKey(target.scope);

  useEffect(() => {
    const id = rules.some((item) => item.policy_id === selected) ? selected : (rules[0]?.policy_id ?? 'new');
    setSelected(id);
    const next = draftFor(rules.find((item) => item.policy_id === id));
    setDraft(next); setSaved(next); setSummary(null);
  }, [targetKey, rules]);

  // A saved limit says at once what it counts and which costs are missing.
  useEffect(() => {
    if (!selectedRule) return undefined;
    let current = true;
    void client.moneyPolicySummary(measureQuery(selectedRule)).then((next) => { if (current) setSummary(next); }, (error: unknown) => { if (current) onError(errorText(error)); });
    return () => { current = false; };
  }, [client, selectedRule]);

  const chooseRule = (id: string) => {
    setSelected(id); const next = draftFor(rules.find((item) => item.policy_id === id));
    setDraft(next); setSaved(next); setSummary(null); onError(null); onStatus(null);
  };
  const update = (patch: Partial<Draft>) => { setDraft((value) => ({ ...value, ...patch })); setSummary(null); onError(null); onStatus(null); };
  const save = async () => {
    const amount = draft.amount, currency = draft.currency, start = utcDate(draft.windowStart), end = utcDate(draft.windowEnd);
    if (!isFiniteMoneyDecimal(amount)) { onError('Enter a finite nonnegative decimal amount, up to 128 characters.'); return; }
    if (!/^[A-Z]{3}$/.test(currency)) { onError('Enter an explicit three-letter currency code.'); return; }
    if (!start || !end || Date.parse(end) <= Date.parse(start)) { onError('Enter an explicit UTC period with end after start.'); return; }
    setBusy(true); onError(null);
    try {
      const receipt = await client.applyConfig({ patch: { money_limit: {
        policy_id: draft.policyId, scope: selectedRule?.scope ?? target.scope, enabled: draft.enabled,
        limit_amount: amount, currency, window_start: start, window_end: end, ...periodField(draft.period),
      } } });
      if (receipt.outcome !== 'applied') { onError((receipt.message || receipt.outcome)); onStatus('Your draft is still here.'); return; }
      const consumerMessage = receipt.consumer_errors.join('; ');
      await reload(); setSelected(draft.policyId); onStatus('Saved.');
      if (consumerMessage) onError(`Saved setting is authoritative, but a consumer reported: ${consumerMessage}`);
    } catch (error) { onError(errorText(error)); }
    finally { setBusy(false); }
  };
  const refresh = async () => {
    if (!selectedRule) { onError('Save an estimated-money window before refreshing its measurement.'); return; }
    setBusy(true); onError(null);
    try {
      setSummary(await client.moneyPolicySummary(measureQuery(selectedRule)));
      onStatus('Estimated API cost refreshed.');
    } catch (error) { setSummary(null); onError(errorText(error)); }
    finally { setBusy(false); }
  };

  return <div className="requestPolicy__time">
    {rules.length > 0 && <label className="requestPolicy__field"><span>Saved estimated-money window</span><select value={selected} onChange={(event) => chooseRule(event.target.value)} disabled={busy}>
      {rules.map((rule) => <option key={rule.policy_id} value={rule.policy_id}>{rule.currency} · {inputDate(rule.window_start).replace('T', ' ')} UTC · {repeatsText(rule.period)} · {rule.enabled ? 'enabled' : 'disabled'}</option>)}
      <option value="new">Add another window</option>
    </select></label>}
    {!selectedRule && <p className="requestPolicy__muted">No estimated-money ceiling is saved for this exact route and model. New rules start disabled.</p>}
    <p className="requestPolicy__scope">{requestTargetScope(target)}</p>
    <div className="requestPolicy__form">
      <label className="requestPolicy__field requestPolicy__check"><input type="checkbox" checked={draft.enabled} onChange={(event) => update({ enabled: event.target.checked })} disabled={busy} /> Enabled</label>
      <label className="requestPolicy__field"><span>Estimated API cost ceiling</span><input type="text" inputMode="decimal" maxLength={128} value={draft.amount} onChange={(event) => update({ amount: event.target.value })} disabled={busy} /></label>
      <label className="requestPolicy__field"><span>Currency</span><input type="text" maxLength={3} value={draft.currency} onChange={(event) => update({ currency: event.target.value })} disabled={busy} /></label>
      <label className="requestPolicy__field"><span>UTC start</span><input type="datetime-local" step="1" value={draft.windowStart} onChange={(event) => update({ windowStart: event.target.value })} disabled={busy} /></label>
      <label className="requestPolicy__field"><span>UTC end</span><input type="datetime-local" step="1" value={draft.windowEnd} onChange={(event) => update({ windowEnd: event.target.value })} disabled={busy} /></label>
      <CeilingPeriodField value={draft.period} onChange={(period) => update({ period })} disabled={busy} />
    </div>
    <div className="requestPolicy__actions"><button type="button" onClick={() => void save()} disabled={busy || !dirty}>Save estimated-money limit</button><button type="button" onClick={() => void refresh()} disabled={busy || !selectedRule}>Refresh estimated API cost</button></div>
    {selectedRule && dirty && <p className="requestPolicy__saved">Saved: {selectedRule.enabled ? 'enabled' : 'disabled'}, {selectedRule.limit_amount} {selectedRule.currency}, {repeatsText(selectedRule.period)}, {inputDate(selectedRule.window_start).replace('T', ' ')} UTC to {inputDate(selectedRule.window_end).replace('T', ' ')} UTC.</p>}
    {summary && <div className="requestPolicy__counts"><h3>Estimated API cost</h3>{summaryIsMetered ? <><dl><div><dt>Valued amount</dt><dd>{summary.complete ? summary.amount : `at least ${summary.valued_subtotal}`} {summary.currency}</dd></div><MeasuredPeriod summary={summary} /><div><dt>Coverage</dt><dd>{summary.complete ? 'Complete' : 'Incomplete'}</dd></div><div><dt>Attempts with a cost</dt><dd>{summary.valued_attempts}</dd></div><div><dt>Attempts with no cost</dt><dd>{summary.no_effect_attempts}</dd></div></dl><p>UTC {summary.window_start} to {summary.window_end} · as of {summary.as_of} · {summary.scanned_attempts} attempts checked{summary.has_more ? ' · more are still to be checked' : ''}</p>{missing && <p>Missing: {missing}.{selectedRule?.enabled && !reached ? ` ${STILL_SENDS}` : ''}</p>}</> : <><p>{summaryIsNonMetered ? `Not applicable to ${billingClassWord(summary.scope.intended_class).toLowerCase()} work.` : 'Unavailable for this billing class.'}</p><p>UTC {summary.window_start} to {summary.window_end} · as of {summary.as_of}</p></>}</div>}
  </div>;
}
