import type { OllamaSetupJob } from '../bridge/onboardingLocalClient';

// Both facts come from the setup owner; an in-flight save can precede an error.
export function setupAcknowledgmentBlocked(job: OllamaSetupJob): boolean {
  return job.persistence_in_flight || job.operation.cause === 'persistence_unconfirmed';
}
