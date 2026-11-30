import type { JobAction } from '../bridge/generated/jobs.gen';

export function actionKind(action: JobAction): string {
  const value = action.receipt.action;
  return typeof value === 'string' && value.length > 0 ? value : action.receipt.waiter ? 'foreground cancellation' : 'cancel';
}

/** The control was saved; these notes qualify only earlier replay identity. */
export function actionIdentityNotice(action: unknown): string {
  if (typeof action !== 'object' || action === null || Array.isArray(action)) return '';
  const current = action as { replay_identity_observation?: unknown; replay_identity_uncertainties?: unknown; receipt?: { replay_identity_uncertainties?: unknown } };
  const raw = current.receipt?.replay_identity_uncertainties ?? current.replay_identity_uncertainties;
  const values = new Set(Array.isArray(raw) ? raw.filter((value): value is string => typeof value === 'string') : []);
  if (current.replay_identity_observation === 'conflicting_prior_identity') {
    return 'A different retained job also used this command identity. Both records are retained; inspect the earlier control history.';
  }
  if (current.replay_identity_observation === 'prior_global_identity_unknown') values.add('prior_global_identity_unknown');
  if (current.replay_identity_observation === 'prior_target_identity_unknown') values.add('prior_target_identity_unknown');
  if (current.replay_identity_observation === 'prior_target_and_global_identity_unknown') { values.add('prior_target_identity_unknown'); values.add('prior_global_identity_unknown'); }
  if (values.has('prior_target_identity_unknown') && values.has('prior_global_identity_unknown')) return 'Earlier control history for this job and other retained jobs is incomplete, so prior use of this command identity cannot be verified.';
  if (values.has('prior_target_identity_unknown')) return 'Earlier control history for this job is incomplete, so prior use of this command identity cannot be verified.';
  if (values.has('prior_global_identity_unknown')) return 'Earlier control history for another retained job is unavailable, so prior use of this command identity cannot be verified.';
  return '';
}

export function actionObservationNotice(action: unknown): string {
  const identity = actionIdentityNotice(action);
  const observation = typeof action === 'object' && action !== null && 'progress_observation' in action
    ? action.progress_observation : undefined;
  const progress = observation === 'prior_progress_unknown'
    ? 'Earlier action progress is unavailable; the displayed state may be out of date.' : '';
  return [identity, progress].filter(Boolean).join(' ');
}

export function detachResultMessage(value: unknown, state: string): string {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return 'Detach request recorded; outcome not confirmed';
  const current = value as { action?: unknown; detach_observation?: unknown };
  const observation = typeof current.detach_observation === 'object' && current.detach_observation !== null
    ? current.detach_observation as Record<string, unknown> : undefined;
  const notice = actionObservationNotice(current.action ?? observation);
  const summary = state === 'detached' ? 'Wait detached from the worker' : 'Detach result recorded; transfer is not confirmed';
  return `${summary}${notice ? `. ${notice}` : ''}`;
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
  const state = actionStateMessage(action), notice = actionObservationNotice(action);
  return notice ? `${state} ${notice}` : state;
}

export function actionHeading(action: JobAction): string {
  return actionKind(action) === 'detach' ? 'Latest detach action' : actionKind(action) === 'cancel' ? 'Latest cancellation action' : `Latest ${actionKind(action)} action`;
}
