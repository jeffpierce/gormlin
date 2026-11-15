import type { HostClient, HostReady } from '../bridge/client';
import type { OllamaSetupJob } from '../bridge/onboardingLocalClient';
import { setupJobPersistencePending } from './ollamaSetupFacts';

export interface CleanupEvidence { readonly jobID: string; readonly resourceID: string; readonly version: string; readonly scope: string }

// Only the host's endpoint identity qualifies a response; absent readiness is not authority.
export function cleanupReadyScope(ready: Pick<HostReady, 'endpoint'> | null): string | undefined {
  const endpoint = ready?.endpoint;
  if (!endpoint || ![endpoint.principal_id, endpoint.endpoint_id, endpoint.host_id].every((value) => typeof value === 'string' && value.trim().length > 0)) return undefined;
  return JSON.stringify([endpoint.principal_id, endpoint.endpoint_id, endpoint.host_id]);
}

export function cleanupScope(client: Pick<HostClient, 'lastReady' | 'hostState'>): string | undefined {
  return client.hostState() === 'host' ? cleanupReadyScope(client.lastReady()) : undefined;
}

function released(job: OllamaSetupJob, resourceID: string): boolean {
  const resources = job.resources?.filter((item) => item.resource_id === resourceID && item.kind === 'process') ?? [];
  return !job.archived && !setupJobPersistencePending(job) && resources.length === 1 &&
    resources[0].state === 'released' && !resources[0].recovery_state;
}

export function evidenceFromCheck(scope: string | undefined, before: OllamaSetupJob, resourceID: string, result: OllamaSetupJob): CleanupEvidence | undefined {
  const original = before.resources?.filter((item) => item.resource_id === resourceID && item.kind === 'process') ?? [];
  if (!scope || before.job_id !== result.job_id || before.operation_id !== result.operation_id || !result.version ||
    original.length !== 1 || original[0].state === 'released' || original[0].recovery_state || result.version === before.version || !released(result, resourceID)) return undefined;
  return { jobID: result.job_id, resourceID, version: result.version, scope };
}

export function evidenceIsCurrent(evidence: CleanupEvidence, scope: string | undefined, jobs: readonly OllamaSetupJob[], stale: readonly string[]): boolean {
  return Boolean(scope && scope === evidence.scope && !stale.includes(evidence.jobID) && jobs.some((job) =>
    job.job_id === evidence.jobID && job.version === evidence.version && released(job, evidence.resourceID)));
}
