import { DESIGN_STEPS, type DesignStep } from './onboardingSteps';

export interface OnboardingStepperProps {
  readonly current: DesignStep;
  /** A finished step is a button that returns the person to it. */
  readonly onGoto: (step: DesignStep) => void;
}

/** The three steps in the rail: the current one is marked, finished ones carry a done tag and go back on press. */
export function OnboardingStepper({ current, onGoto }: OnboardingStepperProps) {
  const at = DESIGN_STEPS.indexOf(current);
  return <ol className="onboarding__steps">
    {DESIGN_STEPS.map((label, index) => {
      const done = index < at;
      const className = ['onboarding__step', index === at ? 'onboarding__step--current' : '', done ? 'onboarding__step--done' : '']
        .filter(Boolean).join(' ');
      const body = <>
        <span aria-hidden="true">{index + 1}</span>
        <strong>{label}</strong>
        {done && <em>done</em>}
      </>;
      return <li key={label}>
        {done
          ? <button type="button" className={className} onClick={() => onGoto(label)}>{body}</button>
          : <div className={className} aria-current={index === at ? 'step' : undefined}>{body}</div>}
      </li>;
    })}
  </ol>;
}
