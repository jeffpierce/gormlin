import { ONBOARDING_API_KEY, API_KEY_PROVIDERS, type APIKeyProvider, type OnboardingAPIKeyReply, type OnboardingAPIKeyRequest } from './onboardingAPIKeyWire';
import type { DiscoveredModel } from './providerModelsWire';
import { parseModelFactFields } from './modelCapabilities';
import { compatPresenceOK } from './compatConnect';
import { parseProviderConnectionCancel } from './providerConnectionCancel';
type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
type ObjectValue = Record<string, unknown>;
const invalid = (): never => {
    throw new Error('The host returned an incomplete API-key result.');
};
const object = (value: unknown): ObjectValue => value !== null && typeof value === 'object' && !Array.isArray(value) ? value as ObjectValue : invalid();
const text = (value: unknown, max = 256): string => typeof value === 'string' && value.length > 0 && value.length <= max && value.trim() === value ? value : invalid();
const optionalText = (value: unknown, max = 256): string | undefined => value === undefined ? undefined : text(value, max);
const revision = (value: unknown): number => typeof value === 'number' && Number.isSafeInteger(value) && value > 0 ? value : invalid();
const model = (value: unknown): DiscoveredModel => {
    const x = object(value);
    return {
        id: text(x.id, 512), display_name: optionalText(x.display_name, 512), methods: Array.isArray(x.methods) ? x.methods.map((item) => text(item, 128)) : undefined, input_token_limit: x.input_token_limit === undefined ? undefined : revision(x.input_token_limit), output_token_limit: x.output_token_limit === undefined ? undefined : revision(x.output_token_limit), digest: optionalText(x.digest, 512), remote_model: optionalText(x.remote_model, 512), remote_host: optionalText(x.remote_host, 256), unavailable_reason: optionalText(x.unavailable_reason, 256), ...parseModelFactFields(x)
    };
};
const provider = (value: unknown): APIKeyProvider => API_KEY_PROVIDERS.includes(value as APIKeyProvider) ? value as APIKeyProvider : invalid();
export function validOnboardingAPIKeyRequest(value: unknown): value is OnboardingAPIKeyRequest {
    const x = value as Partial<OnboardingAPIKeyRequest> | null;
    const fields = ['command_id', 'account_id', 'account_label', 'account_purpose', 'billing_lane_id', 'billing_lane_label', 'route_instance_id', 'route_label', 'credential_source_id', 'credential_reference_id'] as const;
    return Boolean(x && x.action === 'connect' && API_KEY_PROVIDERS.includes(x.provider as APIKeyProvider) && fields.every(key => typeof x[key] === 'string' && x[key]!.length > 0 && x[key]!.length <= 256 && x[key]!.trim() === x[key]) && typeof x.secret === 'string' && x.secret.length > 0 && x.secret.length <= 8192 && !/[\u0000-\u001f\u007f-\u009f]/u.test(x.secret) && compatPresenceOK(x.provider, x.compat));
}
export function parseOnboardingAPIKeyReply(value: unknown): OnboardingAPIKeyReply {
    const x = object(value);
    if (x.schema_version !== ONBOARDING_API_KEY || (x.status !== 'connected' && x.status !== 'failed') || typeof x.inventory_observed !== 'boolean' || !Array.isArray(x.models))
        return invalid();
    const result: OnboardingAPIKeyReply = {
        schema_version: ONBOARDING_API_KEY, command_id: text(x.command_id), receipt_id: optionalText(x.receipt_id), resulting_revision: x.resulting_revision === undefined ? undefined : revision(x.resulting_revision), account_id: text(x.account_id), billing_lane_id: text(x.billing_lane_id), route_instance_id: text(x.route_instance_id), credential_reference_id: text(x.credential_reference_id), credential_source_id: text(x.credential_source_id), provider: provider(x.provider), route_type_id: text(x.route_type_id), models: x.models.map(model), inventory_observed: x.inventory_observed, status: x.status, cause: optionalText(x.cause)
    };
    if (result.status === 'failed' && (!result.cause || result.models.length > 0 || result.inventory_observed))
        return invalid();
    return result;
}
export function onboardingAPIKeyRequests(request: Request) {
    return {
        async cancelOnboardingAPIKey(commandID: string) {
            text(commandID);
            return parseProviderConnectionCancel(await request('command', ONBOARDING_API_KEY, {
                action: 'cancel', command_id: commandID
            }, [ONBOARDING_API_KEY]), ONBOARDING_API_KEY, commandID);
        },
        async connectOnboardingAPIKey(input: OnboardingAPIKeyRequest): Promise<OnboardingAPIKeyReply> {
            if (!validOnboardingAPIKeyRequest(input))
                throw Object.assign(new Error('Provider connection request is invalid. No request was sent.'), {
                    code: 'ERR-PROTOCOL-UNQUALIFIED'
                });
            const result = parseOnboardingAPIKeyReply(await request('command', ONBOARDING_API_KEY, {
                ...input
            }, [ONBOARDING_API_KEY], 0));
            if (result.command_id !== input.command_id || result.account_id !== input.account_id || result.billing_lane_id !== input.billing_lane_id || result.route_instance_id !== input.route_instance_id || result.credential_source_id !== input.credential_source_id || result.credential_reference_id !== input.credential_reference_id || result.provider !== input.provider)
                return invalid();
            return result;
        }
    };
}
