/**
 * Static, provider-authored reference data for where to get a key, a link to
 * that provider's key page, and the shape a real key has. Shared between
 * Onboarding (lane key fields) and Admin (Providers / Credentials); this file
 * is data-only and never renders anything itself.
 *
 * Operator rule this exists to satisfy: key guidance is mandatory on every
 * key field — where to get it, a link to the provider's key page, what a
 * real key looks like. The user is never asked for a fact the app can find
 * itself; a key is the one fact the machine has nothing to find, so this is
 * reference copy, not an observed fact.
 */

export type ProviderKeyGuidanceId = 'anthropic' | 'openai' | 'gemini' | 'ollama' | 'anthropic-subscription-token' | 'openai-compat';

export interface ProviderKeyGuidance {
  /** Where to get the key, one short sentence. */
  readonly where: string;
  /** Direct link to that provider's key page. Omitted where there is no page to link - e.g. a value printed by a local command. */
  readonly url?: string;
  /** The prefix/shape a real key has, as the onboarding mock's needsPlaceholder shows it. */
  readonly looksLike: string;
  /**
   * The paste field's own placeholder. Additive 2026-09-22: it lives here so a
   * field cannot show a different shape from the guidance above it. A call site
   * reads it rather than restating a prefix of its own.
   */
  readonly placeholder: string;
}

export const providerKeyGuidance: Readonly<Record<ProviderKeyGuidanceId, ProviderKeyGuidance>> = {
  'openai-compat': {
    where: 'the host you are connecting, on its API keys page.',
    looksLike: 'host-specific',
    placeholder: 'API key',
  },
  anthropic: {
    where: 'Anthropic Console, under API keys.',
    url: 'https://console.anthropic.com/settings/keys',
    looksLike: 'sk-ant-…',
    placeholder: 'sk-ant-…',
  },
  openai: {
    where: 'the OpenAI platform, under API keys.',
    url: 'https://platform.openai.com/api-keys',
    looksLike: 'sk-…',
    placeholder: 'sk-…',
  },
  gemini: {
    where: 'Google AI Studio, under API keys.',
    url: 'https://aistudio.google.com/apikey',
    looksLike: 'AIza…',
    placeholder: 'AIza…',
  },
  ollama: {
    where: "Ollama's account settings, under API keys.",
    url: 'https://ollama.com/settings/keys',
    looksLike: 'copied in full; Ollama does not publish a fixed prefix.',
    placeholder: 'the key, copied in full',
  },
  'anthropic-subscription-token': {
    where: 'the value printed by running claude setup-token in a terminal',
    looksLike: 'copied in full from the terminal output; not a fixed prefix.',
    placeholder: 'the value, copied in full',
  },
};
