/**
 * Add account against the accounts that already exist: which found credential
 * another account already reads, whether the person chose the found key or a
 * pasted one, and what a new Codex account signs in to. Pure; renders nothing.
 *
 * The host is the authority (it refuses a duplicate source with the holder's
 * name); this only lets the screen say so before Connect instead of after.
 */
import type { DiscoveredCredentialSource } from '../bridge/credentialDiscoveryWire';
import type { ProviderTopologyPayload } from '../bridge/providerAdminWire';
import type { RouteScreen } from '../onboarding/providerRouteScreen';
import type { ProviderRouteId } from '../providers/providerRoutes';
import { stateFor } from '../state-vocab';

export type KeyChoice = 'found' | 'paste';

const CLAUDE_SIGNIN_KIND = 'anthropic.vendor-oauth-observer.v1';
const CODEX_ROUTES = new Set(['RT-OPENAI-SUBSCRIPTION-APPSERVER', 'openai.subscription.app-server']);

const accountName = (view: ProviderTopologyPayload, accountID: string): string =>
  view.accounts.find((account) => account.account_id === accountID)?.label ?? accountID;

/** The name of the account that already reads this found credential, if any. */
export function sourceInUse(view: ProviderTopologyPayload | null | undefined, source: DiscoveredCredentialSource | undefined): string | undefined {
  if (!view || !source) return undefined;
  const holder = view.credentials.find((credential) => {
    if (source.kind === 'env') return credential.source_class === 'environment' && credential.environment_name === source.env_name;
    if (source.kind === 'claude-signin-file') return credential.source_kind === CLAUDE_SIGNIN_KIND;
    return false;
  });
  return holder ? accountName(view, holder.account_id) : undefined;
}

export const codexAccountCount = (view: ProviderTopologyPayload | null | undefined): number =>
  view ? view.routes.filter((route) => CODEX_ROUTES.has(route.route_type_id)).length : 0;

/** What a new Codex account will sign in to, in one sentence. */
export const codexSignInLine = (existingCodexAccounts: number): string => existingCodexAccounts > 0
  ? 'This account gets its own Codex sign-in. After Connect, open it in Admin > Providers and choose Sign in to sign in to the ChatGPT account it should bill.'
  : 'This account uses the ChatGPT account Codex is signed in to on this computer. Sign in to Codex first if it is not.';

/**
 * The screen the form shows, given the person's key choice and any account
 * already reading the found credential. A found key someone else uses becomes
 * a paste field; a Claude sign-in someone else uses has nothing to connect.
 */
export function effectiveScreen(screen: RouteScreen, routeID: ProviderRouteId, choice: KeyChoice, inUseBy: string | undefined): RouteScreen {
  if (screen.alternativePaste) {
    if (inUseBy) return { ...screen, source: undefined, pasteKey: true, state: stateFor('unavailable'),
      line: `The key in your environment is already ${inUseBy}`, controls: ['verify-key', 'check-again'] };
    if (choice === 'paste') return { ...screen, source: undefined, pasteKey: true, controls: ['verify-key', 'check-again'] };
    return screen;
  }
  if (routeID === 'claude-subscription' && screen.source && inUseBy) {
    return { ...screen, source: undefined, pasteKey: false, state: stateFor('unavailable'),
      line: `This Claude sign-in is already ${inUseBy}`, controls: ['check-again'] };
  }
  return screen;
}
