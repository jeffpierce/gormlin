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
    return <section className="jobs__notice" role="status" aria-label="Unresolved container outcome">
      <p>Container creation or completion remains unconfirmed. Native process cleanup does not prove that the container stopped.</p>
      <p>Resources and capacity remain retained. The legacy Windows resolution action does not apply to container effects.</p>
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
      setError(`${message} Refresh the job before trying again.`);
    } finally {
      // A lost reply may follow a committed action. Read durable state rather
      // than automatically repeating a mutation or claiming it failed.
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
