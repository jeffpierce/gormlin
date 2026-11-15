import { useEffect, useState } from 'react';
import type { CompatProbeAttempt } from '../bridge/generated/providers.gen';
import { hostCauseWords } from './compatHostWords';

const count = (value: number | null | undefined): string => value == null ? 'unknown' : value.toLocaleString();
const accountingWords: Readonly<Record<string, string>> = {
  recorded: 'Recorded in shared usage', held: 'Held before sending', failed: 'Usage recording failed',
  admitting: 'Waiting for usage admission', admitted: 'Usage recording is unfinished',
  capturing: 'Capturing observed usage; writer completion pending', captured: 'Usage observed; final recording pending',
  settling: 'Final usage recording is pending', uncertain: 'Usage durability is uncertain; the write may have occurred',
  not_configured: 'Usage recording was not configured',
};

export function CompatProbeAttempts({ attempts }: { readonly attempts: readonly CompatProbeAttempt[] }) {
  const latest = attempts[attempts.length - 1];
  const phase = latest?.accounting_state;
  // Capture callbacks alternate these two states for every usage chunk. Their
  // announcement is deliberately identical and excludes counters/timings.
  const phaseWords = phase === 'capturing' || phase === 'captured' ? 'Usage capture is in progress'
    : phase ? accountingWords[phase] ?? phase : '';
  const waiting = phase === 'capturing' || phase === 'captured' || phase === 'settling';
  const nextAnnouncement = latest ? `Request ${latest.ordinal}. ${phaseWords}.`
    + (waiting ? ' The command remains owned until accounting finishes; filesystem waits have no fixed return time.' : '')
    + (latest.accounting_cause ? ` ${hostCauseWords(latest.accounting_cause)}.` : '')
    + (latest.accounting_budget_exceeded ? ' The accounting wait budget was exceeded.' : '') : '';
  const [announcement, setAnnouncement] = useState('');
  // Keep the region mounted and populate after render, including on remount.
  useEffect(() => { setAnnouncement(nextAnnouncement); }, [nextAnnouncement]);
  return <>
    <span className="gormlin-visually-hidden" role="status" aria-live="polite" aria-atomic="true">{announcement}</span>
    {attempts.length > 0 && <section aria-label="Probe chat requests">
      <p className="providerAccounts__meta">Requests are accounted separately; recording status is shown below. Repeated usage chunks are cumulative, not extra requests.</p>
      <ol className="compatHost__steps">{attempts.map((attempt) => <li key={attempt.attempt_id}>
        <strong>Request {attempt.ordinal}</strong> <span>{attempt.token_limit_param}; {attempt.dispatched ? `dispatch started${attempt.http_status ? `, HTTP ${attempt.http_status}` : ', no HTTP response'}` : 'not dispatched'}.</span>
        <p className="providerAccounts__meta">{attempt.valid_chunks} valid stream chunks; {attempt.usage_chunks} numeric usage observations.
          {attempt.stream_complete ? ' Stream completed.' : ` Stream incomplete${attempt.terminal ? `; observed ${attempt.terminal}` : '; terminal not observed'}.`}
          {attempt.provider_error && ' The response reported a provider error.'}
          {attempt.cause && ` ${hostCauseWords(attempt.cause)}.`}</p>
        <p className="providerAccounts__meta">Input: {count(attempt.counters.input_tokens)}; output: {count(attempt.counters.output_tokens)}; total: {count(attempt.counters.total_tokens)}.
          {!attempt.usage_complete && ' These are retained numeric observations, not qualified final totals. A later partial or unavailable field does not erase earlier evidence.'}</p>
        <p className="providerAccounts__meta">{accountingWords[attempt.accounting_state] ?? attempt.accounting_state}.
          {attempt.accounting_cause && ` ${hostCauseWords(attempt.accounting_cause)}. No request was repeated to repair accounting.`}</p>
        {(attempt.accounting_state === 'capturing' || attempt.accounting_state === 'settling') && <p className="providerAccounts__meta">The host retains this command until the writer returns. Filesystem waits cannot be interrupted here; there is no five-second completion guarantee.</p>}
        {attempt.accounting_budget_exceeded && <p className="providerAccounts__meta">Accounting exceeded its cooperative wait budget; {attempt.accounting_wait_ms} ms of writer waits have returned. This does not change the provider outcome.</p>}
        <p className="providerAccounts__meta">{attempt.tool_result === 'accepted_request'
          ? 'This model accepted a request containing tools; this does not establish tool support for other models.'
          : attempt.tool_result === 'rejected_parameter' ? 'This model request was rejected with the tools parameter named.'
            : 'Tool capability remains unknown for this model.'}</p>
        {(attempt.rejection_code || attempt.rejection_param) && <p className="providerAccounts__meta">Provider code: {attempt.rejection_code || 'unreported'}; parameter: {attempt.rejection_param || 'unreported'}.</p>}
        <p className="providerAccounts__meta">Usage attempt {attempt.attempt_id}{attempt.provider_request_id ? `; provider request ${attempt.provider_request_id}` : ''}.</p>
      </li>)}</ol>
    </section>}
  </>;
}
