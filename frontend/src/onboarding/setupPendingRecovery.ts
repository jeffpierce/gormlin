import type { HostClient } from '../bridge/client';
import type { OllamaSetupJob } from '../bridge/onboardingLocalClient';
import { setupJobPersistencePending } from './ollamaSetupFacts';
import type { SetupPendingKind, SetupPendingScope } from './setupPendingScopes';

// The explicit check is bounded; an incomplete scan never proves absence.
const MAX_HISTORY_PAGES = 32;
const MAX_HISTORY_TIME_MS = 30_000;

export function savedSetupMatches(job: OllamaSetupJob, record: SetupPendingScope, kind: SetupPendingKind): boolean {
  if (!job.version || job.persistence_in_flight || setupJobPersistencePending(job)) return false;
  if (kind === 'start') {
    const consent = record.startConsent; const approved = job.approved_consent;
    return Boolean(record.startID && consent && approved && job.operation_id === record.startID && job.operation.operation_id === record.startID &&
      approved.action === consent.setup_action && Number.isSafeInteger(approved.config_revision) && approved.config_revision === consent.expected_config_revision &&
      approved.endpoint === consent.expected_endpoint && approved.model === consent.expected_model);
  }
  return Boolean(record.cancelID && job.operation_id === record.cancelID && job.operation.operation_id === record.cancelID &&
    ((job.job_state === 'cancelled' && job.operation.status === 'cancelled' && job.cancel_requested) ||
     (job.job_state === 'done' && job.operation.status === 'succeeded') || (job.job_state === 'failed' && job.operation.status === 'failed')));
}

export async function checkSavedSetup(client: Pick<HostClient, 'listOllamaSetupJobs'>, record: SetupPendingScope,
  kind: SetupPendingKind, current: () => boolean): Promise<boolean> {
  let cursor: string | undefined; const seen = new Set<string>(); const deadline = Date.now() + MAX_HISTORY_TIME_MS;
  for (let pageNo = 0; pageNo < MAX_HISTORY_PAGES && Date.now() < deadline && current(); pageNo++) {
    const page = await client.listOllamaSetupJobs(cursor);
    if (!current() || page.setup_release_pending || page.configuration_error || !page.total_exact) return false;
    if (page.jobs.some((job) => savedSetupMatches(job, record, kind))) return true;
    if (!page.next_cursor || seen.has(page.next_cursor)) return false;
    seen.add(page.next_cursor); cursor = page.next_cursor;
  }
  return false;
}
