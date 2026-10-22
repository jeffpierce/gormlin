import { text as textTokens } from '../tokens';
import '../tokens/index.css';

/** Metadata-only host attachment indicator; it does not imply provider health. */
export function DiagnosticHostStateGlyph({ connected }: { readonly connected: boolean }) {
  const word = connected ? 'host' : 'no-host';
  const colorToken = connected ? textTokens.state.completed : textTokens.state.pending;
  return (
    <span className="diagnosticView__hostGlyph" role="status" aria-live="polite" aria-atomic="true">
      <svg width="15" height="15" viewBox="0 0 12 12" aria-hidden="true" focusable="false" style={{ color: colorToken }}>
        {connected ? <circle cx="6" cy="6" r="5" fill="currentColor" /> : <circle cx="6" cy="6" r="4" fill="none" stroke="currentColor" strokeWidth="1.5" strokeDasharray="2 2" />}
      </svg>
      <span style={{ color: colorToken }}>{word}</span>
    </span>
  );
}

export default DiagnosticHostStateGlyph;
