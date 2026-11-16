/*
 * Render entry for the person-name tests: the real setup question and the real Admin › General field, rendered to
 * markup through react-dom/server (the test runner has no DOM), with the rule they share.
 */
import { renderToStaticMarkup } from 'react-dom/server';
import { OnboardingModelQuestion } from '../../src/onboarding/OnboardingModelQuestion';
import { PersonNameFields } from '../../src/admin/PersonNameFields';
import { personNameProblem, normalizePersonName, PERSON_NAME_MAX_CHARS } from '../../src/onboarding/personName';
import type { PersonNameField } from '../../src/onboarding/usePersonName';
import type { PrimaryAgentFields } from '../../src/onboarding/usePrimaryAgentFields';
import type { RouteModels } from '../../src/onboarding/useRouteModels';

export { personNameProblem, normalizePersonName, PERSON_NAME_MAX_CHARS };

const noop = () => undefined;
const MODELS: RouteModels = { choices: [{ id: 'fixture-model', label: 'Fixture model' }], listing: false, observed: true, failure: null,
  refresh: noop, stale: false, preferred: 'fixture-model' };

/** The primary-agent step with the agent named `agentName`, the person's field holding `value`, and the database
 * setup routed the about role to ('' when none). */
export function renderSetupStep(agentName: string, value: string, aboutDatabase = 'about'): string {
  const primary: PrimaryAgentFields = { loaded: true, name: agentName, level: 'medium', saving: false, error: '',
    setName: noop, setLevel: noop, read: noop, save: async () => true };
  const person: PersonNameField = { loaded: true, value, problem: personNameProblem(value), aboutDatabase, saving: false, error: '',
    setValue: noop, read: noop, save: async () => true };
  return renderToStaticMarkup(<OnboardingModelQuestion route={{ label: 'Fixture host' }} models={MODELS} modelId="fixture-model"
    busy={false} onModel={noop} primary={primary} person={person} heading={{ current: null }} />);
}

/** Admin › General's field with a saved value and the person's draft. */
export const renderAdminField = (draft: string, saved: string): string =>
  renderToStaticMarkup(<PersonNameFields draft={draft} saved={saved} disabled={false} onChange={noop} />);
