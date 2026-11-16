import { useEffect, useMemo, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { requestLimitScopeKey } from '../bridge/configClient';
import type { ConfigView, RequestTarget, TimeLimitRule, TimePolicySummary } from '../bridge/configClient';
import { adminErrorText } from './adminErrorText';
import { requestTargetScope } from './requestTargetWords';
import { CeilingPeriodField, MeasuredPeriod, periodField } from './CeilingPeriodField';
import { repeatsText } from '../control-plane/ceilingPeriod';

interface Draft { policyId: string; enabled: boolean; milliseconds: string; windowStart: string; windowEnd: string; period: string }
interface Props {
  readonly client: HostClient; readonly config: ConfigView; readonly target?: RequestTarget;
  readonly rules: readonly TimeLimitRule[]; readonly reload: () => Promise<void>;
  readonly onError: (message: string | null) => void; readonly onStatus: (message: string | null) => void;
}
const inputDate = (value: string): string => {
  const date = new Date(value); return Number.isNaN(date.valueOf()) ? '' : date.toISOString().slice(0, 19);
};
const utcDate = (value: string): string | null => {
  const match = /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2})(?::(\d{2}))?$/.exec(value);
  if (!match) return null;
  const date = new Date(`${match[1]}:${match[2] ?? '00'}Z`);
  return Number.isNaN(date.valueOf()) ? null : date.toISOString();
};
const defaultWindow = () => {
  const now = new Date(); const start = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate()));
  return { windowStart: inputDate(start.toISOString()), windowEnd: inputDate(new Date(start.valueOf() + 86_400_000).toISOString()) };
};
const draftFor = (rule?: TimeLimitRule): Draft => rule ? {
  policyId: rule.policy_id, enabled: rule.enabled, milliseconds: String(rule.limit_milliseconds),
  windowStart: inputDate(rule.window_start), windowEnd: inputDate(rule.window_end), period: rule.period ?? '',
} : { policyId: crypto.randomUUID(), enabled: false, milliseconds: '0', ...defaultWindow(), period: '' };
const errorText = (error: unknown) => adminErrorText(error, 'The elapsed-time policy host reply was unavailable.');
const durationLabel = (milliseconds: number) => {
	if (milliseconds > 0 && milliseconds < 1000) return `${milliseconds / 1000}s`;
  const seconds = Math.floor(milliseconds / 1000); const hours = Math.floor(seconds / 3600); const minutes = Math.floor((seconds % 3600) / 60); const remainder = seconds % 60;
  return `${hours}h ${minutes}m ${remainder}s`;
};

