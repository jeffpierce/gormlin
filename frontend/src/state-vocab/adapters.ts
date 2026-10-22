import { stateFor, type PresentationState, type StateOf } from './vocabulary';
import type {
  MeasurementFacts,
  MeasuredDuration,
  MeasuredProgress,
  StateKind,
  StateMeasurements,
  TaskStatusKind,
} from './types';

function measuredFields(facts: MeasurementFacts): StateMeasurements | undefined {
  const fields: { progress?: MeasuredProgress; duration?: MeasuredDuration } = {};
  if (facts.progress !== undefined) fields.progress = facts.progress;
  if (facts.duration !== undefined) fields.duration = facts.duration;
  return fields.progress === undefined && fields.duration === undefined ? undefined : fields;
}

/** Conversation facts must already be classified by their authoritative owner. */
export type ConversationPhase =
  | 'loading'
  | 'no-data'
  | 'empty'
  | 'failed'
  | 'stale'
  | 'denied'
  | 'reconnecting'
  | 'creating'
  | 'unknown';

export interface ConversationFacts extends MeasurementFacts {
  readonly phase: ConversationPhase;
}

export function conversationState(facts: ConversationFacts): PresentationState {
  return stateFor(facts.phase, measuredFields(facts));
}

/** Job/DAG status is the existing seven-value TaskStatus vocabulary. */
export interface JobDagFacts extends MeasurementFacts {
  readonly status: TaskStatusKind;
}

export interface JobDagPresentation {
  readonly state: PresentationState;
  /** Unknown means no measured progress was supplied; it is never a zero value. */
  readonly progressState: PresentationState;
}

export function jobDagState(facts: JobDagFacts): PresentationState {
  return stateFor(facts.status, measuredFields(facts));
}

export function jobDagProgressState(
  status: TaskStatusKind,
  progress: MeasuredProgress | undefined,
): PresentationState {
  return progress === undefined ? stateFor('unknown') : stateFor(status, { progress });
}

export function adaptJobDag(facts: JobDagFacts): JobDagPresentation {
  return {
    state: jobDagState(facts),
    progressState: jobDagProgressState(facts.status, facts.progress),
  };
}

export type ProviderRoutePhase =
  | 'accepted'
  | 'applied'
  | 'saved'
  | 'hot-applied'
  | 'denied'
  | 'failed'
  | 'unavailable'
  | 'unknown';

export type ProviderRouteEvidence = 'unknown' | 'zero-usage-progress';

export interface ProviderRouteFacts extends MeasurementFacts {
  readonly phase: ProviderRoutePhase;
  readonly evidence?: ProviderRouteEvidence;
}

export interface ProviderRoutePresentation {
  readonly state: PresentationState;
  readonly evidenceState: PresentationState;
}

export function providerRouteState(facts: ProviderRouteFacts): PresentationState {
  return stateFor(facts.phase, measuredFields(facts));
}

export function providerRouteEvidenceState(
  evidence: ProviderRouteEvidence | undefined,
): PresentationState {
  return evidence === 'zero-usage-progress'
    ? stateFor('zero-usage-progress')
    : stateFor('unknown');
}

export function adaptProviderRoute(facts: ProviderRouteFacts): ProviderRoutePresentation {
  return {
    state: providerRouteState(facts),
    evidenceState: providerRouteEvidenceState(facts.evidence),
  };
}

export type ComponentHealthPhase =
  | 'healthy'
  | 'temporarily-degraded'
  | 'unavailable'
  | 'unknown';

export interface ComponentHealthFacts extends MeasurementFacts {
  readonly phase: ComponentHealthPhase;
}

export function componentHealthState(facts: ComponentHealthFacts): PresentationState {
  return stateFor(facts.phase, measuredFields(facts));
}

/** Generic fallback for a caller with no classified state evidence. */
export function unknownState(): StateOf<'unknown'> {
  return stateFor('unknown');
}

/** Keeps adapter inputs honest without deriving a state from a mere color. */
export function stateForKind<K extends StateKind>(
  kind: K,
  facts?: MeasurementFacts,
): StateOf<K> {
  return stateFor(kind, facts === undefined ? undefined : measuredFields(facts));
}
