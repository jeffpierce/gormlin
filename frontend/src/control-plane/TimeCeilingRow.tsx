import type { AlertCeiling } from '../bridge/generated/alerts.gen';
import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';

const duration = (milliseconds: number): string => {
  const seconds = Math.floor(milliseconds / 1000); const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor((seconds % 3600) / 60); const remainder = seconds % 60;
  return `${hours}h ${minutes}m ${remainder}s`;
};
const percent = (ceiling: AlertCeiling): number | undefined => {
  const rule = ceiling.time_rule, summary = ceiling.time_summary;
  if (!rule?.enabled || !summary || rule.limit_milliseconds < 0 || summary.elapsed_milliseconds < 0) return undefined;
  if (rule.limit_milliseconds === 0) return 100;
  return Math.min(100, Math.max(0, summary.elapsed_milliseconds / rule.limit_milliseconds * 100));
};

export function TimeCeilingRow({ ceiling }: { readonly ceiling: AlertCeiling }) {
  const rule = ceiling.time_rule, summary = ceiling.time_summary, value = percent(ceiling), target = ceiling.target;
  const used = summary ? `${summary.complete ? '' : 'at least '}${duration(summary.elapsed_milliseconds)}` : 'no elapsed-time summary';
  const reached = value !== undefined && value >= 100;
  const state = value === undefined || (summary !== undefined && !summary.complete && !reached) ? 'no-data' : reached ? 'failed' : value! >= 80 ? 'holding' : 'healthy';
  const limit = rule ? rule.enabled ? duration(rule.limit_milliseconds) : 'disabled' : 'no rule';
  const reason = ceiling.time_reason || (summary && !summary.complete ? 'Coverage is incomplete; elapsed time is a lower bound.' : 'Elapsed time for this window.');
  return <div className="alertsCeilings__ceilingRow" role="row">
    <span className="alertsCeilings__lane" role="rowheader"><StatusIndicator className="alertsCeilings__laneMark" state={stateFor(state)} showWord={false} /><span><strong>{target.label || target.model}</strong><small>{target.account_label} · {target.scope.intended_class || 'billing class not reported'} · Elapsed time · {target.execution_mode}</small></span></span>
    <span className="alertsCeilings__unit" role="cell">elapsed time / UTC window</span>
    <span className="alertsCeilings__limitCell" role="cell"><span className="alertsCeilings__limit">{limit}</span></span>
    <span className="alertsCeilings__used" role="cell">{value === undefined ? <span className="alertsCeilings__unknownValue">{used}</span> : <><span className="alertsCeilings__track" role="progressbar" aria-label={`Elapsed-time ceiling for ${target.label || target.model}`} aria-valuetext={`${used} of ${duration(rule!.limit_milliseconds)}${summary!.complete ? '' : ', coverage incomplete'}`} aria-valuemin={0} aria-valuemax={100} aria-valuenow={value}><span style={{ width: `${value}%` }} /></span><span>{used}</span></>}</span>
    <span className="alertsCeilings__onHit" role="cell">{reason}{summary ? <small>UTC {summary.window_start} to {summary.window_end} · {summary.complete ? 'complete coverage' : 'incomplete coverage'}</small> : null}</span>
  </div>;
}
