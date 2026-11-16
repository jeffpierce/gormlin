import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import type { APIKeyProvider } from '../bridge/generated/providers.gen';
import type { OnboardingAPIKeyController } from './useOnboardingAPIKeys';

interface Props {
  readonly provider: APIKeyProvider;
  readonly label: string;
  /** The key's shape, shown as the field's placeholder. */
  readonly placeholder: string;
  /** The provider's key page, linked beside the field. */
  readonly keyPageUrl?: string;
  readonly controller?: OnboardingAPIKeyController;
  readonly disabled?: boolean;
  readonly describedBy: string;
  /** When present, a Verify button sits beside the field and runs the same connect as Continue. */
  readonly onVerify?: () => void;
  readonly verifyDisabled?: boolean;
}

/** Connect in the parent connects the pasted key and route in one action. */
export function OnboardingAPIKeyField({ provider, label, placeholder, keyPageUrl, controller, disabled, describedBy, onVerify, verifyDisabled }: Props) {
  const value = controller?.value(provider) ?? '';
  const status = controller?.status(provider) ?? 'idle';
  const busy = status === 'connecting';
  const error = controller?.error(provider);
  // A field with nothing to report says nothing; the placeholder is the instruction.
  const wording = error ?? (busy ? 'Connecting provider…'
    : value ? 'Ready to connect'
      : status === 'connected' ? 'Provider connected'
        : status === 'unconfirmed' ? 'Connection outcome is not confirmed; Continue resends the same request'
        : status === 'interrupted' ? 'Connection was interrupted before its outcome was observed'
          : '');
  const state = status === 'interrupted' ? 'interrupted' : error ? 'failed' : busy ? 'loading'
    : status === 'connected' ? 'healthy' : value ? 'pending' : 'empty';
  const fieldId = 'setup-' + provider + '-connection';
  return <div className="onboarding__keyField">
    <label htmlFor={fieldId}>{label}</label>
    <div className="onboarding__laneFields">
      <input id={fieldId} type="password" value={value} placeholder={placeholder} disabled={disabled || !controller || busy}
        onChange={(event) => controller?.setValue(provider, event.target.value)} autoComplete="off" spellCheck={false}
        aria-invalid={status === 'failed' ? true : undefined} aria-describedby={describedBy} />
      {onVerify && <button type="button" disabled={verifyDisabled || disabled || busy || !controller} onClick={onVerify}>Verify</button>}
      {keyPageUrl && <a className="onboarding__keyLink" href={keyPageUrl} target="_blank" rel="noreferrer">Open key page</a>}
      {controller && wording !== '' && <span id={describedBy} className={'onboarding__detection onboarding__detection--' + state}
        role="status">
        <span aria-hidden="true"><StatusIndicator state={stateFor(state)} showWord={false} inheritColor /></span><span>{wording}</span>
      </span>}
    </div>
  </div>;
}
