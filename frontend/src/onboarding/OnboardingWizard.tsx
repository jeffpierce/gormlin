import { useEffect, useRef } from 'react';
import type { HostClient, HostReady } from '../bridge/client';
import type { ProviderTopologyObservation } from '../admin/providerTopologyObservation';
import type { PageAccessibilityController } from './usePageAccessibilityPreference';
import type { ModelDefaultController } from './useModelDefaultPreference';
import { useOnboardingFlow } from './useOnboardingFlow';
import { useOllamaSetup } from './useOllamaSetup';
import { ollamaSetupAction, ollamaSetupContinueLabel, ollamaSetupReady, ollamaSetupRunning } from './ollamaSetupState';
import { OnboardingProviderQuestion } from './OnboardingProviderQuestion';
import { OnboardingModelQuestion } from './OnboardingModelQuestion';
import { OnboardingAccessibilityQuestion } from './OnboardingAccessibilityQuestion';
import { OllamaSetupPanel } from './OllamaSetupPanel';
import { OnboardingStateRow } from './OnboardingStateRow';
import { useOnboardingInputObservation } from './useOnboardingInputObservation';
import { stateFor } from '../state-vocab';
import raccoon from '../assets/raccoon.svg';
import './onboarding.css';
import './setup-conversation.css';

