/**
 * Step 2, "Which model do you want to start with?": the primary agent's starting model.
 *
 * The provider listed these; nobody types a model id. The first entry is selected
 * so the person can simply continue, and a listing the host could not make is one
 * state row with its own cause word - never an invented list and never a sentence
 * about what the control will not do.
 */
import type { RefObject } from 'react';
import { OnboardingStateRow } from './OnboardingStateRow';
import type { RouteModels } from './useRouteModels';
import type { ProviderRoute } from '../providers/providerRoutes';
import { stateFor } from '../state-vocab';
import { modelInventoryReuseText } from '../bridge/modelInventoryText';
import { causeWords } from './onboardingCauseWords';

export interface OnboardingModelQuestionProps {
  readonly route: Pick<ProviderRoute, 'label'>;
  readonly models: RouteModels;
  readonly modelId: string;
  readonly busy: boolean;
  readonly onModel: (id: string) => void;
  readonly heading: RefObject<HTMLHeadingElement>;
}

const LEDE = 'Your primary agent starts on this model. Change it any time.';

export function OnboardingModelQuestion({ route, models, modelId, busy, onModel, heading }: OnboardingModelQuestionProps) {
  const empty = models.observed && models.choices.length === 0;
  const reuseNote = models.inventory ? modelInventoryReuseText(models.inventory) : undefined;
  return <section className="setup__question">
    <h2 ref={heading} tabIndex={-1}>Which model do you want to start with?</h2>
    <p className="onboarding__lede">{LEDE}</p>
    {models.listing && <OnboardingStateRow state={stateFor('loading')} line={`Listing ${route.label} models`} />}
    {reuseNote && <p role="status">{reuseNote}</p>}
    {models.stale && <p role="status">Provider settings changed since these models were read. Refresh models to update the list.</p>}
    <button type="button" disabled={models.listing} onClick={models.refresh}>Refresh models</button>
    {!models.listing && models.failure !== null && <OnboardingStateRow state={stateFor('unavailable')}
      line={models.failure === 'account_removed'
        ? `Selected model ${modelId || '(unknown)'} unavailable: its provider was removed. Choose another provider and model.`
        : `No ${route.label} model list`} cause={models.failure === 'account_removed' ? undefined : causeWords(models.failure)} live="alert" />}
    {!models.listing && empty && <OnboardingStateRow state={stateFor('empty')} line={models.inventory?.models.length ? 'No chat models available on this connection' : `${route.label} listed no models`} />}
    {!models.listing && models.choices.length > 0 && <div className="onboarding__agentGrid">
      <div className="setup__field onboarding__modelField">
        <label htmlFor="setup-model">Model</label>
        <select id="setup-model" value={modelId} disabled={busy} onChange={(event) => onModel(event.target.value)}>
          {models.choices.map((choice) => <option key={choice.id} value={choice.id}>
            {choice.label}
          </option>)}
        </select>
      </div>
    </div>}
  </section>;
}

export default OnboardingModelQuestion;
