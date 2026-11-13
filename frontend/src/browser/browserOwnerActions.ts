import type { BrowserViewState } from './browserControl';

/**
 * Whether there is agent input for the operator to take. Take the wheel also
 * turns the standing agent grant off (internal/browser/ownership/control.go),
 * so pressing it while the human already holds input only revokes agent
 * browsing. It applies while an agent holds or is acquiring input, or while
 * failed ownership still names an owner or cause to clear.
 */
export function takeWheelAvailable(state: Pick<BrowserViewState, 'attached' | 'input_owner'>): boolean {
  const owner = state.input_owner;
  return owner.state === 'agent' || (owner.state === 'transition' && owner.owner !== null)
    || (owner.state === 'unavailable' && state.attached && (owner.owner !== null || owner.cause !== ''));
}
