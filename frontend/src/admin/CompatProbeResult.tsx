import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import type { CompatProbeReport } from '../bridge/generated/providers.gen';
import { CompatDialectTable } from './CompatDialectTable';
import { adminTime } from './adminTime';
import { PROBE_STEP_WORDS, dollars, hostCauseWords } from './compatHostWords';

export function CompatProbeResult({ report }: { readonly report: CompatProbeReport }) {
  const a = report.account;
  const lines: readonly (readonly [string, string | undefined])[] = a ? [
    ['Remaining credit', dollars(a.limit_remaining)], ['Used today', dollars(a.usage_daily)], ['Used this week', dollars(a.usage_weekly)],
    ['Used this month', dollars(a.usage_monthly)], ['Free tier', a.is_free_tier === undefined ? undefined : a.is_free_tier ? 'Yes' : 'No'],
  ] : [];
  return <div className="compatHost__probeResult" aria-label="Probe result">
    <p className="providerAccounts__meta">Probed {report.host} with {report.model}; {report.model_count} {report.model_count === 1 ? 'model' : 'models'} listed.</p>
    <ol className="compatHost__steps">{report.steps.map((step) => <li key={step.name}>
      <StatusIndicator state={stateFor(step.ok ? 'completed' : 'failed')} showWord={false} />
      <strong>{PROBE_STEP_WORDS[step.name] ?? step.name}</strong> <span>{step.ok ? 'worked' : 'failed'}</span>
      {step.cause && <span className="providerAccounts__cause"> {hostCauseWords(step.cause)}</span>}
      <span className="providerAccounts__meta"> {step.duration_ms} ms</span>
    </li>)}</ol>
    <CompatDialectTable dialect={report.dialect} caption="Dialect after this probe" />
    {a && <section aria-label="Host account state">
      <dl className="compatHost__facts">{lines.filter(([, v]) => v !== undefined).map(([k, v]) => <div key={k}><dt>{k}</dt><dd>{v}</dd></div>)}
        <div><dt>Observed</dt><dd>{adminTime(a.observed_at)}</dd></div></dl>
      <p className="providerAccounts__meta">Account state is information only; it never blocks a request.</p>
    </section>}
  </div>;
}
