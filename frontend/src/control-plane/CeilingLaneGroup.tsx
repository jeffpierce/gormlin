import { useState, type ReactNode } from 'react';
import type { AlertCeiling } from '../bridge/generated/alerts.gen';
import { compareMoneyDecimals, isFiniteMoneyDecimal } from '../bridge/moneyDecimal';
import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import { billingClassWord } from '../admin/requestTargetWords';

/**
 * The ceilings table groups its per-model rows under the lane that pays for them (account and billing lane).
 * A ceiling is saved per model, so a group is only a heading: it counts the ceilings its models have and how many
 * are reached, and never states a ceiling of its own.
 */
interface CeilingLane { readonly key: string; readonly name: string; readonly detail: string; readonly ceilings: readonly AlertCeiling[]; readonly rules: number; readonly reached: number; readonly stops: number }

const moneyEntries = (c: AlertCeiling) => c.money_ceilings?.length ? c.money_ceilings : c.money_rule ? [{ rule: c.money_rule, summary: c.money_summary }] : [];

// Reached: the host's measurement of the row's own rule is at or past its limit, as each row shows it. A reached
// elapsed-time ceiling on a lane the host marks warn-only is reached but stops nothing.
const reachedOf = (c: AlertCeiling): { readonly reached: number; readonly stops: number } => {
  const request = c.rule?.enabled && c.summary?.completeness === 'complete' && c.summary.occupied >= c.rule.request_limit ? 1 : 0;
  const time = c.time_rule?.enabled && c.time_summary && c.time_summary.elapsed_milliseconds >= c.time_rule.limit_milliseconds ? 1 : 0;
  const money = moneyEntries(c).filter(({ rule, summary }) => rule.enabled && summary && isFiniteMoneyDecimal(summary.valued_subtotal) && isFiniteMoneyDecimal(rule.limit_amount) && compareMoneyDecimals(summary.valued_subtotal, rule.limit_amount) >= 0).length;
  const timeStops = time && !c.time_summary?.warn_only ? 1 : 0;
  return { reached: request + time + money, stops: request + timeStops + money };
};

const ruleCount = (c: AlertCeiling): number => (c.rule ? 1 : 0) + (c.time_rule ? 1 : 0) + moneyEntries(c).length;

/** The host's ceilings, grouped by lane in the order the host lists them. */
export function ceilingLanes(ceilings: readonly AlertCeiling[]): readonly CeilingLane[] {
  const lanes = new Map<string, { name: string; detail: string; ceilings: AlertCeiling[] }>();
  for (const ceiling of ceilings) {
    const scope = ceiling.target.scope;
    const key = JSON.stringify([scope.account_id, scope.billing_lane_id, scope.intended_class]);
    const lane = lanes.get(key) ?? { name: ceiling.target.account_label || scope.account_id, detail: billingClassWord(scope.intended_class), ceilings: [] };
    lane.ceilings.push(ceiling);
    lanes.set(key, lane);
  }
  return [...lanes].map(([key, lane]) => ({ key, ...lane, rules: lane.ceilings.reduce((n, c) => n + ruleCount(c), 0),
    reached: lane.ceilings.reduce((n, c) => n + reachedOf(c).reached, 0), stops: lane.ceilings.reduce((n, c) => n + reachedOf(c).stops, 0) }));
}

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`;

/** What a lane's heading says: how many ceilings its models have, on how many models, and how many are reached. */
export function laneSummaryText(lane: CeilingLane): string {
  const models = plural(lane.ceilings.length, 'model');
  const set = lane.rules === 0 ? `No ceiling on its ${models}` : `${plural(lane.rules, 'ceiling')} on ${models}`;
  return lane.reached > 0 ? `${set} · ${lane.reached} reached` : set;
}

/** One lane: a heading row that opens to its models' rows. A lane with a reached ceiling starts open so that row is in view. */
function LaneGroup({ lane, renderRow }: { readonly lane: CeilingLane; readonly renderRow: (ceiling: AlertCeiling) => ReactNode }) {
  const [chosen, setChosen] = useState<boolean | null>(null);
  const open = chosen ?? lane.reached > 0;
  const rowsId = `ceiling-lane-${encodeURIComponent(lane.key).replace(/%/g, '')}`;
  return <>
    <div className="alertsCeilings__ceilingRow alertsCeilings__laneGroup" role="row">
      <span className="alertsCeilings__lane" role="rowheader">
        <button type="button" className="alertsCeilings__laneToggle" aria-expanded={open} aria-controls={rowsId} onClick={() => setChosen(!open)}>
          <span className="alertsCeilings__laneChevron" aria-hidden="true">{open ? '▾' : '▸'}</span>
          {lane.reached > 0 && <StatusIndicator className="alertsCeilings__laneMark" state={stateFor(lane.stops > 0 ? 'failed' : 'holding')} showWord={false} />}
          <span><strong>{lane.name}</strong>{lane.detail && <small>{lane.detail}</small>}</span>
        </button>
      </span>
      <span className="alertsCeilings__laneCount" role="cell">{laneSummaryText(lane)}</span>
    </div>
    <div id={rowsId} role="rowgroup" hidden={!open}>{open && lane.ceilings.map(renderRow)}</div>
  </>;
}

export function CeilingLaneGroups({ ceilings, renderRow }: { readonly ceilings: readonly AlertCeiling[]; readonly renderRow: (ceiling: AlertCeiling) => ReactNode }) {
  return <>{ceilingLanes(ceilings).map((lane) => <LaneGroup key={lane.key} lane={lane} renderRow={renderRow} />)}</>;
}
