/*
 * Render entry for the Admin add-account tests.
 *
 * The runner is `node --test` over a vite lib build with no DOM (the convention
 * every other test here follows), so the form is exercised through
 * react-dom/server and asserted on the markup it actually produces.
 *
 * What is REAL in these tests and what is mocked:
 *  - real: the route list (providerRoutes), the route -> row/control decision
 *    (routeScreen), the route -> api-key-provider resolution (routeKeyProvider),
 *    the key guidance table, the credential-discovery reply parser, and the form
 *    component itself. A wire shape the page cannot read, or a mapping that sends
 *    the wrong control or the wrong payer, fails here.
 *  - mocked: the host and React state. useAddAccount owns effects and a live host,
 *    which this runner has no DOM for, so the controller it returns is built here
 *    from the same pure pieces the hook feeds the form. The hook's own wiring of
 *    those pieces is what a live click-through witnesses.
 */
import { renderToStaticMarkup } from 'react-dom/server';
import { ProviderAddAccountForm } from '../../src/admin/ProviderAddAccountForm';
import type { AddAccountController } from '../../src/admin/useAddAccount';
import { providerChoiceForRoute, routeKeyProvider } from '../../src/admin/addAccountRoute';
import { routeScreen } from '../../src/onboarding/providerRouteScreen';
import type { SetupPanel, SetupProgress } from '../../src/onboarding/useClaudeCodeSetup';
import { modelChoices, type RouteModels } from '../../src/onboarding/useRouteModels';
import { ClaudeCodeInstallCommandLine } from '../../src/bridge/generated/providers.gen';
import type { APIKeyProvider } from '../../src/bridge/generated/providers.gen';
import type { DiscoveredCredentialSource } from '../../src/bridge/generated/providers.gen';
import type { ProviderModel } from '../../src/bridge/generated/providers.gen';
import { PROVIDER_ROUTES, PROVIDER_ROUTE_CHOICES, providerRoute, type ProviderRouteId } from '../../src/providers/providerRoutes';

export { ClaudeCodeInstallCommandLine, ClaudeCodeInstallCommandLine as INSTALL_COMMAND_LINE, PROVIDER_ROUTES, PROVIDER_ROUTE_CHOICES, providerChoiceForRoute, providerRoute, routeKeyProvider, routeScreen };
export { credentialDiscoveryRequests } from '../../src/bridge/credentialDiscoveryClient';

const noop = () => undefined;
const never = async () => undefined as never;

/** Only what the form reads off the api-key controller; the rest of that surface is unreachable from this markup. */
const keyController = (value: string, status: string) => ({
  value: () => value, status: () => status, setValue: noop,
} as unknown as AddAccountController['apiKeys']);

export interface FormCase {
  readonly routeId: ProviderRouteId;
  readonly sources: readonly DiscoveredCredentialSource[];
  /** The provider's own model list, as question 2 would have listed it. */
  readonly models?: readonly ProviderModel[];
  readonly ticked?: readonly string[];
  readonly modelsFailure?: string;
  readonly panel?: SetupPanel;
  readonly commandLine?: string;
  readonly progress?: SetupProgress;
  readonly keyStatus?: 'unknown' | 'connecting' | 'connected' | 'uncertain' | 'failed';
  readonly keyValue?: string;
  readonly connecting?: boolean;
  readonly filePickError?: string;
}

/**
 * The controller the hook would hand the form for this observed machine. Every
 * field a real decision governs is derived, not asserted into place: the row and
 * the controls come from routeScreen, the paste provider from routeKeyProvider,
 * and Connect from the same rule the hook uses.
 */
export function controllerFor(probe: FormCase): AddAccountController {
  const route = providerRoute(probe.routeId);
  const screen = routeScreen(route, probe.sources);
  const keyProvider: APIKeyProvider | undefined = routeKeyProvider(route, screen);
  const keyStatus = probe.keyStatus ?? 'unknown';

  const models: RouteModels = { choices: modelChoices(probe.models ?? []), listing: false,
    observed: probe.modelsFailure === undefined, failure: probe.modelsFailure ?? null };
  const ticked = new Set(probe.ticked ?? []);
  const usable = models.choices.filter((choice) => ticked.has(choice.id) && choice.unavailable === undefined);
  const panel = probe.panel ?? 'none';
  return {
    route, setRoute: noop, screen, discoveryReading: false,
    setup: { panel, commandLine: probe.commandLine ?? (panel === 'install' ? ClaudeCodeInstallCommandLine : ''),
      busy: false, progress: probe.progress ?? null,
      openInstall: noop, launchSignIn: never, close: noop, run: async () => false },
    codexInstall: { panelOpen: false, open: noop },
    runSetupCommand: never, recheck: never,
    apiKeyProvider: keyProvider, keyGuidance: route.keyGuidance,
    apiKeys: keyController(probe.keyValue ?? '', keyStatus),
    models, ticked, toggleModel: noop,
    canConnect: !probe.connecting && panel === 'none'
      && (Boolean(screen.source) || keyProvider!==undefined && Boolean(probe.keyValue)),
    connecting: Boolean(probe.connecting), connectError: null, connectErrorState: undefined, connect: never,
    additional: [], retryAdditional: noop,
    filePickPending: false, filePickError: probe.filePickError ?? null, pickFile: noop,
  } as unknown as AddAccountController;
}

export const renderAddAccountForm = (probe: FormCase): string =>
  renderToStaticMarkup(<ProviderAddAccountForm account={controllerFor(probe)} onDone={noop} />);

/** The controls the form would actually render as buttons, read back off the markup. */
export function buttonsIn(markup: string): readonly string[] {
  return [...markup.matchAll(/<button[^>]*>([^<]*)<\/button>/g)].map((match) => match[1]);
}