export function TimePolicyPanel({ client, config, target, rules, reload, onError, onStatus }: Props) {
  const [selected, setSelected] = useState('new');
  const [draft, setDraft] = useState<Draft>(() => draftFor());
  const [saved, setSaved] = useState<Draft>(() => draftFor());
  const [busy, setBusy] = useState(false);
  const [summary, setSummary] = useState<TimePolicySummary | null>(null);
  const [meterBusy, setMeterBusy] = useState(false);
  const selectedRule = useMemo(() => rules.find((item) => item.policy_id === selected), [rules, selected]);
  const dirty = JSON.stringify(draft) !== JSON.stringify(saved);
  const targetKey = target ? requestLimitScopeKey(target.scope) : '';

  useEffect(() => {
    const id = rules.some((item) => item.policy_id === selected) ? selected : (rules[0]?.policy_id ?? 'new');
    setSelected(id);
    const next = draftFor(rules.find((item) => item.policy_id === id)); setDraft(next); setSaved(next); setSummary(null);
  }, [targetKey, rules]);

  const chooseRule = (id: string) => {
    setSelected(id); const next = draftFor(rules.find((item) => item.policy_id === id)); setDraft(next); setSaved(next); setSummary(null); onError(null); onStatus(null);
  };
  const update = (patch: Partial<Draft>) => { setDraft((value) => ({ ...value, ...patch })); setSummary(null); onError(null); onStatus(null); };
  const save = async () => {
    if (!target) return;
    const limit = Number(draft.milliseconds); const start = utcDate(draft.windowStart); const end = utcDate(draft.windowEnd);
    if (draft.milliseconds.trim() === '' || !Number.isSafeInteger(limit) || limit < 0) { onError('Enter an elapsed limit of zero or more seconds.'); return; }
    if (!start || !end || Date.parse(end) <= Date.parse(start)) { onError('Enter an explicit UTC period with end after start.'); return; }
    setBusy(true); onError(null);
    try {
      const receipt = await client.applyConfig({ expected_revision: config.revision, patch: { time_limit: { policy_id: draft.policyId, scope: selectedRule?.scope ?? target.scope, enabled: draft.enabled, limit_milliseconds: limit, window_start: start, window_end: end, ...periodField(draft.period) } } });
      if (receipt.outcome !== 'applied') { onError(`${receipt.error_code ?? receipt.outcome}: ${receipt.message}`); onStatus('Your draft is still here.'); return; }
      const consumerMessage = receipt.consumer_errors.join('; ');
      await reload(); setSelected(draft.policyId); onStatus('Saved.');
      if (consumerMessage) onError(`Saved setting is authoritative, but a consumer reported: ${consumerMessage}`);
    } catch (error) { onError(errorText(error)); }
    finally { setBusy(false); }
  };
  const refresh = async () => {
    if (!target || !selectedRule) { onError('Save an elapsed-time window before refreshing its measurement.'); return; }
    setMeterBusy(true); onError(null);
    try {
      const result = await client.timePolicySummary({ scope: selectedRule.scope, window_start: selectedRule.window_start, window_end: selectedRule.window_end, ...periodField(selectedRule.period) });
      setSummary(result); onStatus('Observed elapsed-time lower bound refreshed.');
    } catch (error) { setSummary(null); onError(errorText(error)); }
    finally { setMeterBusy(false); }
  };

  return <div className="requestPolicy__time">
    {rules.length > 0 && <label className="requestPolicy__field"><span>Saved elapsed-time window</span><select value={selected} onChange={(event) => chooseRule(event.target.value)} disabled={busy || meterBusy}>
      {rules.map((rule) => <option key={rule.policy_id} value={rule.policy_id}>{inputDate(rule.window_start).replace('T', ' ')} UTC · {repeatsText(rule.period)} · {rule.enabled ? 'enabled' : 'disabled'}</option>)}
      <option value="new">Add another window</option>
    </select></label>}
    {!selectedRule && <p className="requestPolicy__muted">No elapsed-time ceiling is saved for this exact route and model. New rules start disabled.</p>}
    {target && <p className="requestPolicy__scope">{requestTargetScope(target)}</p>}
    <div className="requestPolicy__form">
      <label className="requestPolicy__field requestPolicy__check"><input type="checkbox" checked={draft.enabled} onChange={(event) => update({ enabled: event.target.checked })} disabled={busy || !target} /> Enabled</label>
      <label className="requestPolicy__field"><span>Elapsed limit (seconds)</span><input type="number" min="0" step="0.001" value={draft.milliseconds === '' ? '' : Number(draft.milliseconds) / 1000} onChange={(event) => update({ milliseconds: event.target.value === '' ? '' : String(Math.round(Number(event.target.value) * 1000)) })} disabled={busy || !target} /></label>
      <label className="requestPolicy__field"><span>UTC start</span><input type="datetime-local" step="1" value={draft.windowStart} onChange={(event) => update({ windowStart: event.target.value })} disabled={busy || !target} /></label>
      <label className="requestPolicy__field"><span>UTC end</span><input type="datetime-local" step="1" value={draft.windowEnd} onChange={(event) => update({ windowEnd: event.target.value })} disabled={busy || !target} /></label>
      <CeilingPeriodField value={draft.period} onChange={(period) => update({ period })} disabled={busy || !target} />
    </div>
    <div className="requestPolicy__actions"><button type="button" onClick={() => void save()} disabled={busy || !target || !dirty}>Save elapsed-time limit</button><button type="button" onClick={() => void refresh()} disabled={busy || meterBusy || !selectedRule}>Refresh elapsed time</button></div>
    {selectedRule && dirty && <p className="requestPolicy__saved">Saved: {selectedRule.enabled ? 'enabled' : 'disabled'}, {durationLabel(selectedRule.limit_milliseconds)}, {repeatsText(selectedRule.period)}, {inputDate(selectedRule.window_start).replace('T', ' ')} UTC to {inputDate(selectedRule.window_end).replace('T', ' ')} UTC.</p>}
    {summary && <div className="requestPolicy__counts"><h3>Observed elapsed-time measurement</h3><p>{summary.warn_only ? 'On this lane, reaching the limit warns and work goes on.' : 'On this lane, reaching the limit stops new work.'}</p><dl><div><dt>Elapsed lower bound</dt><dd>{durationLabel(summary.elapsed_milliseconds)}</dd></div><MeasuredPeriod summary={summary} /><div><dt>Coverage</dt><dd>{summary.complete ? 'Complete' : 'Incomplete'}</dd></div><div><dt>Intervals counted</dt><dd>{summary.qualified_intervals}</dd></div><div><dt>Intervals still running</dt><dd>{summary.open_intervals}</dd></div></dl><p>UTC {summary.window_start} to {summary.window_end} · as of {summary.as_of} · {summary.scanned_attempts} attempts checked{summary.has_more ? ' · more are still to be checked' : ''}</p>{summary.gaps.length > 0 && <p>{summary.gaps.reduce((total, gap) => total + gap.attempt_count, 0)} attempt(s) could not be timed, so the total may be low.</p>}</div>}
  </div>;
}
