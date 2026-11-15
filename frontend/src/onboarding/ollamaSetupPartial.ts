import type { OllamaSetupJob } from '../bridge/onboardingLocalClient';

// A partial owner projection can refresh only the rows it actually contains.
// Keep the remaining prior observations visible, but mark them unverified so
// they cannot be acted upon until the host returns them again.
export function mergePartialSetupJobs(previous: readonly OllamaSetupJob[], current: readonly OllamaSetupJob[]): {
  readonly jobs: readonly OllamaSetupJob[]; readonly staleIds: readonly string[];
} {
  const currentById = new Map(current.map((job) => [job.job_id, job]));
  const previousIds = new Set(previous.map((job) => job.job_id));
  return {
    jobs: [...previous.map((job) => currentById.get(job.job_id) ?? job), ...current.filter((job) => !previousIds.has(job.job_id))],
    staleIds: previous.filter((job) => !currentById.has(job.job_id)).map((job) => job.job_id),
  };
}
