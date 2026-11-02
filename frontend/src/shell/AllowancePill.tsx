import type { Allowance, AllowanceWindow } from '../bridge/generated/usage.gen';
import './AllowancePill.css';

/*
 * The subscription allowance the provider reported with a turn (display only):
 * the 5-hour and weekly windows, and paid extra usage when the turn was billed
 * to it. A window the provider did not report is left out, never shown as 0%.
 */

const percent = (utilization: number): string => `${Math.round(utilization * 100)}%`;

function windowTitle(name: string, w: AllowanceWindow): string {
  const reset = w.resets_at ? `, resets ${new Date(w.resets_at).toLocaleString([], { weekday: 'short', hour: '2-digit', minute: '2-digit' })}` : ', reset time not reported';
  return `${name} ${percent(w.utilization)} used${w.status ? ` (${w.status})` : ''}${reset}`;
}

export function allowanceSummary(allowance: Allowance): string {
  const parts: string[] = [];
  if (allowance.five_hour) parts.push(windowTitle('5-hour window', allowance.five_hour));
  if (allowance.seven_day) parts.push(windowTitle('Weekly window', allowance.seven_day));
  if (allowance.overage_billed) parts.push('billed as paid extra usage');
  return parts.join('; ');
}

export function AllowancePill({ allowance }: { readonly allowance?: Allowance }) {
  if (!allowance || (!allowance.five_hour && !allowance.seven_day && !allowance.overage_billed)) return null;
  const summary = `Subscription allowance: ${allowanceSummary(allowance)}.`;
  return <span className="gormlinAllowance" title={summary} aria-label={summary}>
    {allowance.five_hour && <span>5h {percent(allowance.five_hour.utilization)}</span>}
    {allowance.seven_day && <span>7d {percent(allowance.seven_day.utilization)}</span>}
    {allowance.overage_billed && <span className="gormlinAllowance__overage">extra usage</span>}
  </span>;
}

/** Paid extra usage was billed while the included allowance had room: the one allowance state worth interrupting for. */
export function AllowanceNotice({ allowance }: { readonly allowance?: Allowance }) {
  if (!allowance?.suspected_overage) return null;
  return <p className="gormlinAllowance__notice" role="status">
    This turn was billed as paid extra usage while your included allowance had room ({allowanceSummary(allowance)}).
  </p>;
}
