import type { HostDiagnosticsReply } from '../bridge/generated/hostDiagnostics.gen';
import { adminTime } from '../admin/adminTime';
import { observedText, runtimeRows } from './diagnosticValues';

// Credential source states in plain words: a shape and a word, never colour alone.
const sourceWords: Readonly<Record<string, string>> = { found: 'found', absent: 'not found', unreachable: 'unreachable' };
function sourceWord(state: string): string { return sourceWords[state] ?? observedText(state); }

export function HostRuntimeDetails({ reply }: { readonly reply: HostDiagnosticsReply | null }) {
  const components = reply?.components;
  const rows = components?.providers.state === 'running' ? components.credential_sources : null;
  return <>
    <div className="diagnostics__sources">
      <h3>Credential sources found</h3>
      {rows ? <ul>{rows.map((row, index) => <li key={row.source_id || index}>
        <span>{observedText(row.provider)} · {observedText(row.label)}</span>{' '}
        <span><span aria-hidden="true">{row.state === 'found' ? '●' : '○'}</span> {sourceWord(row.state)}</span>
        {row.env_name && row.env_name !== row.label ? <span> · {row.env_name}</span> : null}
        {row.cause_type ? <span> · {observedText(row.cause_type)}</span> : null}
      </li>)}</ul> : <p>{observedText(reply?.components?.credential_sources_error)}</p>}
      <p>Source observation: {adminTime(reply?.components?.credential_sources_observed_at, 'not reported')}{reply?.components?.credential_sources_observing === true ? ' · reading current sources…' : ''}</p>
    </div>
    <details className="diagnostics__runtime"><summary>Runtime components and queues</summary>
      <dl className="diagnostics__build">{runtimeRows(reply).map(([label, value]) => <div key={label}>
        <dt>{label}</dt><dd><pre>{observedText(value)}</pre></dd>
      </div>)}</dl>
    </details>
  </>;
}
