import { CodedMessage } from '../shell/CodedMessage';
import { useId, useState } from 'react';
import type { HostClient } from '../bridge/client';
import { useOllamaModelPull, pullFinished } from './useOllamaModelPull';

const percent = (completed: number, total: number): number | null => total > 0 ? Math.min(100, Math.round((completed / total) * 100)) : null;

/** Pull a model onto the host's local Ollama, with progress and cancel. */
export function OllamaModelPull({ client, onPulled }: { readonly client: HostClient; readonly onPulled: () => void }) {
  const id = useId();
  const [model, setModel] = useState('');
  const pull = useOllamaModelPull(client, onPulled);
  const { operation } = pull;
  const running = pull.tracking || (operation !== null && !pullFinished(operation));
  const progress = operation ? percent(operation.completed, operation.total) : null;
  const outcome = operation === null ? '' : operation.status === 'succeeded' ? `${operation.model} is on ${operation.endpoint}.`
    : operation.status === 'failed' ? `Pull of ${operation.model} failed${operation.cause ? `: ${operation.cause}` : ''}.`
    : operation.status === 'cancelled' ? `Pull of ${operation.model} was cancelled.` : '';
  return <form className="providerAccounts__pull" aria-label="Pull a model" onSubmit={(event) => { event.preventDefault(); if (model.trim() && !running && !pull.starting) void pull.start(model.trim()); }}>
    <label htmlFor={`${id}-model`}>Pull a model</label>
    <input id={`${id}-model`} value={model} onChange={(event) => setModel(event.target.value)} disabled={running || pull.starting} autoComplete="off" spellCheck={false} placeholder="for example llama3.2" aria-describedby={`${id}-note`} />
    <button type="submit" disabled={!model.trim() || running || pull.starting}>{pull.starting ? 'Starting…' : 'Pull'}</button>
    {running && operation && !pullFinished(operation) && <button type="button" onClick={() => void pull.cancel()}>Cancel pull</button>}
    {pull.tracking && <button type="button" onClick={pull.check}>Check pull status</button>}
    <small id={`${id}-note`}>Downloads onto the Ollama set under General &rsaquo; Embedding ollama URL.</small>
    {running && operation && <span className="providerAccounts__meta">
      {progress === null ? <span>{operation.status === 'queued' ? 'Queued' : 'Pulling'} {operation.model}…</span>
        : <><progress max={100} value={progress} aria-label={`Pulling ${operation.model}`} /> <span>{progress}%</span></>}
    </span>}
    <span role="status" className="providerAccounts__meta">{running && operation ? operation.cause === 'cancel_requested' ? `Cancellation requested for ${operation.model}.` : `${operation.status === 'queued' ? 'Queued' : 'Pulling'} ${operation.model}.` : pull.tracking ? 'Pull outcome is unconfirmed. Check its status.' : outcome}</span>
    {pull.error && <span className="providerAccounts__cause" role="alert"><CodedMessage text={pull.error} /></span>}
  </form>;
}
