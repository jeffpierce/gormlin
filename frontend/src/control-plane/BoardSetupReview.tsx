import { useId } from 'react';
import type { OllamaSetupJob } from '../bridge/onboardingLocalClient';
import { setupJobNeedsReview } from '../onboarding/ollamaSetupFacts';
import { setupAcknowledgmentBlocked } from './boardSetupStatus';

export function BoardSetupReview({ job, busy, stale = false, error, onAcknowledge }: {
  job: OllamaSetupJob; busy: boolean; stale?: boolean; error?: string; onAcknowledge: (job: OllamaSetupJob) => void;
}) {
  const noticeId = useId();
  const needsReview = setupJobNeedsReview(job);
  const completedPhase = job.job_state === 'interrupted' && job.effect_state === 'completed' && Boolean(job.effect_phase);
  const persistenceBlocked = setupAcknowledgmentBlocked(job);
  const active = job.job_state === 'running' || job.job_state === 'held';
  const blockedReason = [
    stale ? 'This earlier setup observation has not been refreshed. Check again before acting on it.' : '',
    job.persistence_in_flight ? 'Saving the setup status is in progress. Check again when it finishes.' : '',
    job.archived ? 'Unarchive this job, then refresh setup history before acknowledging it.' : '',
    persistenceBlocked && !job.persistence_in_flight && !job.archived ? 'Retry saving the setup status in Context setup history before acknowledging it.' : '',
    active ? 'The setup owner is still active. Check again after it settles.' : '',
  ].filter(Boolean).join(' ');
  if (!needsReview && !completedPhase && !job.cleanup_unconfirmed && !error && !stale) return null;
  return <div>
    {completedPhase && <p>{stale || persistenceBlocked ? 'The earlier observation shows the ' : 'The saved '}{job.effect_phase} phase returned successfully. The overall setup result for {job.operation.model} on {job.operation.endpoint} is unknown.</p>}
    {needsReview && <>{!completedPhase && <p>The result of the earlier {job.setup_action} action for {job.operation.model} on {job.operation.endpoint} is unknown. Check what happened before acknowledging it.</p>}
      {blockedReason && <p id={noticeId} role="status">{blockedReason}</p>}
      <button type="button" disabled={busy || Boolean(blockedReason)} onClick={() => onAcknowledge(job)}
        aria-describedby={blockedReason ? noticeId : undefined}
        aria-label={completedPhase ? `Acknowledge review of interrupted setup for ${job.operation.model} on ${job.operation.endpoint}` : `Acknowledge unknown setup result for ${job.operation.model} on ${job.operation.endpoint}`}>{busy ? 'Saving acknowledgment.' : completedPhase ? 'I reviewed this interrupted setup' : 'I checked this result; acknowledge uncertainty'}</button></>}
    {!needsReview && stale && <p role="status">This earlier setup observation has not been refreshed. Check again before acting on it.</p>}
    {job.cleanup_unconfirmed && <p>Process or staging cleanup is unconfirmed. Acknowledging the outcome does not confirm cleanup.</p>}
    {busy && <span role="status">Saving setup acknowledgment.</span>}
    {error && <p role="alert">{error}</p>}
  </div>;
}
