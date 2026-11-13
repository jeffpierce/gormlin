import { useEffect } from 'react';
import { StatusIndicator } from '../primitives/status-indicator';
import { stateFor } from '../state-vocab';
import { reportActiveUIEvent } from '../diagnostic/uiEvent';
import type { TurnOutcomeLabel } from './transcriptPresentation';

// One observation per operation and outcome, however often the transcript repaints.
const reported = new Set<string>();
const MAX_REPORTED = 2000;

/** A stopped or interrupted turn's state as one word beside its heading:
 * Stopped when the reply was cancelled, Interrupted when its final result never
 * arrived. The cause is on hover; the reply gains no extra line or row. */
export function TranscriptOutcomeLabel({ label }: { readonly label?: TurnOutcomeLabel }) {
  useEffect(() => {
    if (label === undefined) return;
    const key = `${label.operationId}:${label.outcome}`;
    if (reported.has(key)) return;
    if (reported.size >= MAX_REPORTED) reported.clear();
    reported.add(key);
    reportActiveUIEvent({ level: 'debug', event: 'transcript.turn_outcome_label', surface: 'chat', operation_id: label.operationId, fields: {
      outcome: label.outcome, word: label.outcome === 'interrupted' ? 'Interrupted' : 'Stopped',
      host_note_omitted: label.hostNoteOmitted, outcome_rows_omitted: label.outcomeRowsOmitted,
      cause_on_hover: label.cause !== undefined,
    } });
  }, [label?.operationId, label?.outcome]);
  if (label === undefined) return null;
  const interrupted = label.outcome === 'interrupted';
  return <span className="gormlinTranscript__outcome" title={label.cause}>
    <StatusIndicator state={stateFor(interrupted ? 'interrupted' : 'cancelled')} showWord={false} />{interrupted ? 'Interrupted' : 'Stopped'}
  </span>;
}
