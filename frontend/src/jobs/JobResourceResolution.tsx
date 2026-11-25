import { useRef, useState, type ReactElement } from 'react';
import type { HostClient } from '../bridge/client';
import type { JobRecord, JobStatus } from '../bridge/generated/jobs.gen';

export function JobResourceResolution({ client, job, status, refresh }: {
  client: HostClient | undefined; job: JobRecord; status: JobStatus | null; refresh: () => Promise<void>;
}): ReactElement | null {
  const pending = useRef(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [resolved, setResolved] = useState<JobRecord | null>(null);
  const shown = resolved ?? job;
  const retained = shown.resource_resolution !== undefined && shown.resource_resolution !== null;
  const eligible = !retained && status?.can_resolve_retaining_resources === true;
  if (status?.resource_resolution_unavailable === 'external_effect_completion_unconfirmed') {
    return <section className="jobs__notice" role="status" aria-label="Container status unknown">
      <p>Gormlin could not tell whether the container started or stopped. Check the container before running this command again.</p>
      <p>The job keeps its resources and command slot while its status is unknown.</p>
    </section>;
  }
  if (!retained && !eligible) return null;

  const resolve = async (): Promise<void> => {
    if (pending.current || client === undefined || !eligible || status === null) return;
    pending.current = true; setBusy(true); setError(null);
    try {
      const result = await client.jobsResolveResources({ job_id: job.job_id, job_attempt_id: job.job_attempt_id, expected_revision: status.job.control_revision });
      setResolved(result.job);
    } catch (cause: unknown) {
      const message = cause instanceof Error ? cause.message : 'Resource resolution was not confirmed.';
      setError(message);
      void client.uiEvent({ level: 'warn', event: 'jobs.resolve_resources_failed', surface: 'jobs', cause: message.slice(0, 200), fields: { job_id: job.job_id, job_attempt_id: job.job_attempt_id } }).catch(() => undefined);
    } finally {
      // A lost reply may follow a committed action. The job is read again at once so the panel shows the saved state.
      try { await refresh(); } finally { pending.current = false; setBusy(false); }
    }
  };

  return <section className="jobs__notice" aria-label="Retained process resources">
    {retained ? <>
      <p role="status">Resolved as interrupted by the operator. Process-group exit remains unobserved. No processes were stopped and no files were deleted.</p>
      <p>Resources and this warning remain retained, including when archived. The job no longer consumes an active command slot.</p>
    </> : <>
      <p>The original host is confirmed dead, but this legacy Windows process group cannot be proved empty.</p>
      <p>Resolve this job as interrupted to release its active command slot. This will keep its files and cleanup warning. It will not stop processes, delete files, or mark the work successful.</p>
      <button type="button" className="jobs__cancel" disabled={busy || client === undefined} onClick={() => void resolve()}>{busy ? 'Resolving interrupted job...' : 'Resolve as interrupted, keep temporary files'}</button>
    </>}
    {shown.launch_temp ? <p>Retained temporary directory: {shown.launch_temp}</p> : <p>No temporary directory was recorded; process-group cleanup remains unverified.</p>}
    {error ? <p role="alert">{error}</p> : null}
  </section>;
}
