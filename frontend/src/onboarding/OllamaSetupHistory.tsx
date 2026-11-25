import { useState } from 'react';
import type { OllamaSetupJob, OllamaSetupResource } from '../bridge/onboardingLocalClient';
import type { OllamaSetupController } from './useOllamaSetup';
import { setupJobNeedsReview, setupJobPersistencePending } from './ollamaSetupFacts';

const resourceNames: Readonly<Record<string, string>> = { process: 'Setup process', download_stage: 'Downloaded installer files', install_stage: 'Installation staging', macos_copy_stage: 'Application copy staging', macos_mount: 'Installer mount' };
const effectNames: Readonly<Record<string, string>> = { install: 'installation', start: 'server start', pull: 'model pull' };
const resourceStates: Readonly<Record<string, string>> = { released: 'released', not_created: 'not created', unconfirmed: 'may still exist' };
const wordFor = (value: string): string => resourceStates[value] ?? value.replace(/_/g, ' ');

/** One resource a setup left behind. A setup process that may still be running can be stopped here; the host decides whether it still can. */
function SetupResource({ job, resource, setup }: { readonly job: OllamaSetupJob; readonly resource: OllamaSetupResource; readonly setup: OllamaSetupController }) {
  const [confirm, setConfirm] = useState(false);
  const canStop = resource.kind === 'process' && resource.recovery_available && !resource.recovery_state && !job.archived && !setupJobPersistencePending(job);
  return <div>
    <p><strong>{resourceNames[resource.kind] ?? 'Setup resource'}</strong>: {wordFor(resource.state)}.</p>
    {resource.recovery_state === 'observed' && <p role="status">The recorded setup process is no longer running.</p>}
    {canStop && (confirm ? <><p>This may stop the recorded setup process group.</p>
      <button type="button" disabled={setup.jobsLoading} onClick={() => { setConfirm(false); void setup.recoverJobProcess(job, resource); }}>Stop setup process</button>
      <button type="button" disabled={setup.jobsLoading} onClick={() => setConfirm(false)}>Keep</button></> :
      <button type="button" disabled={setup.jobsLoading} onClick={() => setConfirm(true)}>Stop setup process</button>)}
  </div>;
}

/** Earlier setups that left something to do: an interrupted one to mark as reviewed, a status to save, or a process to stop. */
export function OllamaSetupHistory({ setup }: { readonly setup: OllamaSetupController }) {
  const shown = setup.jobs.filter((job) => setupJobNeedsReview(job) || setupJobPersistencePending(job) || job.cleanup_unconfirmed);
  return <section aria-label="Embedding setup history">
    <h3>Setup history</h3>
    {setup.jobsLoading && <p role="status">Reading setup history.</p>}
    {setup.jobsError && <p role="alert">{setup.jobsError}</p>}
    {shown.map((job) => {
      const interruptedAfterStep = job.job_state === 'interrupted' && job.effect_phase && job.effect_state === 'completed';
      return <div key={job.job_id}>
        <p>Earlier server: <code>{job.operation.endpoint}</code>; model: <strong>{job.operation.model}</strong>.</p>
        {job.cancel_requested && job.operation.status !== 'cancelled' && <p role="status">Cancellation was requested.</p>}
        {setupJobPersistencePending(job) && <><p>The latest setup status has not been saved.</p>
          {job.archived ? <p>Unarchive this job in the Board to save it.</p> :
            <button type="button" disabled={setup.jobsLoading || job.persistence_in_flight || ['queued', 'running'].includes(job.operation.status)} onClick={() => void setup.retryJobPersistence(job)}
              aria-label={`Retry saving setup status for ${job.operation.model} on ${job.operation.endpoint}`}>Retry saving setup status</button>}</>}
        {interruptedAfterStep && <p>The {effectNames[job.effect_phase] ?? 'recorded'} step completed; the overall setup was interrupted after it.</p>}
        {setupJobNeedsReview(job) && !setupJobPersistencePending(job) && <>
          <p>{interruptedAfterStep ? 'Review the interrupted setup and current conditions before another attempt.' : `An earlier ${effectNames[job.setup_action] ?? 'setup'} step was interrupted.`}</p>
          {!job.archived && <button type="button" disabled={setup.jobsLoading || job.job_state === 'running' || job.job_state === 'held'} onClick={() => void setup.acknowledgeJob(job)}
            aria-label={`Mark the interrupted setup of ${job.operation.model} on ${job.operation.endpoint} as reviewed`}>Mark as reviewed</button>}</>}
        {job.cleanup_unconfirmed && job.resources?.length ? <p>Something this setup started may still be running or left on disk.</p> : null}
        {job.resources?.map((resource) => <SetupResource key={resource.resource_id} job={job} resource={resource} setup={setup} />)}
      </div>;
    })}
    {setup.jobsNextCursor && <button type="button" disabled={setup.jobsLoading} onClick={() => void setup.readJobs(setup.jobsNextCursor)}>Show more setup history</button>}
  </section>;
}
