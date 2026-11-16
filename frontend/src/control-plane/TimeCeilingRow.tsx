import type { AlertCeiling } from '../bridge/generated/alerts.gen';
import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import { ceilingLaneText, ceilingWindowText } from './MoneyCeilingRow';
import { LANE_FILL, durationText, periodLabel, withPeriod } from './ceilingPeriod';

/** What reaching the limit does, as the host decided it for this lane (the summary's warn_only): a local lane warns; every other lane stops new work. */
const WARN_ONLY = 'Warn only. Nothing is being billed, so a hard stop costs you more than it saves.';
const WARNED = 'Reached. Work goes on, since nothing is billed.';
const STOP_AND_PARK = 'Stop dispatching new tasks, park the DAG as a hold.';
const STOPPED = 'Reached; new work is stopped and held on the Board.';

const percent = (ceiling: AlertCeiling): number | undefined => {
  const rule = ceiling.time_rule, summary = ceiling.time_summary;
  if (!rule?.enabled || !summary || rule.limit_milliseconds < 0 || summary.elapsed_milliseconds < 0) return undefined;
  if (rule.limit_milliseconds === 0) return 100;
  return Math.min(100, Math.max(0, summary.elapsed_milliseconds / rule.limit_milliseconds * 100));
};

export function TimeCeilingRow({ ceiling }: { readonly ceiling: AlertCeiling }) {
  const rule = ceiling.time_rule, summary = ceiling.time_summary, value = percent(ceiling), target = ceiling.target;
  const used = summary ? `${summary.complete ? '' : 'at least '}${durationText(summary.elapsed_milliseconds)}` : 'no elapsed-time summary';
  const reached = value !== undefined && value >= 100;
  const warnOnly = summary?.warn_only === true;
  // A warn-only lane that reached its limit is a warning (amber), not a stop (red).
  const state = value === undefined || (summary !== undefined && !summary.complete && !reached) ? 'no-data' : reached ? (warnOnly ? 'holding' : 'failed') : value! >= 80 ? 'holding' : 'healthy';
  const limit = rule ? rule.enabled ? withPeriod(durationText(rule.limit_milliseconds), rule.period) : 'disabled' : 'no rule';
  const reason = ceiling.time_reason || (warnOnly ? (reached ? WARNED : WARN_ONLY) : (reached ? STOPPED : STOP_AND_PARK));
  return <div className="alertsCeilings__ceilingRow" role="row">
    <span className="alertsCeilings__lane" role="rowheader"><StatusIndicator className="alertsCeilings__laneMark" state={stateFor(state)} showWord={false} /><span><strong>{target.label || target.model}</strong><small>{ceilingLaneText(target, 'Elapsed time')}</small></span></span>
    <span className="alertsCeilings__unit" role="cell">elapsed time / {periodLabel(rule?.period) ?? 'window'}</span>
    <span className="alertsCeilings__limitCell" role="cell"><span className="alertsCeilings__limit">{limit}</span></span>
    <span className="alertsCeilings__used" role="cell">{value === undefined ? <span className="alertsCeilings__unknownValue">{used}</span> : <><span className={`alertsCeilings__track ${LANE_FILL[target.scope.intended_class] ?? ''}`} role="progressbar" aria-label={`Elapsed-time ceiling for ${target.label || target.model}`} aria-valuetext={`${used} of ${durationText(rule!.limit_milliseconds)}${summary!.complete ? '' : ', coverage incomplete'}`} aria-valuemin={0} aria-valuemax={100} aria-valuenow={value}><span style={{ width: `${value}%` }} /></span><span>{used}</span></>}</span>
    <span className="alertsCeilings__onHit" role="cell">{reason}{summary ? <small>{ceilingWindowText(summary.window_start, summary.window_end)} · {summary.complete ? 'complete coverage' : 'incomplete coverage'}</small> : null}</span>
  </div>;
}
