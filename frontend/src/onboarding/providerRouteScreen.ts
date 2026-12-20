/**
 * Question 1's whole decision, as one pure function: given the chosen route and
 * the rows credential discovery reported, what is the single state row, and what
 * is the next control?
 *
 * It is pure on purpose. An earlier build was rejected over this screen, so the
 * rule that decides it is testable without a host, a browser or a render, and the
 * same answer drives Onboarding and (through providerRoutes) Admin.
 *
 * Three rules it never breaks:
 *  - A state is only ever what the host observed. 'found' comes from a row;
 *    'absent' is a completed search that resolved nothing; 'not-checked' is a
 *    search that could not run and keeps its own cause word. Nothing is assumed
 *    absent, and nothing here narrates.
 *  - No state line names an environment variable, a file path or an endpoint; the
 *    detection pill beside the route names the address the host reached. Nothing asks
 *    the person a fact about their own machine. Labels come from providerRoutes.
 *  - No line says what a control will not do.
 */
import { sourceCauseText, sourceIndicatorState } from '../admin/providerAddAccount';
import type { DiscoveredCredentialSource } from '../bridge/generated/providers.gen';
import { prerequisiteRow, routeObservation, routeSource, type ProviderRoute, type ProviderRouteLink } from '../providers/providerRoutes';
import { stateFor, type PresentationState } from '../state-vocab';

/**
 * The controls question 1 can offer. Each is one button; the screen never offers
 * a control for a step the host has not shown the means for.
 */
export type RouteControl =
  | 'continue'
  | 'sign-in'
  | 'install'
  | 'check-again'
  | 'verify-key'
  | 'choose-file';

export interface RouteScreen {
  /** Glyph+word for the row, from the shared vocabulary. */
  readonly state: PresentationState;
  /** The row's short label. Never a paragraph, never a narration. */
  readonly line: string;
  /** The classified cause word, present only when the host could not observe or reach something. */
  readonly cause?: string;
  readonly controls: readonly RouteControl[];
  readonly link?: ProviderRouteLink;
  /** True where a key field belongs; key guidance is mandatory wherever it is. */
  readonly pasteKey: boolean;
  /** The row this route would enroll and list models from, present only when observed. */
  readonly source?: DiscoveredCredentialSource;
  /**
   * True where the host found a key in the environment AND a different key may
   * be pasted instead: a company key while a personal one sits in the shell
   * profile is a second, separately paid account, not the same one.
   */
  readonly alternativePaste?: boolean;
}

/** Node.js is the runtime npm ships with; the app cannot install it, so it links to the one place it comes from. */
export const NODE_LINK: ProviderRouteLink = { label: 'Get Node.js', url: 'https://nodejs.org' };

const row = (state: PresentationState, line: string, controls: readonly RouteControl[],
  extra: Partial<RouteScreen> = {}): RouteScreen => ({ state, line, controls, pasteKey: false, ...extra });

const observedCause = (source: DiscoveredCredentialSource | undefined): { cause?: string } => {
  const cause = source ? sourceCauseText(source) : undefined;
  return cause === undefined ? {} : { cause };
};

/**
 * The Claude subscription chain, in the project lead's 12:49 order: signed in → sign in →
 * install → get Node. Each step is offered only when the host observed the means
 * for it, so a machine with no npm is never offered an install it cannot run.
 *
 * The setup-token paste field is deliberately absent. The project lead vetoed it ("I vetoed
 * using `claude setup-token` ... unless we also include the proper way to refresh
 * the key"), so the route is the CLI's own sign-in file and nothing else.
 */
