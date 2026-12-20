/**
 * The single definition of the routes a person can choose, shared by Onboarding
 * (question 1, "Who is your provider?") and Admin (add account). One list means
 * the two surfaces cannot drift: the same routes, the same order, the same
 * copy for the same observed state.
 *
 * The project lead's ruling of 2026-09-22 12:43, verbatim:
 *
 *   "it _looks_ really nice and I like how it's presented, but I think we're
 *   still overwhelming users with information when we should be asking questions
 *   and offering responses, like 'Who is your provider?' With a drop down of
 *   'Claude subscription, Claude API, OpenAI-Codex, OpenAI API', etc. Then the
 *   dropdown of model choices after that for which one you want to start with."
 *
 * So a route is what a person picks, not a credential kind, not a source row,
 * and not a lane to tick. The discovery rows a route consumes, the enrollment it
 * drives, and the copy for each state it can be observed in all hang off the
 * route - nothing downstream re-derives them.
 *
 * Data only: this module renders nothing, reads nothing, and holds no state. The
 * copy here is the label for a row whose glyph+word comes from StatusIndicator /
 * stateFor, never a narration and never a sentence about what a control will not
 * do.
 */
import type { APIKeyProvider } from '../bridge/generated/providers.gen';
import type { CredentialSourceKind, CredentialSourceProvider, DiscoveredCredentialSource } from '../bridge/generated/providers.gen';
import type { ProviderKeyGuidanceId } from './providerKeyGuidance';

export type ProviderRouteId =
  | 'claude-subscription'
  | 'claude-api'
  | 'openai-codex'
  | 'openai-chatgpt'
  | 'openai-api'
  | 'gemini-api'
  | 'ollama-cloud'
  | 'ollama-signed-in'
  | 'ollama-local';

/**
 * How a chosen route is enrolled once its source is observed.
 *  - 'discovered-source': the host resolves the credential itself, so the
 *    discovery row goes straight through routeForSource / buildEnrollDraft.
 *  - 'pasted-key': the machine has nothing to find, so a key field appears and
 *    gormlin.onboarding.api-key.v1 verifies it. An env row for the same provider
 *    is still preferred when the host found one - a found key is not typed again.
 */
export type ProviderRouteEnrollment = 'discovered-source' | 'pasted-key';

/** A link a person may need when the machine is missing something the app cannot install for them. */
export interface ProviderRouteLink {
  readonly label: string;
  readonly url: string;
}

export interface ProviderRoute {
  readonly id: ProviderRouteId;
  /** Exactly the words in the project lead's dropdown. */
  readonly label: string;
  readonly discoveryProvider: CredentialSourceProvider;
  /**
   * The discovery kinds this route consumes, in the order they are preferred.
   * The first row in this order whose state is 'found' is the route's source.
   */
  readonly kinds: readonly CredentialSourceKind[];
  /**
   * When this route consumes 'env' rows, the well-known NAMES that belong to it,
   * in preference order. It exists so route selection stays exact: the host
   * reports two anthropic variables, and only one of them is the API route's.
   * These names live in this table (as they already do in providerAddAccount) and
   * never on a screen - no surface displays, accepts or asks for one.
   */
  readonly envNames?: readonly string[];
  readonly enrollment: ProviderRouteEnrollment;
  /**
   * The small cost-hint chip beside the provider question, in one of three words: 'no per-token cost'
   * (models on the person's own hardware), 'billed to your plan' (a subscription), 'billed per token'
   * (an API key; Ollama Cloud too, which draws per-token prices down from a monthly dollar credit).
   */
  readonly cost: { readonly kind: 'local' | 'subscription' | 'metered'; readonly text: string };
  /**
   * Mandatory wherever a paste field appears: where to get the key, a link to
   * that page, and what a real key looks like. Present exactly on the routes
   * that can show a paste field.
   */
  readonly keyGuidance?: ProviderKeyGuidanceId;
  /** The gormlin.onboarding.api-key.v1 provider a pasted key verifies against. */
  readonly apiKeyProvider?: APIKeyProvider;
  /** Row label when the route's source was observed. */
  readonly found: string;
  /** Row label when a completed search resolved nothing. */
  readonly missing: string;
  /** Offered beside a 'missing' row when the app cannot resolve it on the person's behalf. */
  readonly link?: ProviderRouteLink;
}

/**
 * The project lead's order, unchanged. 'Claude subscription' is first because it is the main
 * route: per his 12:49 ruling it is the Claude Code sign-in file, read at use and
 * never held, with the CLI keeping it fresh.
 */
