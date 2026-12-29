import type { ProviderTopologyObservation } from '../admin/providerTopologyObservation';
import type { RouteModelChoice } from '../bridge/routeModelChoiceClient';
import type { UsageSummaryView } from '../usage/usageClient';
import { costGapText, kindGaps, settledGaps } from '../usage/costGapText';
import type { SelectedBindingLaneHint } from './usageLanePresentation';

/* Values for the usage strip. The project lead, 2026-11-05: "why are we showing blank context ever". Every
 * field is a value or a word with its reason; none is a bare dash. Cost text is "<face>; <detail>":
 * the strip and the Board show the part before ";", the tooltip and the Board note the rest. */

/** Today's totals: zero when there was no usage, so the face reads "↑0 ↓0", not a dash. */
export function todayCounts(reply: UsageSummaryView | null): { readonly input?: number; readonly output?: number } {
  if (!reply) return {};
  const counters = reply.totals.counters;
  return { input: counters.input_tokens ?? 0, output: counters.output_tokens ?? 0 };
}

/** Before any totals exist the Today block is not drawn, so there is no fallback word. */
export function todayFallback(_ready: boolean, _reply: UsageSummaryView | null, _error: string | null | undefined): string | undefined {
  return undefined;
}

/** A readable amount: cents from $0.01 up, two significant figures below ("$0.0021"). */
function money(currency: string | undefined, amount: string): string {
  const value = Number(amount);
  const shown = !Number.isFinite(value) ? amount : value >= 0.01 || value === 0 ? value.toFixed(2) : String(Number(value.toPrecision(2)));
  return `${currency === 'USD' ? '$' : ''}${shown}${currency && currency !== 'USD' ? ` ${currency}` : ''}`;
}

/** Lane classes used today, from the reply's lane groups and the configured billing lanes. */
function laneClassesUsed(reply: UsageSummaryView, topology: ProviderTopologyObservation | undefined): Set<string> {
  const lanes = topology?.view?.billing_lanes ?? [];
  const used = new Set<string>();
  for (const group of reply.lanes) {
    if (group.totals.attempts > 0) used.add(lanes.find((lane) => lane.billing_lane_id === group.id)?.intended_class ?? 'unknown');
  }
  return used;
}

/** Why today's metered spend is more than the known amount, in words; '' when it is not. A request that
 * still runs is no reason: its cost comes when it ends. */
export function todayCostGap(reply: UsageSummaryView | null): string {
  return (reply?.window_valuation?.estimated_api_cost?.unpriced_attempts ?? 0) > 0
    ? costGapText(settledGaps(kindGaps(reply?.window_valuation, 'estimated_api_cost'))) : '';
}

/** Today's spend. Metered spend is "~$x … API estimate", or "at least $x" when some of it is not known; no metered spend is "$0.00";
 * subscription-only usage is "subscription"; "unpriced" only when a metered request really has no price. */
export function todayCost(ready: boolean, reply: UsageSummaryView | null, error: string | null | undefined,
  topology: ProviderTopologyObservation | undefined): string {
  // Before the first reply there is no spend to show: no words (the strip leaves the Today block out).
  if (!reply) return '';
  const valuation = reply.window_valuation;
  const metered = valuation?.estimated_api_cost;
  const equivalent = valuation?.api_equivalent;
  const subscription = (equivalent?.attempt_count ?? 0) > 0
    ? `subscription usage would be ~${money(equivalent?.currency, equivalent?.valued_subtotal ?? '0')} at API prices` : '';
  if (metered && metered.attempt_count > 0) {
    if (metered.valued_attempts > 0) {
      const base = `${todayCostGap(reply) ? 'at least ' : '~'}${metered.currency === 'USD' ? '$' : ''}${metered.valued_subtotal} ${metered.currency || 'currency unavailable'} API estimate`;
      return [base, subscription].filter(Boolean).join('; ');
    }
    const reasons = costGapText(kindGaps(valuation, 'estimated_api_cost'));
    return `unpriced; ${metered.attempt_count} metered request${metered.attempt_count === 1 ? '' : 's'} today ha${metered.attempt_count === 1 ? 's' : 've'} no known cost${reasons ? ` (${reasons})` : ''}`;
  }
  if (!valuation && reply.totals.attempts > 0) {
    const classes = laneClassesUsed(reply, topology);
    if ([...classes].every((kind) => kind === 'subscription')) return 'subscription; today’s usage was on subscription lanes, so there is no metered spend';
    return `unpriced; today’s usage could not be priced (${reply.window_valuation_reason ?? 'valuation unavailable'})`;
  }
  if (subscription) return `subscription; no metered spend today, ${subscription}`;
  return '$0.00; no metered spend today';
}

/** The payer lane of the selected chat, or why there is none ("no lane" on the face). */
export function selectedLane(topology: ProviderTopologyObservation | undefined, choice: RouteModelChoice | undefined,
  hint: SelectedBindingLaneHint | undefined): { readonly hint?: SelectedBindingLaneHint; readonly reason?: string } {
  if (hint?.intendedClass) return { hint };
  if (!choice) return { reason: 'No model is chosen for this chat yet, so no payer lane applies.' };
  if (choice.pool_id && !choice.account_id) return { reason: 'A route pool is chosen: each message is billed to the lane of the member it uses.' };
  const view = topology?.view;
  if (!view) return { reason: 'The provider setup is still being read.' };
  if (topology?.stale || view.runtime_state !== 'active') return { reason: `The provider setup is being refreshed (${view.runtime_state}${topology?.stale ? ', stale' : ''}).` };
  if (!view.billing_lanes.some((lane) => lane.billing_lane_id === choice.billing_lane_id)) return { reason: 'The selected model’s billing lane is not in the current provider setup.' };
  return { reason: 'The selected account or route is disabled or no longer matches the current provider setup.' };
}
