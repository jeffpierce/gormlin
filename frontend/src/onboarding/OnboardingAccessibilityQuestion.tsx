import type { RefObject } from 'react';
import type { PageAccessibilityController } from './usePageAccessibilityPreference';
import { OnboardingStateRow } from './OnboardingStateRow';
import { stateFor } from '../state-vocab';

export function OnboardingAccessibilityQuestion({ preference, heading, onAnswered }: {
  readonly preference: PageAccessibilityController; readonly heading: RefObject<HTMLHeadingElement>; readonly onAnswered: () => void;
}) {
  return <section className="setup__question">
    <h2 ref={heading} tabIndex={-1}>Use automatic page accessibility?</h2>
    <p>Save a default preference for automatic page accessibility transforms and generated image alt text.</p>
    {preference.error && <OnboardingStateRow state={stateFor('unavailable')} line={preference.error} live="alert" retry={{ run: preference.read }} />}
    <div className="setup__actions">
      <button type="button" className="setup__primary" onClick={() => { preference.choose('auto'); onAnswered(); }}>Accept</button>
      <button type="button" onClick={() => { preference.choose('none'); onAnswered(); }}>Decline</button>
    </div>
  </section>;
}
