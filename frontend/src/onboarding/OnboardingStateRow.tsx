/**
 * One state row: glyph, state word, label. It is the only way the conversation
 * shows a state, so no screen can narrate one instead.
 *
 * The glyph and the word both come from StatusIndicator / stateFor, so colour is
 * never the only channel and the accessible name is always present. `cause` is
 * the host's own classified refusal word when it sent one - a closed vocabulary,
 * never free text and never a sentence.
 */
import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import type { PresentationState } from '../state-vocab';

export interface OnboardingStateRowProps {
  readonly state: PresentationState;
  readonly line: string;
  readonly cause?: string;
  /** 'alert' for a row a person must act on; the default 'status' does not steal focus. */
  readonly live?: 'status' | 'alert';
}

export function OnboardingStateRow({ state, line, cause, live = 'status' }: OnboardingStateRowProps) {
  return <p className={`setup__row setup__row--${state.kind}`} role={live}>
    <StatusIndicator state={state} className="setup__rowState" inheritColor />
    <span className="setup__rowLine">{line}</span>
    {cause !== undefined && <span className="setup__rowCause">{cause}</span>}
  </p>;
}

export default OnboardingStateRow;
