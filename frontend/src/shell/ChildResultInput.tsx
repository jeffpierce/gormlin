import { useState, type ReactNode } from 'react';
import StatusIndicator from '../primitives/status-indicator/StatusIndicator';
import { TranscriptRow } from './TranscriptRow';
import { stateFor } from '../state-vocab';

const INPUT_SCHEMA = 'gormlin.work.child-result-input.v1';
const OBSERVATION_SCHEMA = 'gormlin.work.child-result.v1';
const OUTCOMES = ['completed', 'failed', 'cancelled', 'held', 'interrupted'] as const;
const SOURCE_KINDS = ['admission_decision', 'provider_result', 'conversation_result', 'recovered_completion', 'recovery_retirement', 'unadmitted_stop', 'native_local_abandon', 'ordinary_local_abandon'] as const;
type ChildOutcome = (typeof OUTCOMES)[number];

interface ChildResultObservation {
  readonly schema_version: typeof OBSERVATION_SCHEMA;
  readonly result_id: string;
  readonly receipt_id: string;
  readonly child_work_origin_id: string;
  readonly child: Record<string, unknown>;
  readonly source: Record<string, unknown>;
  readonly outcome: ChildOutcome;
  readonly response?: unknown;
  readonly error?: unknown;
  readonly hold?: unknown;
  readonly quiet_turns?: unknown;
}

interface ChildResultInputValue {
  readonly schema_version: typeof INPUT_SCHEMA;
  readonly observation: ChildResultObservation;
}
export interface ChildResultOpenRequest { readonly resultId: string; readonly parentConversationId: string; readonly parentMessageId: string }

