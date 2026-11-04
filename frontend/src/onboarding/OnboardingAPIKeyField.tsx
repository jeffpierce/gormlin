import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import type { APIKeyProvider } from '../bridge/generated/providers.gen';
import type { OnboardingAPIKeyController } from './useOnboardingAPIKeys';
import { providerKeyGuidance } from '../providers/providerKeyGuidance';

interface Props {
  readonly provider: APIKeyProvider;
  readonly label: string;
  readonly placeholder: string;
  readonly controller?: OnboardingAPIKeyController;
  readonly disabled?: boolean;
  readonly describedBy: string;
}

/** Connect in the parent connects the pasted key and route in one action. */
export function OnboardingAPIKeyField({ provider, label, placeholder, controller, disabled, describedBy }: Props) {
  const value = controller?.value(provider) ?? '';
  const status = controller?.status(provider) ?? 'idle';
  const busy = status === 'connecting';
  const error = controller?.error(provider);
  const wording = error ?? (busy ? 'Connecting provider…'
    : value ? 'Ready to connect'
      : status === 'connected' ? 'Provider connected'
        : status === 'unconfirmed' ? 'Connection outcome is not confirmed; Connect provider resends the same request'
        : status === 'interrupted' ? 'Connection was interrupted before its outcome was observed'
          : 'Paste a key, then Connect provider');
  const state = status === 'interrupted' ? 'interrupted' : error ? 'failed' : busy ? 'loading'
    : status === 'connected' ? 'healthy' : value ? 'pending' : 'empty';
  const guidance = providerKeyGuidance[provider];
  const fieldId = 'setup-' + provider + '-connection';
  return <div className="onboarding__keyField">
    <label htmlFor={fieldId}>{label}</label>
    <p className="onboarding__keyGuidance">Get a key from {guidance.where}{guidance.url && <> <a href={guidance.url} target="_blank" rel="noreferrer">Open key page</a></>}</p>
    <p className="onboarding__keyShape">Looks like <code>{guidance.looksLike}</code></p>
    <div className="onboarding__laneFields">
      <input id={fieldId} type="password" value={value} placeholder={placeholder} disabled={disabled || !controller || busy}
        onChange={(event) => controller?.setValue(provider, event.target.value)} autoComplete="off" spellCheck={false}
        aria-invalid={status === 'failed' ? true : undefined} aria-describedby={describedBy} />
      {controller && <span id={describedBy} className={'onboarding__detection onboarding__detection--' + state}
        role="status">
        <span aria-hidden="true"><StatusIndicator state={stateFor(state)} showWord={false} inheritColor /></span><span>{wording}</span>
      </span>}
    </div>
  </div>;
}
