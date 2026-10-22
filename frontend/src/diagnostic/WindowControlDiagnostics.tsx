import { useSyncExternalStore } from 'react';
import {
  readDiagnosticMetadata,
  subscribeDiagnosticMetadata,
} from './metadataRing';

function formatScalar(value: string | number | boolean | null): string {
  return value === null ? 'null' : String(value);
}

/** Read-only Admin view of the bounded titlebar diagnostic receipts. */
export function WindowControlDiagnostics() {
  const entries = useSyncExternalStore(
    subscribeDiagnosticMetadata,
    readDiagnosticMetadata,
    readDiagnosticMetadata,
  );

  return (
    <div className="diagnosticView__panel" aria-label="Window control metadata">
      <h2 className="diagnosticView__heading">Window control metadata</h2>
      <p className="diagnosticView__empty">
        Bounded receipts show titlebar sends and native replies. No transcript or page bodies are retained.
      </p>
      <ul className="diagnosticView__log">
        {entries.length === 0 ? (
          <li className="diagnosticView__mono">No window-control metadata observed yet.</li>
        ) : entries.map((entry) => (
          <li key={entry.id} className="diagnosticView__mono">
            {entry.time} · {entry.kind} · {Object.entries(entry.fields)
              .map(([key, value]) => `${key}=${formatScalar(value)}`)
              .join(' · ')}
          </li>
        ))}
      </ul>
    </div>
  );
}

export default WindowControlDiagnostics;
