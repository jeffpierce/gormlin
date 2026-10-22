import type { ComposerOperation } from './composerTypes';
import { operationStateLabel } from './composerOperationLabel';
import './TranscriptOperationRows.css';

export function TranscriptOperationRows({ operations, onCancel }: {
  readonly operations: readonly ComposerOperation[];
  readonly onCancel: (operationId: string) => void;
}) {
  const active = operations.filter((operation) => ['requested', 'pending', 'cancelling'].includes(operation.state));
  if (active.length === 0) return null;
  return <div className="transcriptOperationRows" aria-label="Message operations" aria-live="polite">
    {active.map((operation) => <div className="transcriptOperationRows__row" key={operation.requestId} data-operation-id={operation.operationId ?? undefined}>
      <span><strong>{operation.label}</strong> <span>{operationStateLabel(operation.state)}</span></span>
      {operation.state === 'pending' && operation.operationId !== null && <button type="button" className="target-size"
        aria-label={`Cancel ${operation.label}`} onClick={() => onCancel(operation.operationId!)}>Cancel</button>}
    </div>)}
  </div>;
}