export const PROVIDER_ROUTES: readonly ProviderRoute[] = [
  {
    cost: { kind: 'subscription', text: 'billed to your plan' },
    id: 'claude-subscription', label: 'Claude subscription', discoveryProvider: 'anthropic',
    kinds: ['claude-signin-file'], enrollment: 'discovered-source',
    found: 'Claude sign-in found',
    missing: 'Claude sign-in not found',
  },
  {
    cost: { kind: 'metered', text: 'billed per token' },
    id: 'claude-api', label: 'Claude API', discoveryProvider: 'anthropic',
    kinds: ['env'], envNames: ['ANTHROPIC_API_KEY'], enrollment: 'pasted-key', keyGuidance: 'anthropic', apiKeyProvider: 'anthropic',
    found: 'Key found in your environment',
    missing: 'No Claude key found on this machine',
  },
  {
    cost: { kind: 'subscription', text: 'billed to your plan' },
    id: 'openai-chatgpt', label: 'Sign in with ChatGPT', discoveryProvider: 'openai',
    kinds: [], enrollment: 'discovered-source',
    found: 'ChatGPT account ready',
    missing: 'Continue with ChatGPT to connect',
  },
  {
    cost: { kind: 'subscription', text: 'billed to your plan' },
    id: 'openai-codex', label: 'OpenAI Codex', discoveryProvider: 'codex',
    kinds: ['codex-executable'], enrollment: 'discovered-source',
    found: 'Codex found',
    missing: 'Codex not found',
    link: { label: 'Get Codex', url: 'https://github.com/openai/codex' },
  },
  {
    cost: { kind: 'metered', text: 'billed per token' },
    id: 'openai-api', label: 'OpenAI API', discoveryProvider: 'openai',
    kinds: ['env'], envNames: ['OPENAI_API_KEY'], enrollment: 'pasted-key', keyGuidance: 'openai', apiKeyProvider: 'openai',
    found: 'Key found in your environment',
    missing: 'No OpenAI key found on this machine',
  },
  {
    cost: { kind: 'metered', text: 'billed per token' },
    id: 'gemini-api', label: 'Gemini API', discoveryProvider: 'gemini',
    kinds: ['env'], envNames: ['GEMINI_API_KEY', 'GOOGLE_API_KEY'], enrollment: 'pasted-key', keyGuidance: 'gemini', apiKeyProvider: 'gemini',
    found: 'Key found in your environment',
    missing: 'No Gemini key found on this machine',
  },
  {
    cost: { kind: 'metered', text: 'billed per token' },
    id: 'ollama-cloud', label: 'Ollama Cloud', discoveryProvider: 'ollama',
    kinds: ['env'], envNames: ['OLLAMA_API_KEY'], enrollment: 'pasted-key', keyGuidance: 'ollama', apiKeyProvider: 'ollama',
    found: 'Key found in your environment',
    missing: 'No Ollama Cloud key found on this machine',
  },
  {
    cost: { kind: 'metered', text: 'billed per token' },
    id: 'ollama-signed-in', label: 'Ollama Cloud (signed in)', discoveryProvider: 'ollama',
    kinds: ['ollama-signed-in'], enrollment: 'discovered-source',
    found: 'Signed in with Ollama',
    missing: 'Ollama sign-in not found',
  },
  {
    cost: { kind: 'local', text: 'no per-token cost' },
    id: 'ollama-local', label: 'Ollama', discoveryProvider: 'ollama',
    kinds: ['ollama-local'], enrollment: 'discovered-source',
    found: 'Ollama is running',
    missing: "Ollama isn't running",
    link: { label: 'Get Ollama', url: 'https://ollama.com/download' },
  },
];

/**
 * The routes a person chooses between when adding an account. The Ollama on this computer is one
 * choice (project lead, 2026-11-10): it used to be two, "Ollama (local)" and "Ollama Cloud (signed in)",
 * which registered the same service twice. The signed-in route stays in PROVIDER_ROUTES because
 * accounts made before this still carry it; choosing Ollama enrolls it with the local route when
 * the daemon is signed in (useAddAccount).
 */
export const PROVIDER_ROUTE_CHOICES: readonly ProviderRoute[] = PROVIDER_ROUTES.filter((route) => route.id !== 'ollama-signed-in');

export const DEFAULT_PROVIDER_ROUTE: ProviderRouteId = 'claude-subscription';

export function providerRoute(id: ProviderRouteId): ProviderRoute {
  const route = PROVIDER_ROUTES.find((candidate) => candidate.id === id);
  // The id vocabulary is closed and this module owns it, so a miss is a defect here, not bad input.
  if (!route) throw new Error('Unknown provider route: ' + id);
  return route;
}

export const isProviderRouteId = (value: unknown): value is ProviderRouteId =>
  PROVIDER_ROUTES.some((route) => route.id === value);

/**
 * The row a route is enrolled from: the first of its kinds, in the route's own
 * preference order, that this read observed as 'found'. A row in any other state
 * is not a source - nothing is enrolled from a search that resolved nothing or
 * could not run.
 */
export function routeSource(
  route: ProviderRoute, sources: readonly DiscoveredCredentialSource[],
): DiscoveredCredentialSource | undefined {
  for (const row of routeRows(route, sources)) {
    if (row.state === 'found') return row;
  }
  return undefined;
}

/**
 * The rows that belong to this route, in its own preference order: its kinds, and
 * for an 'env' kind only the names this route owns, so an anthropic subscription
 * variable is never mistaken for the API route's key.
 */
function routeRows(
  route: ProviderRoute, sources: readonly DiscoveredCredentialSource[],
): readonly DiscoveredCredentialSource[] {
  const rows: DiscoveredCredentialSource[] = [];
  for (const kind of route.kinds) {
    const matching = sources.filter((source) => source.provider === route.discoveryProvider && source.kind === kind
      && (kind !== 'env' || route.envNames === undefined || route.envNames.includes(source.env_name ?? '')));
    if (kind === 'env' && route.envNames !== undefined) {
      for (const name of route.envNames) {
        const row = matching.find((source) => source.env_name === name);
        if (row) rows.push(row);
      }
      continue;
    }
    rows.push(...matching);
  }
  return rows;
}

/**
 * The row a route reports when it has no source: the first of its kinds that was
 * reported at all, so a 'not-checked' search is shown as unobserved with its own
 * cause rather than collapsed into "not found".
 */
export function routeObservation(
  route: ProviderRoute, sources: readonly DiscoveredCredentialSource[],
): DiscoveredCredentialSource | undefined {
  return routeRows(route, sources)[0];
}

/**
 * One prerequisite program of the Claude subscription lane. These are machine
 * facts, never credentials, and only that lane reads them.
 */
export const prerequisiteRow = (
  sources: readonly DiscoveredCredentialSource[], kind: CredentialSourceKind,
): DiscoveredCredentialSource | undefined =>
  sources.find((source) => source.provider === 'anthropic' && source.kind === kind);