export interface OnboardingWizardProps {
  readonly client: HostClient; readonly topology: ProviderTopologyObservation; readonly ready?: HostReady | null;
  readonly accessibility: PageAccessibilityController; readonly modelDefault: ModelDefaultController;
  readonly onSkip?: () => void; readonly onOpenGormlin?: () => Promise<void> | void;
}
const titles = { provider: 'Connect a provider', model: 'Choose a starting model', ollama: 'Local embeddings', accessibility: 'Page accessibility', done: 'Open Gormlin' } as const;
/** Conditional questions use the same provider/setup actions available in Admin. */
export function OnboardingWizard({ client, topology, ready, accessibility, modelDefault, onSkip, onOpenGormlin }: OnboardingWizardProps) {
  useOnboardingInputObservation(client);
  const flow = useOnboardingFlow(client, topology, ready, modelDefault);
  const ollama = useOllamaSetup(client);
  const heading = useRef<HTMLHeadingElement>(null);
  const ollamaEntry = useRef<number>();
  const accessibilityEntry = useRef<number>();
  useEffect(() => {
    if (flow.step === 'ollama') { ollamaEntry.current = ollama.version; ollama.read(); }
    else ollamaEntry.current = undefined;
    // Every visit requests a current check, even when an earlier read was ready.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [flow.step]);
  useEffect(() => {
    if (flow.step === 'ollama' && ollamaEntry.current !== undefined && ollama.version > ollamaEntry.current
      && !ollamaSetupRunning(ollama.reply) && ollamaSetupReady(ollama.reply?.setup_state)) flow.finishOllama();
  }, [flow, ollama.reply, ollama.version]);
  useEffect(() => {
    if (flow.step === 'accessibility') { accessibilityEntry.current = accessibility.version; accessibility.read(); }
    else accessibilityEntry.current = undefined;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [flow.step]);
  const accessibilityCurrent = accessibilityEntry.current !== undefined && accessibility.version > accessibilityEntry.current;
  useEffect(() => { heading.current?.focus({ preventScroll: true }); }, [flow.step, accessibilityCurrent]);
  useEffect(() => {
    if (flow.step === 'accessibility' && accessibilityCurrent && accessibility.preference !== '') flow.answerAccessibility();
  }, [flow, accessibilityCurrent, accessibility.preference]);
  const continueAction = flow.step === 'provider' ? () => void flow.continueProvider()
    : flow.step === 'model' ? flow.continueModel : flow.step === 'ollama' ? flow.finishOllama
      : () => { void onOpenGormlin?.(); };
  const label = flow.step === 'provider' ? flow.chosenAccount ? 'Continue' : 'Connect provider'
    : flow.step === 'model' ? 'Save starting model and continue' : flow.step === 'ollama' ? ollamaSetupContinueLabel(ollamaSetupAction(ollama.reply?.setup_state)) : 'Open Gormlin';
  const disabled = flow.step === 'provider' ? flow.busy || !flow.canContinueProvider
    : flow.step === 'model' ? !flow.modelId || !flow.models.observed : onOpenGormlin === undefined && flow.step !== 'ollama';
  return <div className="onboarding setup" aria-label="Gormlin first-run setup">
    <aside className="onboarding__rail">
      <img className="onboarding__mark" src={raccoon} alt="" />
      <h1>{titles[flow.step]}</h1>
      <p>Choose a provider and starting model. Gormlin also checks local embeddings and asks for your page accessibility preference.</p>
      <div className="onboarding__skipNote"><strong>SKIPPABLE</strong>
        <p>You can open setup again from Admin. Chat needs a provider connection and model choice to send a message.</p></div>
    </aside>
    <main className="onboarding__main">
      <div className="onboarding__content">
        {flow.error && <OnboardingStateRow state={stateFor('failed')} line={flow.error} live="alert" retry={{ run: flow.retry }} />}
        {flow.account.connectError && <OnboardingStateRow state={flow.account.connectErrorState ?? stateFor('failed')} line={flow.account.connectError} live="alert" />}
        {modelDefault.error && <OnboardingStateRow state={stateFor('unavailable')} line={modelDefault.error} live="alert" retry={{ run: modelDefault.read }} />}
        {modelDefault.persisting && <OnboardingStateRow state={stateFor('loading')} line="Saving the starting model" />}
        {flow.step === 'provider' && <OnboardingProviderQuestion account={flow.account} compat={flow.compat} busy={flow.busy} heading={heading} selectedAccount={flow.chosenAccount}
          otherAccounts={flow.existingAccounts} onSetUpAnother={flow.declineExisting} />}
        {flow.step === 'model' && <>
          <OnboardingModelQuestion route={flow.compat.kind ? { label: flow.compat.controller.values.displayName || 'Host' } : flow.account.route} models={flow.models} modelId={flow.modelId} busy={false} onModel={flow.setModelId} heading={heading} />
          {flow.route && flow.route.execution_modes.length > 1 && <label>Execution mode<select value={flow.mode}
            onChange={(event) => flow.setMode(event.target.value as typeof flow.mode)}>{flow.route.execution_modes.map((mode) => <option key={mode} value={mode}>{mode === 'ordinary' ? 'Chat' : 'Native agent'}</option>)}</select></label>}
        </>}
        {flow.step === 'ollama' && <OllamaSetupPanel setup={ollama} heading={heading} />}
        {flow.step === 'accessibility' && (accessibilityCurrent && accessibility.preference === ''
          ? <OnboardingAccessibilityQuestion preference={accessibility} heading={heading} onAnswered={flow.answerAccessibility} />
          : <section className="setup__question"><h2 ref={heading} tabIndex={-1}>Page accessibility</h2>
            <OnboardingStateRow state={stateFor('loading')} line="Reading the current accessibility preference" />
            {accessibility.error && <OnboardingStateRow state={stateFor('unavailable')} line={accessibility.error} live="alert" retry={{ run: accessibility.read }} />}</section>)}
        {flow.step === 'done' && <section className="setup__question"><h2 ref={heading} tabIndex={-1}>Open Gormlin</h2>
          <p>Open Chat whenever you are ready. A preference save still in progress finishes in the background. If one fails, the failure shows at the top of the workspace with a Retry button; nothing is retried on its own.</p></section>}
      </div>
      <footer className="onboarding__footer">
        <button type="button" onClick={onSkip} disabled={onSkip === undefined}>Skip setup</button>
        {flow.step !== 'provider' && <button type="button" onClick={flow.back}>Change provider or model</button>}
        <span role="status">{flow.busy ? 'Connecting provider…' : ''}</span>
        {flow.step !== 'accessibility' || !accessibilityCurrent ? <button type="button" className="onboarding__continue" onClick={continueAction} disabled={disabled}>{label}</button> : null}
      </footer>
    </main>
  </div>;
}
export default OnboardingWizard;
