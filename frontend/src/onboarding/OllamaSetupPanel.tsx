import { setupCause } from './setupDiagnostics';
import type { RefObject } from 'react';
import type { OllamaSetupController } from './useOllamaSetup';
import { ollamaSetupAction, ollamaSetupReady, ollamaSetupRunning } from './ollamaSetupState';
import { OnboardingStateRow } from './OnboardingStateRow';
import { stateFor } from '../state-vocab';

const stages: Readonly<Record<string, string>> = { detect: 'Checking Ollama', install_download: 'Downloading Ollama', install_launch: 'Starting Ollama', reconnect: 'Connecting to Ollama', pull: 'Pulling the embedding model', verify: 'Verifying the embedding model' };
/** One actual action, permission copy and progress view for both surfaces. */
export function OllamaSetupPanel({ setup, heading }: { readonly setup: OllamaSetupController; readonly heading?: RefObject<HTMLHeadingElement> }) {
  const reply = setup.reply; const state = reply?.setup_state; const operation = reply?.operation;
  const action = ollamaSetupAction(state); const running = ollamaSetupRunning(reply); const prepared = ollamaSetupReady(state);
  return <section className="setup__question" aria-label="Ollama embedding setup">
    <h2 ref={heading} tabIndex={heading ? -1 : undefined}>Prepare local embeddings?</h2>
    <p>Vector storage will not work until Ollama is running and the configured embedding model is ready.</p>
    {!state && <OnboardingStateRow state={stateFor('loading')} line="Checking Ollama and the configured embedding model" />}
    {state && <>
      <p>Configured embedding model: <strong>{state.configured_model}</strong></p>
      <OnboardingStateRow state={stateFor(prepared ? 'healthy' : running || setup.reading ? 'loading' : state.cause ? 'unavailable' : 'pending')}
        line={prepared ? 'Ollama and the embedding model are ready' : running ? stages[operation?.stage ?? ''] ?? 'Preparing Ollama embeddings'
          : state.daemon_state === 'reachable' ? state.embedding_state === 'missing' ? 'Embedding model is missing' : 'Embedding model has not been observed' : state.install_state === 'missing' ? 'Ollama is not installed' : 'Ollama has not connected'}
        cause={(operation?.cause || state.cause) ? setupCause({ code: operation?.cause || state.cause }) : undefined} />
      {action === 'install' && <><p>Allow Gormlin to install Ollama and pull this embedding model?</p>
        <ul>{state.install_effects.map((effect, index) => <li key={index}>{effect}</li>)}</ul>
        {state.minimum_os && <p>Requires {state.platform === 'darwin' ? 'macOS' : state.platform} {state.minimum_os} or later.</p>}</>}
      {action === 'pull' && <p>Allow Gormlin to pull this model to the configured Ollama server?</p>}
      {action === 'start' && <p>Allow Gormlin to start the installed Ollama application and pull this embedding model?</p>}
      {running && operation && <p role="status">{operation.status === 'queued' ? 'Waiting to start' : stages[operation.stage ?? ''] ?? 'Preparing embeddings'}
        {operation.total > 0 && operation.stage === 'pull' ? ` · ${operation.completed} / ${operation.total} bytes` : ''}</p>}
      {operation && ['failed', 'cancelled'].includes(operation.status) && <OnboardingStateRow state={stateFor(operation.status === 'failed' ? 'failed' : 'cancelled')}
        line={operation.status === 'failed' ? 'Embedding setup failed' : 'Embedding setup cancelled'} cause={operation.cause ? setupCause({ code: operation.cause }) : undefined} />}
      {state.digest && prepared && <p>Local model digest verified.</p>}
    </>}
    {setup.error && <OnboardingStateRow state={stateFor('unavailable')} line={setup.error} live="alert" retry={{ run: setup.read, label: 'Check again' }} />}
    <div className="setup__actions">
      {action && !running && <button type="button" className="setup__primary" disabled={setup.reading || Boolean(setup.error)} onClick={() => void setup.start()}>
        {action === 'install' ? 'Install Ollama and pull model' : action === 'pull' ? 'Pull embedding model' : 'Start Ollama and prepare model'}</button>}
      {running && <button type="button" disabled={setup.reading} onClick={() => void setup.cancel()}>Cancel embedding setup</button>}
      {!running && !setup.error && <button type="button" disabled={setup.reading} onClick={() => setup.read()}>Check again</button>}
    </div>
  </section>;
}
