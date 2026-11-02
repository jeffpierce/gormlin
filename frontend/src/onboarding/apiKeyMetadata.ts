import type { APIKeyProvider } from '../bridge/generated/providers.gen';
import type { APIKeyMetadata } from './useOnboardingAPIKeys';

const names: Readonly<Record<APIKeyProvider, string>> = {
  'openai-compat': 'OpenAI-compatible', openai: 'OpenAI', anthropic: 'Anthropic', gemini: 'Google Gemini', ollama: 'Ollama',
  'anthropic-subscription-token': 'Claude',
};
/** anthropic-subscription-token is a subscription credential, not an API key - its copy says so instead of reusing the API-key wording. */
const isSubscription = (provider: APIKeyProvider) => provider === 'anthropic-subscription-token';

/** Creates a new API account identity only for an explicit Connect action. No model/default is selected here. */
export function apiKeyMetadata(provider: APIKeyProvider, _revision?: number): APIKeyMetadata {
  const name = names[provider];
  const connection = isSubscription(provider) ? 'subscription' : 'API key';
  return { action: 'connect', command_id: crypto.randomUUID(), provider,
    account_id: crypto.randomUUID(), account_label: `${name} · ${connection}`, account_purpose: `${connection} connection added during setup`,
    billing_lane_id: crypto.randomUUID(), billing_lane_label: isSubscription(provider) ? `${name} — subscription` : `${name} — metered API`,
    route_instance_id: crypto.randomUUID(), route_label: isSubscription(provider) ? `${name} subscription` : `${name} API`,
    credential_source_id: crypto.randomUUID(), credential_reference_id: crypto.randomUUID() };
}
