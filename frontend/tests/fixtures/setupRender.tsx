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
import { modelChoices, type RouteModels } from '../../src/onboarding/useRouteModels';
import { routeScreen } from '../../src/onboarding/providerRouteScreen';
import { PROVIDER_ROUTES, providerRoute, type ProviderRouteId } from '../../src/providers/providerRoutes';
import type { DiscoveredCredentialSource } from '../../src/bridge/generated/providers.gen';
import type { ProviderModel } from '../../src/bridge/generated/providers.gen';

export { modelChoices, routeScreen, providerRoute, PROVIDER_ROUTES };
export { ClaudeCodeInstallCommandLine, ClaudeCodeInstallCommandLine as INSTALL_COMMAND_LINE } from '../../src/bridge/generated/providers.gen';
export { credentialDiscoveryRequests } from '../../src/bridge/credentialDiscoveryClient';
export { sourceModelsRequests } from '../../src/bridge/sourceModelsClient';
export { sourceModelsCauseText } from '../../src/admin/providerAddAccount';

export const renderConsentPanel = (props: ClaudeCodeConsentPanelProps): string =>
  renderToStaticMarkup(<ClaudeCodeConsentPanel {...props} />);

/** Question 2 with a listing that came from a mocked host, and nothing else supplied. */
export function renderModelQuestion(routeId: ProviderRouteId, models: readonly ProviderModel[], modelId: string): string {
  const listing: RouteModels = { choices: modelChoices(models), listing: false, observed: true, failure: null };
  const noop = () => undefined;
  return renderToStaticMarkup(<OnboardingModelQuestion route={providerRoute(routeId)} models={listing}
    modelId={modelId} busy={false} onModel={noop} heading={{ current: null }} />);
}

/** A failed listing: one state row carrying the host's own cause word. */
export function renderModelFailure(routeId: ProviderRouteId, failure: string): string {
  const listing: RouteModels = { choices: [], listing: false, observed: false, failure };
  const noop = () => undefined;
  return renderToStaticMarkup(<OnboardingModelQuestion route={providerRoute(routeId)} models={listing}
    modelId="" busy={false} onModel={noop} heading={{ current: null }} />);
}

/** Question 1's row for one route, rendered from real discovery rows. */
export function renderRouteRow(routeId: ProviderRouteId, sources: readonly DiscoveredCredentialSource[]): string {
  const screen = routeScreen(providerRoute(routeId), sources);
  return renderToStaticMarkup(<OnboardingStateRow state={screen.state} line={screen.line} cause={screen.cause} />);
}