function object(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function nonempty(value: unknown): value is string {
  return typeof value === 'string' && value.length > 0 && value.length <= 512;
}

function hasField(value: Record<string, unknown>, field: string): boolean {
  return Object.prototype.hasOwnProperty.call(value, field);
}

function parseInput(raw: string): ChildResultInputValue | null {
  let value: unknown;
  try { value = JSON.parse(raw); } catch { return null; }
  if (!object(value) || value.schema_version !== INPUT_SCHEMA || !object(value.observation)) return null;
  const observation = value.observation;
  if (observation.schema_version !== OBSERVATION_SCHEMA || !nonempty(observation.result_id) ||
      !nonempty(observation.receipt_id) || !nonempty(observation.child_work_origin_id) ||
      !object(observation.child) || !object(observation.source) ||
      !nonempty(observation.child.conversation_id) || !nonempty(observation.child.standing_agent_id) ||
      !nonempty(observation.child.head_id) || typeof observation.child.generation !== 'number' ||
      !Number.isInteger(observation.child.generation) || observation.child.generation < 0 ||
      !SOURCE_KINDS.includes(observation.source.kind as (typeof SOURCE_KINDS)[number]) ||
      !nonempty(observation.source.operation_id) || !nonempty(observation.source.receipt_id) ||
      !OUTCOMES.includes(observation.outcome as ChildOutcome)) return null;
  if (observation.source.kind === 'recovery_retirement' &&
      (!nonempty(observation.source.recovery_event_id) ||
       !nonempty(observation.invocation_id) || !nonempty(observation.original_operation_id) ||
       !['cancelled', 'failed', 'held'].includes(observation.outcome as string) ||
       hasField(observation, 'response') || hasField(observation, 'error') ||
       hasField(observation.source, 'decision_command_id'))) return null;
  if (observation.source.kind === 'unadmitted_stop' &&
      (observation.outcome !== 'cancelled' ||
       hasField(observation, 'invocation_id') || hasField(observation, 'original_operation_id') ||
       hasField(observation, 'decision_id') || hasField(observation, 'response') ||
       hasField(observation, 'error') || hasField(observation, 'hold') ||
       hasField(observation.source, 'decision_command_id') || hasField(observation.source, 'recovery_event_id'))) return null;
  if ((observation.source.kind === 'native_local_abandon' || observation.source.kind === 'ordinary_local_abandon') && (observation.outcome !== 'interrupted' ||
      !nonempty(observation.invocation_id) || observation.original_operation_id !== observation.source.operation_id)) return null;
  return { schema_version: INPUT_SCHEMA, observation: observation as unknown as ChildResultObservation };
}

function statusFor(outcome: ChildOutcome) {
  if (outcome === 'completed') return stateFor('completed');
  if (outcome === 'failed') return stateFor('failed');
  if (outcome === 'cancelled') return stateFor('cancelled');
  if (outcome === 'held') return stateFor('holding');
  return stateFor('interrupted');
}

function responseText(value: unknown): string | null {
  if (!object(value) || !Array.isArray(value.blocks)) return null;
  const parts = value.blocks
    .filter(object)
    .filter((block) => block.type === 'text' || block.type === 'reasoning')
    .map((block) => typeof block.text === 'string' ? block.text : '')
    .filter((text) => text.length > 0);
  return parts.length === 0 ? null : parts.join('\n');
}

function observedDetail(observation: ChildResultObservation): ReactNode {
  if (observation.source.kind === 'recovery_retirement') return <span>{observation.outcome === 'held'
    ? 'The provider completed, but its reply was not adopted. Dependent work remains waiting.'
    : 'Recovery confirmed the provider stopped. The prior attempt was retired.'}</span>;
  if (observation.source.kind === 'unadmitted_stop') return <span>Child was cancelled before provider admission.</span>;
  if (observation.response !== undefined) {
    const text = responseText(observation.response);
    return text === null ? <span>No child response was recorded.</span> : <p className="gormlinTranscript__text">{text}</p>;
  }
  if (observation.error !== undefined) return <span>Child reported an error.</span>;
  if (observation.hold !== undefined) return <span>Child execution is being held.</span>;
  return <span>No child response was recorded.</span>;
}

/** Turns the child ended with no text while its own work ran; the host recorded them without waking this conversation and folds their count into this result. */
function quietTurns(observation: ChildResultObservation): number {
  const fold = observation.quiet_turns;
  return object(fold) && typeof fold.count === 'number' && Number.isInteger(fold.count) && fold.count > 0 ? fold.count : 0;
}

function observedSummary(observation: ChildResultObservation): string {
  if (observation.response !== undefined) {
    const text = responseText(observation.response);
    return text === null ? 'No child response was recorded.' : text.replace(/\s+/g, ' ').trim();
  }
  if (observation.error !== undefined) return 'Child reported an error.';
  if (observation.hold !== undefined) return 'Child execution is being held.';
  return 'No child response was recorded.';
}

/** Recognized schema view only; parsing text does not confer host authority. */
export function renderChildResultInput(text: string, onOpen?: (request: ChildResultOpenRequest) => void, parentConversationId?: string, parentMessageId?: string): ReactNode | null {
  const value = parseInput(text);
  if (value === null) return null;
  return <WorkerResultRow observation={value.observation} onOpen={onOpen} parentConversationId={parentConversationId} parentMessageId={parentMessageId} />;
}

/* Drawn by THE transcript row (TranscriptRow.tsx), like tool calls and
 * thinking: one row, chevron in the same place, details in the same panel.
 * A child's actual reply starts expanded so it is never hidden by default. */
function WorkerResultRow({ observation, onOpen, parentConversationId, parentMessageId }: {
  readonly observation: ChildResultObservation;
  readonly onOpen?: (request: ChildResultOpenRequest) => void;
  readonly parentConversationId?: string;
  readonly parentMessageId?: string;
}) {
  const status = statusFor(observation.outcome);
  const word: string = status.word;
  const hasReply = observation.response !== undefined && responseText(observation.response) !== null;
  const [expanded, setExpanded] = useState(hasReply);
  const summary = observedSummary(observation);
  const quiet = quietTurns(observation);
  const markdown = observation.response === undefined ? summary : responseText(observation.response) ?? summary;
  return <TranscriptRow kind="worker" stateKind={status.kind} contextMenuMessageId={observation.result_id}
    contextMenuMarkdown={markdown} contextMenuFailed={false} glyph={<StatusIndicator state={status} showWord={false} />}
    name="subagent" summary={expanded ? '' : summary} stateWord={word} stateColor={status.textColorToken}
    ariaLabel={`Worker result, ${word}${expanded ? '' : `: ${summary}`}`} expanded={expanded} onToggle={() => setExpanded((open) => !open)}>
    <div className="gormlinTranscript__workerReply" data-context-menu-message-content="">{observedDetail(observation)}</div>
    {quiet > 0 ? <p className="toolCallRow__metadata">{quiet === 1 ? '1 earlier turn' : `${quiet} earlier turns`} ended with no text while this child's own work ran; recorded without waking this conversation.</p> : null}
    {onOpen && parentConversationId && parentMessageId ? <button type="button" className="toolCallRow__action" onClick={() => onOpen({ resultId: observation.result_id, parentConversationId, parentMessageId })}>Open child conversation</button> : null}
    <details className="toolCallRow__resultDetails"><summary className="toolCallRow__resultDetailsSummary">Technical details</summary>
      <dl className="toolCallRow__resultDetailsBody">
        <dt>Outcome</dt><dd>{observation.outcome}</dd>
        <dt>Child work</dt><dd>{observation.child_work_origin_id}</dd>
        <dt>Result</dt><dd>{observation.result_id}</dd>
        <dt>Receipt</dt><dd>{observation.receipt_id}</dd>
        <dt>Source operation</dt><dd>{String(observation.source.operation_id)}</dd>
        <dt>Source receipt</dt><dd>{String(observation.source.receipt_id)}</dd>
        {quiet > 0 ? <><dt>Quiet turns folded</dt><dd>{quiet}</dd></> : null}
      </dl>
    </details>
  </TranscriptRow>;
}
