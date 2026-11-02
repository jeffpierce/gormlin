import type { CompatConnect } from './compatConnect';
import type { DiscoveredModel } from './providerModelsWire';
export const ONBOARDING_API_KEY = 'gormlin.onboarding.api-key.v1' as const;
/**
 * Closed provider set of contracts/catalog/onboarding-api-key.v1.md.
 * 'ollama' verifies the cloud relay (GET /api/tags on https://ollama.com,
 * Authorization: Bearer). 'anthropic-subscription-token' takes a `claude
 * setup-token` value, verifies with the subscription route's own headers
 * (GET /v1/models on https://api.anthropic.com), and is a subscription
 * credential, not an API key. Mirrors internal/seam/onboarding_api_key.go.
 */
export type APIKeyProvider = 'openai' | 'anthropic' | 'gemini' | 'ollama' | 'anthropic-subscription-token' | 'openai-compat';
export const API_KEY_PROVIDERS: readonly APIKeyProvider[] = ['openai', 'anthropic', 'gemini', 'ollama', 'anthropic-subscription-token', 'openai-compat'];
export type APIKeyReplyStatus = 'connected' | 'failed';
export interface OnboardingAPIKeyRequest {
    readonly action: 'connect';
    readonly command_id: string;
    readonly provider: APIKeyProvider;
    readonly account_id: string;
    readonly account_label: string;
    readonly account_purpose: string;
    readonly billing_lane_id: string;
    readonly billing_lane_label: string;
    readonly route_instance_id: string;
    readonly route_label: string;
    readonly credential_source_id: string;
    readonly credential_reference_id: string;
    readonly secret: string;
    /** Required for provider openai-compat; refused for every other provider. */
    readonly compat?: CompatConnect;
}
export interface OnboardingAPIKeyReply {
    readonly schema_version: typeof ONBOARDING_API_KEY;
    readonly command_id: string;
    readonly receipt_id?: string;
    readonly resulting_revision?: number;
    readonly account_id: string;
    readonly billing_lane_id: string;
    readonly route_instance_id: string;
    readonly credential_reference_id: string;
    readonly credential_source_id: string;
    readonly provider: APIKeyProvider;
    readonly route_type_id: string;
    readonly models: readonly DiscoveredModel[];
    readonly inventory_observed: boolean;
    readonly status: APIKeyReplyStatus;
    readonly cause?: string;
}
