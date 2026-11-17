import type { ProviderRouteWait } from '../bridge/generated/globalWork.gen';
import { providerWaitCause } from '../shell/providerWaitText';

/** Pace waits shorter than this are ordinary request spacing, not news. */
const paceMarkerMs = 2_000;

export type RosterRouteName = (accountId: string, routeId: string) => string | undefined;

/** A child's provider wait as its parent's roster shows it: the route, the
 * provider evidence that set the wait and the host's current resume time.
 * The roster reads again when the host pushes a jobs or global-work change, so an ended or extended wait is replaced. */
export function workerRosterWaitText(wait: ProviderRouteWait | undefined, routeName?: RosterRouteName): string | undefined {
  if (!wait) return undefined;
  const until = Date.parse(wait.until);
  if (wait.reason === 'account_pace' && until - Date.parse(wait.waiting_since) < paceMarkerMs) return undefined;
  const route = routeName?.(wait.account_id, wait.route_instance_id) ?? `route ${wait.route_instance_id}`;
  const resumes = new Date(until).toLocaleTimeString();
  if (wait.reason === 'account_pace') return `Queued for ${route}: next request slot at ${resumes}`;
  return `Waiting for ${route}: ${providerWaitCause(wait)}, resumes ${resumes}`;
}
