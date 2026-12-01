import type { JobAction } from '../bridge/generated/jobs.gen';

export function actionKind(action: JobAction): string {
  const value = action.receipt.action;
  return typeof value === 'string' && value.length > 0 ? value : action.receipt.waiter ? 'foreground cancellation' : 'cancel';
}



export function detachResultMessage(value: unknown, state: string): string {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return 'Detach request recorded; outcome not confirmed';
  const summary = state === 'detached' ? 'Wait detached from the worker' : 'Detach result recorded; transfer is not confirmed';
  return summary;
}

function actionStateMessage(action: JobAction): string {
  const reason = action.reason_code ? ` (${action.reason_code})` : '';
  if (actionKind(action) === 'detach') switch (action.state) {
    case 'detached': return `Detach completed; foreground waiter transferred to retained work.${reason}`;
    case 'completed_before_detach': return `Job completed before detach; no waiter transfer was needed.${reason}`;
    case 'admitted': return `Detach admitted; waiter transfer is still being observed.${reason}`;
    default: return `Detach state: ${action.state}${reason}.`;
  }
  if (actionKind(action) !== 'cancel' && actionKind(action) !== 'foreground cancellation') return `Action ${actionKind(action)} state: ${action.state}${reason}.`;
  switch (action.state) {
    case 'admitted': return `Cancellation admitted; process stop is still being observed.${reason}`;
    case 'termination_requested': return `Termination requested; process stop is still being observed.${reason}`;
    case 'observed_stopped': return `Process stop observed.${reason}`;
    case 'completed_before_cancel': return `Command completed before cancellation.${reason}`;
    case 'failed': return `Cancellation failed${reason}.`;
    case 'interrupted': return `Job was interrupted; cancellation effect was not observed${reason}.`;
    case 'unavailable': return `No owned process was available to cancel${reason}.`;
    default: return `Cancellation state: ${action.state}${reason}.`;
  }
}

export function actionMessage(action: JobAction): string {
  return actionStateMessage(action);
}

export function actionHeading(action: JobAction): string {
  return actionKind(action) === 'detach' ? 'Latest detach action' : actionKind(action) === 'cancel' ? 'Latest cancellation action' : `Latest ${actionKind(action)} action`;
}
