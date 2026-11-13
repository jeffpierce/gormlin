/**
 * Admin add-account, route side: the two facts the form needs about a chosen
 * route that neither providerRoutes.ts (data only) nor providerRouteScreen.ts
 * (the screen decision) owns.
 *
 * Both exist because Admin now answers the project lead's question 1 with the same list
 * Onboarding does (providers/providerRoutes.ts, imported, never forked), and a
 * route is not the same thing as the ProviderChoice the enrollment draft has
 * always been built from.
 *
 * THE DEFECT THIS FILE FIXES (useAddAccount.ts:143 as it stood):
 *
 *   const apiKeyProvider = provider.discoveryProvider as APIKeyProvider;
 *
 * The old form chose a PROVIDER ("Claude"), not a route, so a machine with no
 * Anthropic credential to discover fell back to a paste field whose provider was
 * the discovery key cast straight across: 'anthropic'. That is the METERED API
 * account in onboarding-api-key.v1 / apiKeyMetadata ("Anthropic — API key",
 * "Anthropic — metered API"). A person whose only Anthropic relationship is a
 * Claude subscription was therefore offered a field that, once verified, enrolled
 * them onto metered API billing under a route that bills nobody's subscription.
 * Payer selection has to be exact, so the cast is gone: a paste field's provider
 * can now only ever be the one the chosen route declares for itself, and only
 * where that route's own screen actually offers a paste field. The Claude
 * subscription route declares none (its credential is the Claude Code sign-in
 * file, read at use), so it can no longer resolve to 'anthropic' at all.
 */
import type { APIKeyProvider } from '../bridge/generated/providers.gen';
import type { RouteScreen } from '../onboarding/providerRouteScreen';
import type { ProviderRoute } from '../providers/providerRoutes';
import { PROVIDERS, type ProviderChoice } from './providerAddAccount';

/**
 * The api-key provider a paste field on this route verifies against, or
 * undefined where this route has no paste field to offer. Nothing casts a
 * discovery provider into an api-key provider; the route declares its own, and a
 * route that declares none is never resolved to one.
 */
export const routeKeyProvider = (
  route: ProviderRoute, screen: RouteScreen,
): APIKeyProvider | undefined => (screen.pasteKey ? route.apiKeyProvider : undefined);

/**
 * The ProviderChoice a route enrolls as. buildEnrollDraft and defaultAccountName
 * have always taken one, and the account names Admin already produced come from
 * its short label ("Claude" + "subscription"), so the route maps onto the
 * existing choice rather than renaming every account Admin creates.
 */
export function providerChoiceForRoute(route: ProviderRoute): ProviderChoice {
  const choice = PROVIDERS.find((candidate) => candidate.discoveryProvider === route.discoveryProvider);
  // PROVIDERS covers every discovery provider a route can name; a miss is a defect in one of the two lists.
  if (!choice) throw new Error('No provider is defined for the ' + route.label + ' route.');
  return choice;
}
