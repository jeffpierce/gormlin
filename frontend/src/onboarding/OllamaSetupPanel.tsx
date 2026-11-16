import { ollamaSetupCauseText, setupCause } from './setupDiagnostics';
import { useState, type RefObject } from 'react';
import type { OllamaSetupJob, OllamaSetupResource } from '../bridge/onboardingLocalClient';
import type { OllamaSetupController } from './useOllamaSetup';
import { ollamaSetupAction, ollamaSetupConfigurationError, ollamaSetupReady, ollamaSetupRunning, setupJobNeedsReview, setupJobPersistencePending } from './ollamaSetupState';
import { OnboardingStateRow } from './OnboardingStateRow';
import { stateFor } from '../state-vocab';

const stages: Readonly<Record<string, string>> = { detect: 'Checking Ollama', install_download: 'Downloading Ollama', install_launch: 'Starting Ollama', reconnect: 'Connecting to Ollama', pull: 'Pulling the embedding model', verify: 'Verifying the embedding model' };
const resourceNames: Readonly<Record<string, string>> = { process: 'Setup process', download_stage: 'Downloaded installer files', install_stage: 'Installation staging', macos_copy_stage: 'Application copy staging', macos_mount: 'Installer mount' };
const effectNames: Readonly<Record<string, string>> = { install: 'installation', start: 'server start', pull: 'model pull' };
/** Words for the host's recorded states; a value this screen does not name is shown as not confirmed. */
const resourceStates: Readonly<Record<string, string>> = { released: 'released', not_created: 'not created', unconfirmed: 'not confirmed' };
const setupStatuses: Readonly<Record<string, string>> = { queued: 'waiting to start', running: 'running', completed: 'completed', failed: 'failed', cancelled: 'cancelled', interrupted: 'interrupted' };
const wordFor = (words: Readonly<Record<string, string>>, value: string): string => words[value] ?? 'not confirmed';
const recoveryReasons: Readonly<Record<string, string>> = {
  platform_unsupported: 'Process recovery is unavailable on this platform.',
  unsupported_resource: 'Automatic recovery is unavailable for this resource.',
  identity_unconfirmed: 'The identity needed for process recovery was not confirmed.',
  already_attempted: 'A previous recovery was attempted; check its recorded outcome.',
  owner_active: 'The setup owner is still active. Check again after it settles.',
  archived: 'Unarchive this job in the Board before recovering its process.',
};