function claudeSubscriptionScreen(route: ProviderRoute, sources: readonly DiscoveredCredentialSource[]): RouteScreen {
  const signIn = routeSource(route, sources);
  // Discovery found a readable sign-in record; Gormlin reads it at each use.
  if (signIn) return row(stateFor('healthy'), route.found, ['continue'], { source: signIn });
  const observation = routeObservation(route, sources);
  const missing = route.missing;
  const cli = prerequisiteRow(sources, 'claude-executable');
  const npm = prerequisiteRow(sources, 'npm-executable');
  // A sign-in file the host could not observe is not a sign-in file it found absent.
  if (observation && observation.state !== 'absent') {
    return row(sourceIndicatorState(observation.state), 'Claude sign-in', ['check-again'], observedCause(observation));
  }
  if (cli?.state === 'found') return row(stateFor('empty'), missing, ['sign-in', 'check-again']);
  if (cli && cli.state !== 'absent') {
    return row(sourceIndicatorState(cli.state), missing, ['check-again'], observedCause(cli));
  }
  if (npm?.state === 'found') return row(stateFor('empty'), missing, ['install', 'check-again']);
  if (npm && npm.state !== 'absent') {
    return row(sourceIndicatorState(npm.state), missing, ['check-again'], observedCause(npm));
  }
  // npm absent: npm ships with Node.js, so that is the one thing to go and get.
  return row(stateFor('empty'), "Node.js isn't installed", ['check-again'], { link: NODE_LINK });
}

/** Codex is an executable the host searches for; when it found none, the person can point at one through the OS picker. */
function codexScreen(route: ProviderRoute, sources: readonly DiscoveredCredentialSource[]): RouteScreen {
  const found = routeSource(route, sources);
  if (found) return row(stateFor('healthy'), route.found, ['continue'], { source: found });
  const observation = routeObservation(route, sources);
  return row(observation ? sourceIndicatorState(observation.state) : stateFor('empty'), route.missing,
    observation?.state === 'absent' ? ['install', 'choose-file', 'check-again'] : ['choose-file', 'check-again'], { ...observedCause(observation), ...(route.link ? { link: route.link } : {}) });
}

/** A key route: the host looks for a key it can already resolve, and only asks for one when it found none. */
function keyScreen(route: ProviderRoute, sources: readonly DiscoveredCredentialSource[]): RouteScreen {
  const found = routeSource(route, sources);
  if (found) return row(stateFor('healthy'), route.found, ['continue'], { source: found, alternativePaste: true });
  const observation = routeObservation(route, sources);
  return row(observation ? sourceIndicatorState(observation.state) : stateFor('empty'), route.missing,
    ['verify-key', 'check-again'], { pasteKey: true, ...observedCause(observation) });
}

/** A local server the host either reached or did not. Nothing is installed for it and no address is asked for. */
function localScreen(route: ProviderRoute, sources: readonly DiscoveredCredentialSource[]): RouteScreen {
  const found = routeSource(route, sources);
  if (found) return row(stateFor('healthy'), route.found, ['continue'], { source: found });
  const observation = routeObservation(route, sources);
  return row(observation ? sourceIndicatorState(observation.state) : stateFor('empty'), route.missing,
    ['check-again'], { ...observedCause(observation), ...(route.link ? { link: route.link } : {}) });
}

/** The one entry point. `sources` is one credential-discovery read; a stale read is authority for nothing. */
export function routeScreen(route: ProviderRoute, sources: readonly DiscoveredCredentialSource[]): RouteScreen {
  switch (route.id) {
    case 'claude-subscription': return claudeSubscriptionScreen(route, sources);
    case 'openai-codex': return codexScreen(route, sources);
    case 'openai-chatgpt': return row(stateFor('empty'), route.missing, ['continue']);
    case 'ollama-local': return localScreen(route, sources);
    case 'ollama-signed-in': return localScreen(route, sources);
    default: return keyScreen(route, sources);
  }
}

/** Before any read has landed there is nothing observed, so the row says exactly that. */
export const loadingScreen = (): RouteScreen => row(stateFor('loading'), 'Checking this machine', []);

/** A read that failed asserts nothing about the machine; the row carries the refusal's own word. */
export const unreadableScreen = (word: string): RouteScreen => row(stateFor('unavailable'), word, ['check-again']);
