import { useId, type ReactElement } from 'react';
import type { ContextWindowMeasurement } from '../bridge/generated/usage.gen';
import { windowChoiceHint, windowChoiceInForce, windowChoiceOptions } from './contextWindowChoiceText';
import './ContextWindowChoice.css';

export interface ContextWindowChoiceProps {
  readonly measurement: ContextWindowMeasurement | undefined;
  /** The conversation's window choice as the host last reported it: '', 'price_line' or 'full'. */
  readonly choice: string;
  readonly busy: boolean;
  /** True while the conversation cannot take the command (host not ready, not attached). */
  readonly disabled?: boolean;
  readonly error: string | null;
  readonly onChange: (value: 'price_line' | 'full') => void;
}

/** Two-way choice for the current conversation; absent when the model has no price line. */
export function ContextWindowChoice({ measurement, choice, busy, disabled = false, error, onChange }: ContextWindowChoiceProps): ReactElement | null {
  const name = useId();
  const options = windowChoiceOptions(measurement);
  if (options === null) return null;
  const inForce = windowChoiceInForce(choice, measurement);
  return <fieldset className="contextWindowChoice" disabled={busy || disabled} aria-busy={busy} aria-describedby={`${name}-hint`}>
    <legend>Context window</legend>
    {options.map((option) => <label key={option.value} className="contextWindowChoice__option">
      <input type="radio" name={name} value={option.value} checked={inForce === option.value} onChange={() => onChange(option.value)} />
      <span>{option.label}</span>
    </label>)}
    <p id={`${name}-hint`} className="contextWindowChoice__hint">{busy ? 'Saving…' : windowChoiceHint(choice)}</p>
    {error !== null ? <p className="contextWindowChoice__error" role="alert">{error}</p> : null}
  </fieldset>;
}

export default ContextWindowChoice;
