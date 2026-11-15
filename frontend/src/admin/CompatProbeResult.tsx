import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import type { CompatProbeReport } from '../bridge/generated/providers.gen';
import { CompatDialectTable } from './CompatDialectTable';
import { CompatProbeAttempts } from './CompatProbeAttempts';
import { adminTime } from './adminTime';
import { PROBE_STEP_WORDS, dollars, hostCauseWords } from './compatHostWords';

export function CompatProbeResult({ report }: { readonly report: CompatProbeReport }) {
  const a = report.account;
  const running = report.save_state === 'queued' || report.save_state === 'running';
  const saveCause = report.save_cause === 'account_probe_target_changed' ? 'The account, payer, credential source or host changed during the probe.'
    : report.save_cause === 'account_probe_target_removed' || report.save_cause === 'account_not_found' ? 'The original account or route was removed during the probe.'
      : report.save_cause === 'account_probe_dialect_changed' ? 'Host dialect settings were edited during the probe; those edits were preserved.'
        : report.save_cause === 'account_readback_unavailable' ? 'Settings were saved, but refreshing the account view failed.'
          : report.save_cause === 'outcome_not_retained' ? 'Temporary outcome history is no longer available.' : report.save_cause;
  const lines: readonly (readonly [string, string | undefined])[] = a ? [
    ['Remaining credit', dollars(a.limit_remaining)], ['Used today', dollars(a.usage_daily)], ['Used this week', dollars(a.usage_weekly)],
    ['Used this month', dollars(a.usage_monthly)], ['Free tier', a.is_free_tier === undefined ? undefined : a.is_free_tier ? 'Yes' : 'No'],
  ] : [];
  return <div className="compatHost__probeResult" aria-label="Probe result">
    <p className="providerAccounts__meta" role="status">{report.save_state === 'saved'
      ? `Probe observations saved in settings revision ${report.saved_revision}.`
      : report.save_state === 'queued' ? 'This probe command is queued. No chat dispatch is reported yet.'
        : report.save_state === 'running' ? 'This probe command is still owned by the host. Request/accounting progress appears below; settings are not confirmed saved.'
      : report.save_state === 'pending'
        ? 'The probe ran. Saving its observations is awaiting reconciliation; they are not confirmed saved.'
        : report.save_state === 'unavailable' ? 'The final save status of this earlier probe is unavailable.'
          : 'This command ended without saving probe observations. Request evidence below shows what actually ran; no extra probe was run to repair it.'}
      {!running && !report.complete && ' Command execution was interrupted; any completed provider observations remain shown below.'}
      {report.complete && !report.steps_succeeded && ' Probe execution finished, but some steps failed.'}
      {saveCause && ` ${saveCause}`}
    </p>
    <p className="providerAccounts__meta">Account {report.account_id}; route {report.route_instance_id}{report.billing_lane_id ? `; payer ${report.billing_lane_id}` : ''}.</p>
    <p className="providerAccounts__meta">{running ? 'Probing' : 'Probe target:'} {report.host || 'host not resolved yet'} with {report.model}; {report.steps.some((step) => step.name === 'model_listing' && step.ok)
      ? `${report.model_count} ${report.model_count === 1 ? 'model' : 'models'} listed` : running ? 'step results pending' : 'model listing unavailable'}.</p>
    <ol className="compatHost__steps">{report.steps.map((step) => <li key={step.name}>
      <StatusIndicator state={stateFor(step.ok ? 'completed' : 'failed')} showWord={false} />
      <strong>{PROBE_STEP_WORDS[step.name] ?? step.name}</strong> <span>{step.ok ? 'worked' : 'failed'}</span>
      {step.cause && <span className="providerAccounts__cause"> {hostCauseWords(step.cause)}</span>}
      <span className="providerAccounts__meta"> {step.duration_ms} ms</span>
    </li>)}</ol>
    <CompatProbeAttempts attempts={report.attempts ?? []} />
    {report.dialect.length > 0 && <CompatDialectTable dialect={report.dialect} caption={report.save_state === 'saved' ? 'Saved dialect after this probe' : 'Proposed dialect (not confirmed saved)'} />}
    {a && <section aria-label="Host account state">
      <dl className="compatHost__facts">{lines.filter(([, v]) => v !== undefined).map(([k, v]) => <div key={k}><dt>{k}</dt><dd>{v}</dd></div>)}
        <div><dt>Observed</dt><dd>{adminTime(a.observed_at)}</dd></div></dl>
      <p className="providerAccounts__meta">Account state is information only; it never blocks a request.</p>
    </section>}
  </div>;
}
