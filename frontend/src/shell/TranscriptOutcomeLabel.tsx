import { useEffect } from 'react';
import { StatusIndicator } from '../primitives/status-indicator';
import { stateFor } from '../state-vocab';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import type { TurnOutcomeLabel } from './transcriptPresentation';

// One observation per operation and outcome, however often the transcript repaints.
const reported = new Set<string>();
const MAX_REPORTED = 2000;

/** A stopped or interrupted turn's state as one word beside its heading.
 * The cause stays available in collapsed technical details. */
export function TranscriptOutcomeLabel({ label }: { readonly label?: TurnOutcomeLabel }) {
  useEffect(() => {
    if (label === undefined) return;
    const key = `${label.operationId}:${label.outcome}`;
    if (reported.has(key)) return;
    if (reported.size >= MAX_REPORTED) reported.clear();
    reported.add(key);
    reportActiveUIEvent({ level: 'debug', event: 'transcript.turn_outcome_label', surface: 'chat', operation_id: label.operationId, fields: {
      outcome: label.outcome, word: 'Stopped.',
      host_note_omitted: label.hostNoteOmitted, outcome_rows_omitted: label.outcomeRowsOmitted,
      cause_in_details: label.cause !== undefined,
    } });
  }, [label?.operationId, label?.outcome]);
  if (label === undefined) return null;
  const interrupted = label.outcome === 'interrupted';
  return <>
    <span className="gormlinTranscript__outcome">
      <StatusIndicator state={stateFor(interrupted ? 'interrupted' : 'cancelled')} showWord={false} />Stopped.
    </span>
    {label.cause !== undefined && <details className="gormlinTranscript__outcomeDetails">
      <summary>Technical details</summary><p>{label.cause}</p>
    </details>}
  </>;
}
