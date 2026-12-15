/**
 * The heading of the Board's waiting-on-you panel. A ruling is an answer to a
 * worker hold or a parked ceiling. A held run with no hold (a stuck run: a task
 * failed or was cut and its dependents wait) asks for no ruling; it needs the
 * person to retry or stop it. So the panel says "ruling" only when an open hold
 * or a park is counted, or when the hold count is not yet known.
 */
export function rulingHeading(rulingHoldCount: number | undefined, policyParkCount: number | undefined, stuckRunCount: number): string {
  const onlyStuckRuns = stuckRunCount > 0 && rulingHoldCount === 0 && (policyParkCount ?? 0) === 0;
  return onlyStuckRuns ? 'NEEDS YOUR ACTION' : 'NEEDS YOUR RULING';
}
