import type { OllamaSetupJob } from '../bridge/onboardingLocalClient';
import { setupJobNeedsReview } from '../onboarding/ollamaSetupFacts';
import { setupAcknowledgmentBlocked } from './boardSetupStatus';

const ACTION_WORD: Readonly<Record<string, string>> = { install: 'Install', pull: 'Pull', start: 'Start' };

/** What an interrupted Ollama setup left for the person: one line saying what was interrupted, and Mark as reviewed
 * when it can be marked now. An archived, running or still-saving setup offers nothing to mark, so nothing is drawn;
 * what the host has not confirmed (the outcome, the cleanup) is its own bookkeeping and stays in its diagnostics. */
export function BoardSetupReview({ job, busy, stale = false, error, onAcknowledge }: {
  job: OllamaSetupJob; busy: boolean; stale?: boolean; error?: string; onAcknowledge: (job: OllamaSetupJob) => void;
}) {
  const active = job.job_state === 'running' || job.job_state === 'held';
  const canMark = setupJobNeedsReview(job) && !active && !job.archived && !stale && !setupAcknowledgmentBlocked(job);
  if (!canMark && !error) return null;
  const target = `${job.operation.model} on ${job.operation.endpoint}`;
  const finishedStep = job.job_state === 'interrupted' && job.effect_state === 'completed' && job.effect_phase;
  return <div>
    {canMark && <p>{finishedStep
      ? `${ACTION_WORD[job.effect_phase] ?? 'The'} step for ${target} finished; the setup was interrupted after it.`
      : `${ACTION_WORD[job.setup_action] ?? 'Setup'} of ${target} was interrupted.`}</p>}
    {canMark && <button type="button" disabled={busy} onClick={() => onAcknowledge(job)}
      aria-label={`Mark the interrupted setup of ${target} as reviewed`}>{busy ? 'Saving…' : 'Mark as reviewed'}</button>}
    {error && <p role="alert">{error}</p>}
  </div>;
}
