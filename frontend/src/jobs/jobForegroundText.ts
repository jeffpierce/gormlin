import type { JobStatus } from '../bridge/generated/jobs.gen';
import { reasonText } from '../control-plane/reasonText';

type Waiter = NonNullable<JobStatus['waiter']>;
type Delivery = NonNullable<JobStatus['result_delivery']>;

/** Why the host stopped a foreground job on its waiting turn's behalf. */
function fenceText(reason: string | undefined): string {
  if (!reason) return '';
  if (reason === 'parent_cancelled') return ' · stopped because the turn was cancelled';
  if (reason === 'execution_deadline') return ' · stopped at its time limit';
  return ` · stopped: ${reasonText(reason)}`;
}

/**
 * The conversation turn that started a foreground job: still waiting, moved to
 * the background, or done. Moving it to the background ended its time limit,
 * so a moved job is described with none.
 */
export function waiterText(waiter: Waiter): string {
  const fence = fenceText(waiter.fence_reason);
  if (waiter.state === 'attached') return `Waiting for this job${fence}`;
  if (waiter.state === 'transferred') return `Moved to the background, with no time limit; the conversation gets the result when it ends${fence}`;
  return waiter.transfer_command_id ? `Moved to the background; the job has ended${fence}` : `The job ended while it waited${fence}`;
}

/** Delivery of a detached job's result to its conversation. */
export function deliveryText(delivery: Delivery): string {
  if (delivery.state === 'wake_enrolled') return 'Sent to the conversation';
  if (delivery.state === 'pending') return 'Waiting to be sent to the conversation';
  const reason = delivery.reason_code ?? '';
  if (reason === 'job_result_delivery_unknown') return 'Delivery may have reached the conversation; inspect its history before retrying';
  if (reason === 'job_result_source_evidence_unavailable') return 'Original job source evidence is unavailable; the result is retained and will be checked again';
  if (reason === 'job_result_withdrawn') return 'The result was removed from the conversation and will not be sent again';
  if (reason === 'job_result_parent_deleted') return 'Its conversation was deleted, so the result was not sent; it stays here';
  const cause = reason.includes(':') ? reason.slice(reason.indexOf(':') + 1) : '';
  return `Not sent yet; retrying${cause ? ` (${reasonText(cause)})` : ''}`;
}
