import { useId } from 'react';
import type { KeyChoice } from '../admin/addAccountExisting';

/*
 * Shown only when the host found a key in the environment: use that key, or
 * paste a different one for a separately paid account (a company key while a
 * personal one sits in the shell profile). Shared by Onboarding and Admin.
 */
export function KeySourceChoice({ value, onChange, disabled, className }: {
  readonly value: KeyChoice; readonly onChange: (next: KeyChoice) => void;
  readonly disabled: boolean; readonly className?: string;
}) {
  const name = useId();
  return <fieldset className={className}>
    <legend>Which key should this account use?</legend>
    <label><input type="radio" name={name} checked={value === 'found'} disabled={disabled}
      onChange={() => onChange('found')} /> The key found in your environment</label>
    <label><input type="radio" name={name} checked={value === 'paste'} disabled={disabled}
      onChange={() => onChange('paste')} /> A different key I paste</label>
  </fieldset>;
}