function SetupResource({ job, resource, setup }: { readonly job: OllamaSetupJob; readonly resource: OllamaSetupResource; readonly setup: OllamaSetupController }) {
  const [confirm, setConfirm] = useState(false);
  const pending = resource.recovery_state === 'intent' || resource.recovery_state === 'unconfirmed';
  const stale = setup.staleJobIds.includes(job.job_id);
  const available = !stale && resource.kind === 'process' && resource.recovery_available && !resource.recovery_state && !job.archived && !setupJobPersistencePending(job);
  const checking = resource.cleanup_check_state === 'checking' || (setup.cleanupCheck?.jobID === job.job_id && setup.cleanupCheck.resourceID === resource.resource_id);
  const checkAvailable = !stale && !job.archived && resource.kind === 'process' && resource.cleanup_check_available;
  const released = !stale && !setup.jobsLoading && !checking && !job.persistence_in_flight && !setupJobPersistencePending(job) && resource.kind === 'process' && resource.state === 'released';
  const checkedRelease = released && setup.cleanupEvidence?.jobID === job.job_id && setup.cleanupEvidence.resourceID === resource.resource_id && setup.cleanupEvidence.version === job.version;
  return <div>
    <p><strong>{resourceNames[resource.kind] ?? 'Setup resource'}</strong>: {stale ? 'previously recorded as ' : job.persistence_in_flight || setupJobPersistencePending(job) ? 'status not yet saved: ' : ''}{wordFor(resourceStates, resource.state)}.</p>
    {checkedRelease && <p role="status">This owned process cleanup is confirmed. Other setup resources are tracked separately.</p>}
    {resource.recovery_state === 'observed' && <p role="status">The recorded process group was observed absent. Other setup cleanup is checked separately.</p>}
    {pending && <p role="status">Process recovery was requested, but its result is not confirmed. Check again; Gormlin will not repeat it automatically.</p>}
    {checking && <p role="status">Checking the owned process. Cleanup remains unconfirmed.</p>}
    {!stale && !checking && !released && resource.cleanup_check_state === 'observed' && <p role="status">{typeof resource.cleanup_check_root_exited === 'boolean' && typeof resource.cleanup_check_group_empty === 'boolean'
      ? `Owned process: ${resource.cleanup_check_root_exited ? 'observed exited' : 'not observed exited'}; process group: ${resource.cleanup_check_group_empty ? 'observed empty' : 'not observed empty'}.`
      : 'The process observation was incomplete.'} Cleanup remains unconfirmed.</p>}
    {!stale && !checking && !released && resource.cleanup_check_state === 'unconfirmed' && <p role="status">The owned process check was unconfirmed. Cleanup remains unconfirmed.</p>}
    {checkAvailable && <>
      <button type="button" disabled={setup.jobsLoading || checking} onClick={() => void setup.checkOwnedProcessCleanup(job, resource)}
        aria-label={`Check owned process for ${job.operation.model} on ${job.operation.endpoint}, resource ${resource.resource_id}`}>Check owned process</button></>}
    {!stale && !released && !available && !checkAvailable && !pending && resource.recovery_state !== 'observed' && <p>{recoveryReasons[resource.recovery_unavailable_reason ?? ''] ?? 'Recovery is unavailable for this resource or its identity is unconfirmed.'}</p>}
    {available && (confirm ? <><p>This may stop the recorded setup process group. Other cleanup and the setup outcome remain separate.</p>
      <button type="button" disabled={setup.jobsLoading} onClick={() => { setConfirm(false); void setup.recoverJobProcess(job, resource); }}>Confirm process recovery</button>
      <button type="button" disabled={setup.jobsLoading} onClick={() => setConfirm(false)}>Keep</button></> :
      <button type="button" disabled={setup.jobsLoading} onClick={() => setConfirm(true)}>Recover setup process</button>)}
  </div>;
}
/** One actual action, permission copy and progress view for both surfaces. */
export function OllamaSetupPanel({ setup, heading }: { readonly setup: OllamaSetupController; readonly heading?: RefObject<HTMLHeadingElement> }) {
  const reply = setup.reply; const state = reply?.setup_state; const operation = reply?.operation;
  const action = ollamaSetupAction(state); const running = ollamaSetupRunning(reply); const prepared = ollamaSetupReady(state);
  const cleanupPending = operation?.cause === 'process_cleanup_unconfirmed' || operation?.cause === 'staging_cleanup_unconfirmed';
  const remote = String(state?.embedding_state) === 'remote';
  const canConsent = Boolean(action && reply && reply.config_revision > 0 && reply.endpoint && state?.configured_model);
  const configurationError = ollamaSetupConfigurationError(reply);
  const historyUnconfirmed = configurationError === 'setup_history_unconfirmed';
  const unknown = operation?.kind === 'embedding_setup' && (String(operation.status) === 'interrupted' || operation.cause === 'outcome_unknown');
  const cancelledSaved = operation?.status === 'cancelled' && !setup.cancelUnconfirmed && !setup.jobsLoading && setup.jobs.some((job) => job.operation_id === operation.operation_id && job.job_state === 'cancelled' && job.operation.status === 'cancelled' && job.cancel_requested && !job.persistence_in_flight && !setupJobPersistencePending(job) && !setup.staleJobIds.includes(job.job_id));
  const actionDisabled = setup.reading || (setup.pendingCapacityFull && (running || Boolean(action))) || (setup.cancelUnconfirmed && (running || Boolean(action))) || (!running && Boolean(action) && (Boolean(setup.error) || Boolean(configurationError) || setup.recoveryReviewRequired || !canConsent));
  return <section className="setup__question" aria-label="Ollama embedding setup">
    <h2 ref={heading} tabIndex={heading ? -1 : undefined}>Prepare Ollama embeddings?</h2>
    <p>Vector search needs an embedding-capable model on the configured Ollama server. A model listing does not test that capability.</p>
    {!state && !configurationError && !setup.setupReleasePending && <OnboardingStateRow state={stateFor('loading')} line="Checking Ollama and the configured embedding model" />}
    {configurationError && <OnboardingStateRow state={stateFor('unavailable')} line={historyUnconfirmed ? 'Setup history could not be fully confirmed' : 'Current embedding settings could not be read'} cause={historyUnconfirmed ? 'Review the recovery items below, then check again before choosing another action.' : 'Check the configuration and try again before choosing another action.'} live="alert" />}
    {unknown && operation && <div role="status"><p>Earlier embedding setup was interrupted. Its outcome is unknown; Gormlin will not repeat it automatically.</p>
      <p>Earlier server: <code>{operation.endpoint}</code></p><p>Earlier model: <strong>{operation.model}</strong></p></div>}
    {!unknown && operation?.kind === 'embedding_setup' && !running && (configurationError || operation.endpoint !== reply?.endpoint || operation.model !== state?.configured_model) &&
      <div><p>Earlier setup: {wordFor(setupStatuses, operation.status)}.</p><p>Earlier server: <code>{operation.endpoint}</code></p><p>Earlier model: <strong>{operation.model}</strong></p></div>}
    {state && <>
      <p>Configured Ollama server: <code>{reply?.endpoint}</code></p>
      <p>Configured embedding model: <strong>{state.configured_model}</strong></p>
      <OnboardingStateRow state={stateFor(prepared ? 'completed' : running || setup.reading ? 'loading' : state.cause ? 'unavailable' : 'pending')}
        line={prepared ? 'The configured server lists the model with a digest' : running ? stages[operation?.stage ?? ''] ?? 'Preparing Ollama embeddings'
          : remote ? 'The configured model is routed remotely' : state.daemon_state === 'reachable' ? state.embedding_state === 'missing' ? 'The model is not listed on the configured server' : 'The model has not been observed' : state.install_state === 'missing' ? 'Ollama is not installed' : 'Ollama has not connected'}
        cause={state.cause ? ollamaSetupCauseText(setupCause({ code: state.cause })) : undefined} />
      {action === 'install' && <><p>Allow Gormlin to install Ollama and pull this embedding model?</p>
        <ul>{state.install_effects.map((effect, index) => <li key={index}>{effect}</li>)}</ul>
        {state.minimum_os && <p>Requires {state.platform === 'darwin' ? 'macOS' : state.platform} {state.minimum_os} or later.</p>}</>}
      {action === 'pull' && <p>Allow Gormlin to pull this model to the configured Ollama server?</p>}
      {action === 'start' && <p>Allow Gormlin to start the installed Ollama application and pull this embedding model?</p>}
      {running && operation && <p role="status">{operation.status === 'queued' ? 'Waiting to start' : stages[operation.stage ?? ''] ?? 'Preparing embeddings'}
        {operation.total > 0 && operation.stage === 'pull' ? ` · ${operation.completed} / ${operation.total} bytes` : ''}</p>}
      {running && cleanupPending && <OnboardingStateRow state={stateFor('unavailable')} line="Setup cleanup is unconfirmed" cause={ollamaSetupCauseText(operation?.cause ?? '')} />}
      {operation && (operation.status === 'failed' || cancelledSaved) && <OnboardingStateRow state={stateFor(operation.status === 'failed' ? 'failed' : 'cancelled')}
        line={operation.status === 'failed' ? 'Embedding setup failed' : 'Embedding setup cancelled'} cause={operation.cause ? ollamaSetupCauseText(setupCause({ code: operation.cause })) : undefined} />}
      {operation?.status === 'cancelled' && !cancelledSaved && <p role="status">The cancellation result has not been confirmed in setup history. Check again.</p>}
      {state.digest && prepared && <p>The server reported a model digest; embedding capability has not been tested by this check.</p>}
    </>}
    {setup.error && <OnboardingStateRow state={stateFor('unavailable')} line={setup.error} live="alert" />}
    {setup.cancelUnconfirmed && <p role="status">Cancellation was requested; its saved outcome is not yet confirmed.</p>}
    {setup.setupReleasePending && <p role="status">Setup coordination is still being released. Check again before starting another setup.</p>}
    {setup.setupReleasePending && reply && <p>Previously observed setup is shown above; current settings and history have not been refreshed.</p>}
    {setup.startUnconfirmed && <p>The earlier setup request remains unconfirmed and may have had effects. Check saved history; it will not be repeated automatically.</p>}
    {setup.pendingOtherScopes > 0 && <p role="status">An earlier setup request remains unconfirmed in this or another context. Review its original context or saved setup history; it will not be repeated automatically.</p>}
    {setup.pendingUnqualified && <p role="status">An earlier request came from an unverified context. Its original operator cannot be determined from this session; saved history may help.</p>}
    {setup.pendingReviewRequired && <><p>Review the earlier uncertainty and current setup before choosing another action. This review does not confirm or remove the earlier request.</p><button type="button" disabled={!setup.pendingReviewAvailable} onClick={() => setup.reviewOtherPending()}>I reviewed the earlier uncertainty</button></>}
    {setup.pendingRetainedFull && <p role="alert">Too many unconfirmed setup requests are retained. Resolve earlier requests before retaining another one.</p>}
    {setup.pendingRecoveryNotice && <p role="status">{setup.pendingRecoveryNotice}</p>}
    {setup.pendingRecoveries?.map((item, index) => <button key={`${item.kind}:${item.token}`} type="button" disabled={setup.jobsLoading || setup.reading} onClick={() => void setup.recoverPreviousPending(item.kind, item.token)} aria-label={`Check saved history for earlier ${item.kind === 'start' ? 'setup' : 'cancellation'} request ${index + 1}`}>Check saved history for earlier {item.kind === 'start' ? 'setup' : 'cancellation'} request</button>)}
    <section aria-label="Embedding setup history">
      <h3>Setup history</h3>
      {setup.jobsLoading && <p role="status">Checking setup history.</p>}
      {setup.jobsError && <p role="alert">{setup.jobsError}</p>}
      {setup.jobs.filter((job) => (job.job_id === setup.lastCleanupCheck?.jobID && job.resources?.some((resource) => resource.resource_id === setup.lastCleanupCheck?.resourceID)) || setupJobNeedsReview(job) || (job.job_state === 'interrupted' && Boolean(job.effect_phase) && job.effect_state === 'completed') || job.cleanup_unconfirmed || setupJobPersistencePending(job) || job.resources?.some((resource) => resource.recovery_state)).map((job) => <div key={job.job_id}>
        <p>Earlier server: <code>{job.operation.endpoint}</code>; model: <strong>{job.operation.model}</strong>.</p>
        {setup.staleJobIds.includes(job.job_id) && <p role="status">This earlier observation has not been refreshed. Check again before acting on it.</p>}
        {job.cancel_requested && job.operation.status !== 'cancelled' && <p role="status">Cancellation was requested. Its outcome is not yet confirmed.</p>}
        {setupJobPersistencePending(job) && <><p>The latest setup status has not been saved. Retrying the save will not repeat the setup.</p>
          {job.persistence_in_flight && <p role="status">Saving setup status is in progress. Check again when it finishes.</p>}
          {job.archived ? <p>Unarchive this job in the Board, then refresh setup to retry saving.</p> :
            <button type="button" disabled={setup.jobsLoading || setup.staleJobIds.includes(job.job_id) || job.persistence_in_flight || ['queued', 'running'].includes(job.operation.status)} onClick={() => void setup.retryJobPersistence(job)}
              aria-label={`Retry saving setup status for ${job.operation.model} on ${job.operation.endpoint}`}>Retry saving setup status</button>}</>}
        {job.job_state === 'interrupted' && job.effect_phase && job.effect_state === 'completed' && <p>{setup.staleJobIds.includes(job.job_id) || setupJobPersistencePending(job) ? 'The earlier observation shows the ' : 'The '}{effectNames[job.effect_phase] ?? 'recorded'} step completed. The overall setup was interrupted; its outcome remains unknown.</p>}
        {setupJobNeedsReview(job) && <>{job.effect_state === 'completed' && job.job_state === 'interrupted'
          ? <p>Review the interrupted setup and current conditions before another attempt.</p>
          : <p>The result of an earlier {effectNames[job.setup_action] ?? 'setup'} step is unknown. Check what happened before acknowledging it.</p>}
          {job.archived ? <p>Unarchive this job in the Board, then refresh setup to acknowledge it.</p> : setupJobPersistencePending(job) ? <p>Save the setup status before acknowledging the outcome.</p> :
            <button type="button" disabled={setup.jobsLoading || setup.staleJobIds.includes(job.job_id) || job.job_state === 'running' || job.job_state === 'held'} onClick={() => void setup.acknowledgeJob(job)}
              aria-label={`${job.effect_state === 'completed' && job.job_state === 'interrupted' ? 'Review interrupted setup' : 'Acknowledge unknown setup result'} for ${job.operation.model} on ${job.operation.endpoint}`}>{job.effect_state === 'completed' && job.job_state === 'interrupted' ? 'I reviewed this interrupted setup' : 'I checked this result; acknowledge uncertainty'}</button>}</>}
        {job.cleanup_unconfirmed && <p>Process or staging cleanup is unconfirmed. Acknowledging the outcome does not confirm cleanup.</p>}
        {job.cleanup_unconfirmed && !job.resources?.length && <p>No recoverable process details are available for this job; cleanup remains unconfirmed.</p>}
        {job.resources?.map((resource) => <SetupResource key={resource.resource_id} job={job} resource={resource} setup={setup} />)}
        {job.blocks_current_action === false && <p>This earlier setup does not block the current target.</p>}
      </div>)}
      {setup.jobsNextCursor && <button type="button" disabled={setup.jobsLoading} onClick={() => void setup.readJobs(setup.jobsNextCursor)}>Show more setup history</button>}
      {setup.recoveryReviewRequired && !setup.jobsError && <p>Review all setup history and any unconfirmed cleanup before another attempt.</p>}
    </section>
    <div className="setup__actions">
      <button type="button" className={!running && action ? 'setup__primary' : undefined} aria-disabled={actionDisabled} onClick={() => {
        if (actionDisabled) return;
        if (running) { void setup.cancel(); return; }
        if (!action) { setup.review(); return; }
        if (reply && state) void setup.start({ setup_action: action, expected_config_revision: reply.config_revision,
          expected_endpoint: reply.endpoint, expected_model: state.configured_model });
      }}>
        {running ? 'Cancel embedding setup' : action === 'install' ? 'Install Ollama and pull model' : action === 'pull' ? 'Pull embedding model' : action === 'start' ? 'Start Ollama and prepare model' : 'Check again'}</button>
      {!running && action && <button type="button" aria-disabled={setup.reading} onClick={() => { if (!setup.reading) setup.review(); }}>Check again</button>}
      {running && setup.setupReleasePending && <button type="button" aria-disabled={setup.reading} onClick={() => { if (!setup.reading) setup.review(); }}>Check setup coordination again</button>}
      {running && setup.cancelUnconfirmed && <button type="button" aria-disabled={setup.reading} onClick={() => { if (!setup.reading) setup.read(); }}>Check cancellation again</button>}
      {setup.startUnconfirmed && <button type="button" aria-disabled={setup.reading} onClick={() => { if (!setup.reading) setup.acknowledgeUnconfirmedStart(); }}>Check earlier setup request</button>}
      {setup.startUnconfirmed && <button type="button" disabled={!setup.pendingAttemptReviewAvailable} onClick={() => void setup.prepareNewAttemptAfterReview()}>I reviewed the uncertainty; prepare another attempt</button>}
    </div>
  </section>;
}
