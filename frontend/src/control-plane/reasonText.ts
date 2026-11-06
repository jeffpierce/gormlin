/** Plain-language causes for the host's machine reason codes; the raw code stays in the element's title (technical details). */
const REASONS: Readonly<Record<string, string>> = {
  operation_cancelled: 'Cancelled before it finished',
  run_stopped_before_admission: 'The run was stopped before this task started',
  cancel_requested_group_stopped: 'Stopped together with its group',
  job_cancelled_group_stopped: 'Stopped together with its group',
  cancelled_before_creation: 'Cancelled before it was created',
  operator_stop: 'Stopped by you',
  operator_wait: 'Waiting for your answer',
  local_cancel_requested: 'Cancel requested',
};

/** Sentence for a reason code; unknown codes lose the ERR- prefix and underscores rather than showing raw. */
export function reasonText(raw: string): string {
  const code = raw.includes(': ') ? raw.slice(raw.lastIndexOf(': ') + 2) : raw;
  const known = REASONS[code];
  if (known) return known;
  const words = code.replace(/^ERR-/, '').replace(/[_-]+/g, ' ').trim().toLowerCase();
  return words ? words[0]!.toUpperCase() + words.slice(1) : raw;
}
