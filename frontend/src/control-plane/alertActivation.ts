import type { AlertActivation, AlertActivationTarget, AlertEvent, AlertsView } from '../bridge/generated/alerts.gen';
import { stateFor, type PresentationState, type StateKind } from '../state-vocab';
import { eventLabel } from './alertPresentation';

/**
 * The open-event consumer for an OS notification activation.
 *
 * The host has already decided what the click points at; this module only
 * decides what the surface does about it. There are exactly two outcomes: open
 * the exact event, or show the state of the target that moved. A neighbouring
 * event is never opened, because the host reported a different target than the
 * one that would be navigated to.
 */
export interface ActivationNotice {
  readonly sequence: number;
  /** `available` never reaches a notice: that outcome navigates to the exact event. */
  readonly target: Exclude<AlertActivationTarget, 'available'>;
  readonly state: PresentationState;
  /** What the person reads and hears: the event, then what happened to its target. */
  readonly sentence: string;
  /** The exact coordinates the notification named; technical detail for the element's title, not for reading. */
  readonly identity: string;
}

/** Existing vocabulary words, no new state kinds: a settled hold is completed, a replaced generation is stale. */
const targetStates: Record<Exclude<AlertActivationTarget, 'available'>, StateKind> = {
  settled: 'completed',
  replaced: 'stale',
  unavailable: 'unavailable',
};

const targetSentences: Record<Exclude<AlertActivationTarget, 'available'>, string> = {
  settled: 'That hold is no longer waiting for you.',
  replaced: 'A newer hold replaced the one this notification named.',
  unavailable: 'What this notification named is no longer available.',
};

/** The host's own reason when it gave one, else the target's state in words, after the event's label. */
export function activationSentence(activation: AlertActivation, target: Exclude<AlertActivationTarget, 'available'>): string {
  const detail = activation.reason || targetSentences[target];
  return activation.event_kind ? `${eventLabel(activation.event_kind)}. ${detail}` : detail;
}

/** Identity is the coordinates the host resolved, in the order that selects the event. */
export function activationIdentity(activation: AlertActivation): string {
  const parts = [
    activation.event_kind ? eventLabel(activation.event_kind) : undefined,
    activation.hold_id ? `hold ${activation.hold_id}` : undefined,
    activation.hold_generation !== undefined ? `generation ${activation.hold_generation}` : undefined,
    activation.current_hold_generation !== undefined && activation.current_hold_generation !== activation.hold_generation
      ? `now generation ${activation.current_hold_generation}` : undefined,
    activation.hold_state ? `hold state ${activation.hold_state}` : undefined,
    activation.run_id ? `run ${activation.run_id}` : undefined,
    activation.task_id ? `task ${activation.task_id}` : undefined,
    activation.attempt_id ? `attempt ${activation.attempt_id}` : undefined,
    activation.policy_park_id ? `policy park ${activation.policy_park_id}` : undefined,
    activation.operation_id ? `operation ${activation.operation_id}` : undefined,
    activation.conversation_id ? `conversation ${activation.conversation_id}` : undefined,
  ].filter(Boolean);
  return parts.length > 0 ? parts.join(' · ') : activation.event_id;
}

export type ActivationOutcome =
  | { readonly kind: 'open'; readonly sequence: number; readonly event: AlertEvent }
  | { readonly kind: 'state'; readonly sequence: number; readonly notice: ActivationNotice };

/**
 * Resolves one activation against the snapshot that carried it.
 *
 * `available` is only navigated when the exact event is present in this same
 * snapshot. If the host resolved it but the projection no longer retains it, the
 * surface reports an unavailable target rather than opening whatever is nearest.
 */
export function activationOutcome(view: AlertsView): ActivationOutcome | null {
  const activation = view.activation;
  if (!activation) return null;
  const notice = (target: Exclude<AlertActivationTarget, 'available'>): ActivationOutcome => ({
    kind: 'state', sequence: activation.sequence,
    notice: { sequence: activation.sequence, target, state: stateFor(targetStates[target]),
      sentence: activationSentence(activation, target), identity: activationIdentity(activation) },
  });
  if (activation.target !== 'available') return notice(activation.target);
  const event = view.events.find((candidate) => candidate.id === activation.event_id);
  return event ? { kind: 'open', sequence: activation.sequence, event } : notice('unavailable');
}
