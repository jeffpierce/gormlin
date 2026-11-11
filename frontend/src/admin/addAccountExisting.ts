/**
 * Add account against the accounts that already exist: which found credential
 * another account already reads, whether the person chose the found key or a
 * pasted one, and what a new Codex account signs in to. Pure; renders nothing.
 *
 * The host is the authority (it refuses a duplicate source with the holder's
 * name); this only lets the screen say so before Connect instead of after.
 */
import type { DiscoveredCredentialSource } from '../bridge/generated/providers.gen';
import type { ProviderTopology } from '../bridge/generated/providers.gen';
import type { RouteScreen } from '../onboarding/providerRouteScreen';
import type { ProviderRouteId } from '../providers/providerRoutes';
import { stateFor } from '../state-vocab';

export type KeyChoice = 'found' | 'paste';

const CLAUDE_SIGNIN_KIND = 'anthropic.vendor-oauth-observer.v1';
const CODEX_ROUTES = new Set(['RT-OPENAI-SUBSCRIPTION-APPSERVER', 'openai.subscription.app-server']);

const accountName = (view: ProviderTopology, accountID: string): string =>
  view.accounts.find((account) => account.account_id === accountID)?.label ?? accountID;

/** The name of the account that already reads this found credential, if any. */
export function sourceInUse(view: ProviderTopology | null | undefined, source: DiscoveredCredentialSource | undefined): string | undefined {
  if (!view || !source) return undefined;
  const holder = view.credentials.find((credential) => {
    if (source.kind === 'env') return credential.source_class === 'environment' && credential.environment_name === source.env_name;
    if (source.kind === 'claude-signin-file') return credential.source_kind === CLAUDE_SIGNIN_KIND;
    return false;
  });
  return holder ? accountName(view, holder.account_id) : undefined;
}

const OLLAMA_LOCAL_ROUTES = new Set(['RT-OLLAMA-LOCAL-PROXY', 'ollama.local.proxy']);
const OLLAMA_RELAY_ROUTES = new Set(['RT-OLLAMA-SUBSCRIPTION-LOCAL-RELAY', 'ollama.subscription.local-relay']);

/**
 * One Ollama on this computer is one account (Jeff, 2026-11-10): its local models and, when it
 * is signed in to an Ollama account, Ollama's cloud models through the same daemon. This is the
 * found sign-in of the very daemon the local row names, or nothing.
 */
export function ollamaCloudSource(sources: readonly DiscoveredCredentialSource[] | null, local: DiscoveredCredentialSource | undefined): DiscoveredCredentialSource | undefined {
  if (!sources || local?.kind !== 'ollama-local' || !local.endpoint) return undefined;
  return sources.find((row) => row.provider === 'ollama' && row.kind === 'ollama-signed-in' && row.state === 'found' && row.endpoint === local.endpoint);
}

/** An existing account that holds half of this computer's Ollama: which half it has. */
export interface OllamaHalfAccount { readonly account_id: string; readonly label: string; readonly has: 'local' | 'cloud' }

/**
 * The one existing account that holds this computer's Ollama with only its local route or only
 * its cloud route, if there is exactly one. An account made before Ollama was one account is in
 * this state, and so is one made while Ollama was not signed in.
 */
export function ollamaHalfAccount(view: ProviderTopology | null | undefined): OllamaHalfAccount | undefined {
  if (!view) return undefined;
  const halves: OllamaHalfAccount[] = [];
  for (const account of view.accounts) {
    const routes = view.routes.filter((route) => route.account_id === account.account_id);
    if (routes.length !== 1) continue;
    if (OLLAMA_LOCAL_ROUTES.has(routes[0].route_type_id)) halves.push({ account_id: account.account_id, label: account.label, has: 'local' });
    else if (OLLAMA_RELAY_ROUTES.has(routes[0].route_type_id)) halves.push({ account_id: account.account_id, label: account.label, has: 'cloud' });
  }
  return halves.length === 1 ? halves[0] : undefined;
}

/** What the Ollama row says about local and cloud models, under its state line. */
export function ollamaCloudLine(cloud: DiscoveredCredentialSource | undefined, joins: OllamaHalfAccount | undefined): string {
  if (joins?.has === 'cloud') return `Connect adds this Ollama's local models to ${joins.label}, which already has its cloud models. Local models are free.`;
  if (cloud && joins) return `Ollama is signed in. Connect adds its cloud models to ${joins.label}; they use your Ollama plan.`;
  if (cloud) return 'Ollama is signed in: its cloud models are included and use your Ollama plan. Local models are free.';
  return 'Ollama is not signed in: local models only. To add cloud models later, sign in with Ollama and choose Ollama here again.';
}

export const codexAccountCount = (view: ProviderTopology | null | undefined): number =>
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
