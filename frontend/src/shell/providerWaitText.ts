import type { ProviderRouteWait } from '../bridge/generated/globalWork.gen';

/** Spoken/visible duration: "45 s", "3 min 05 s", "2 h 10 min". */
export function waitDuration(ms: number): string {
  const seconds = Math.max(0, Math.ceil(ms / 1000));
  if (seconds < 60) return `${seconds} s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes} min ${String(seconds % 60).padStart(2, '0')} s`;
  return `${Math.floor(minutes / 60)} h ${String(minutes % 60).padStart(2, '0')} min`;
}

/** What the provider actually reported; never a guessed cause. */
export function providerWaitCause(wait: ProviderRouteWait): string {
  const status = wait.provider_status ? `HTTP ${wait.provider_status}` : 'a failure';
  switch (wait.provider_cause) {
    case 'qualified_temporary_rate_limit': return `${status} (rate limit)`;
    case 'typed_rate_limit': return wait.provider_status === 200 ? 'HTTP 200 with an in-stream rate limit' : `${status} (rate limit)`;
    case 'gemini_in_band_server_error': return 'HTTP 200 with an in-stream provider server error';
    case 'unconfirmed_429': return `${status} (too many requests; the provider did not name the limit)`;
    case 'server_error': return wait.provider_status === 529 ? `${status} (provider overloaded)` : `${status} (provider server error)`;
    default: return status;
  }
}

/** Why the wait is this long: the provider's Retry-After or Gormlin's backoff. */
export function providerWaitSource(wait: ProviderRouteWait): string {
  const hint = wait.retry_after_ms;
  if (wait.delay_source === 'retry_after' && hint !== undefined) return `The provider requested a wait of ${waitDuration(hint)}.`;
  if (wait.delay_source === 'backoff') {
    return hint !== undefined
      ? `Gormlin's backoff after repeated failures is longer than the provider's requested wait (${waitDuration(hint)}).`
      : 'The provider sent no retry delay; this is Gormlin\'s backoff (1 s doubling to 30 s).';
  }
  return 'The wait source was not reported.';
}

/** One complete sentence set for a live provider wait at time `now`. */
export function providerWaitText(wait: ProviderRouteWait, routeName: string | undefined, now: number): { headline: string; spoken: string; detail: string } {
  const until = Date.parse(wait.until);
  const remaining = until - now;
  const resumeAt = new Date(until).toLocaleTimeString();
  const route = routeName ?? `route ${wait.route_instance_id}`;
  const queue = wait.queue_depth > 1 ? ` ${wait.queue_depth - 1} other request(s) on this account were already waiting.` : '';
  if (wait.reason === 'account_pace') {
    return { headline: `Queued for ${route}: ${remaining > 0 ? `next request slot in ${waitDuration(remaining)}` : 'starting now'}.`,
      spoken: `Queued for ${route}: next request slot at ${resumeAt}.`,
      detail: `Requests on one account start at least 250 ms apart.${queue}` };
  }
  const cause = `Waiting for ${route}: it returned ${providerWaitCause(wait)}.`;
  return { spoken: `${cause} Next request at ${resumeAt}.`,
    headline: `${cause} ${remaining > 0 ? `Next request in ${waitDuration(remaining)}` : 'Resuming now'} (at ${resumeAt}).`,
    detail: `${providerWaitSource(wait)}${queue} Nothing already sent is resent; Stop cancels this wait.` };
}
