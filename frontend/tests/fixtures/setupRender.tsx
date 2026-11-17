/*
 * Render entry for the setup-conversation component tests. The repo's test runner
 * is node --test over a vite lib build (see the other tests here), and there is no
 * DOM in it, so a component is exercised through react-dom/server and asserted on
 * the markup it actually produces. Bundling the renderer in the same chunk as the
 * component is what makes that possible without a browser.
 */
import { renderToStaticMarkup } from 'react-dom/server';
import { ClaudeCodeConsentPanel, type ClaudeCodeConsentPanelProps } from '../../src/onboarding/ClaudeCodeConsentPanel';
import { OnboardingModelQuestion } from '../../src/onboarding/OnboardingModelQuestion';
import { OnboardingStateRow } from '../../src/onboarding/OnboardingStateRow';
import { modelChoices, preferredChoice, type RouteModels } from '../../src/onboarding/useRouteModels';
import type { PrimaryAgentFields } from '../../src/onboarding/usePrimaryAgentFields';
import type { PersonNameField } from '../../src/onboarding/usePersonName';
import { routeScreen } from '../../src/onboarding/providerRouteScreen';
import { PROVIDER_ROUTES, PROVIDER_ROUTE_CHOICES, providerRoute, type ProviderRouteId } from '../../src/providers/providerRoutes';
import type { DiscoveredCredentialSource } from '../../src/bridge/generated/providers.gen';
import type { ProviderModel, SourceModelStartWindow } from '../../src/bridge/generated/providers.gen';

export { modelChoices, preferredChoice, routeScreen, providerRoute, PROVIDER_ROUTES, PROVIDER_ROUTE_CHOICES };
export { ClaudeCodeInstallCommandLine, ClaudeCodeInstallCommandLine as INSTALL_COMMAND_LINE } from '../../src/bridge/generated/providers.gen';
export { credentialDiscoveryRequests } from '../../src/bridge/credentialDiscoveryClient';
export { sourceModelsRequests } from '../../src/bridge/sourceModelsClient';
export { sourceModelsCauseText } from '../../src/admin/providerAddAccount';

export const renderConsentPanel = (props: ClaudeCodeConsentPanelProps): string =>
  renderToStaticMarkup(<ClaudeCodeConsentPanel {...props} />);

/** The primary agent's name and level before the host's values were read: the two fields are not shown. */
const UNREAD_PRIMARY: PrimaryAgentFields = { loaded: false, name: '', level: '', saving: false, error: '',
  setName: () => undefined, setLevel: () => undefined, read: () => undefined, save: async () => true };
/** What to call the person, before the host's value was read: the field is not shown. */
const UNREAD_PERSON: PersonNameField = { loaded: false, value: '', problem: '', aboutDatabase: '', saving: false, error: '',
  setValue: () => undefined, read: () => undefined, save: async () => true };

/** Question 2 with a listing (and its start-window answer, when given) that came from a mocked host. */
export function renderModelQuestion(routeId: ProviderRouteId, models: readonly ProviderModel[], modelId: string,
  windows?: readonly SourceModelStartWindow[]): string {
  const choices = modelChoices(models, windows);
  const listing: RouteModels = { choices, listing: false, observed: true, failure: null, refresh: () => undefined, stale: false,
    preferred: preferredChoice(choices) };
  const noop = () => undefined;
  return renderToStaticMarkup(<OnboardingModelQuestion route={providerRoute(routeId)} models={listing}
    modelId={modelId} busy={false} onModel={noop} primary={UNREAD_PRIMARY} person={UNREAD_PERSON} heading={{ current: null }} />);
}

/** A failed listing: one state row carrying the host's own cause word. */
export function renderModelFailure(routeId: ProviderRouteId, failure: string): string {
  const listing: RouteModels = { choices: [], listing: false, observed: false, failure };
  const noop = () => undefined;
  return renderToStaticMarkup(<OnboardingModelQuestion route={providerRoute(routeId)} models={listing}
    modelId="" busy={false} onModel={noop} primary={UNREAD_PRIMARY} person={UNREAD_PERSON} heading={{ current: null }} />);
}

/** Question 1's row for one route, rendered from real discovery rows. */
export function renderRouteRow(routeId: ProviderRouteId, sources: readonly DiscoveredCredentialSource[]): string {
  const screen = routeScreen(providerRoute(routeId), sources);
  return renderToStaticMarkup(<OnboardingStateRow state={screen.state} line={screen.line} cause={screen.cause} />);
}
