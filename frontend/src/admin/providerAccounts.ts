import type { ProviderTopologyAccount, ProviderTopologyBinding, ProviderTopologyCredential, ProviderTopology, ProviderTopologyRoute, ProviderTopologyRuntimeBinding } from '../bridge/generated/providers.gen';
import { currentProviderTopology } from '../bridge/providerCatalog';
import { stateFor, type PresentationState } from '../state-vocab';
import { vendorName } from './vendorName';
/*
 * Pure projection of the sanitized provider topology into what the Providers
 * page shows: one row per account, its models, and one state each. State is
 * always a vocabulary entry (shape + colour + word); nothing here narrates.
 * Opaque identities are carried for the row's Details disclosure only.
 */
export interface ProviderModelRow {
    readonly binding: ProviderTopologyBinding;
    readonly state: PresentationState;
    readonly runtime?: ProviderTopologyRuntimeBinding;
}
export interface ProviderRouteRow {
    readonly route: ProviderTopologyRoute;
    readonly credential?: ProviderTopologyCredential;
    readonly credentialGeneration?: number;
    readonly accountEnabled: boolean;
    readonly payer: string;
    readonly active: boolean;
    readonly cause?: string;
    readonly state: PresentationState;
}
export interface ProviderAccountRow {
    readonly account: ProviderTopologyAccount;
    readonly provider: string;
    readonly kind: string;
    readonly payer: string;
    readonly routes: readonly ProviderRouteRow[];
    readonly state: PresentationState;
    readonly note?: string;
    readonly models: readonly ProviderModelRow[];
}
export function providerName(routeType: string): string {
    if (routeType.startsWith('anthropic.') || routeType.startsWith('RT-ANTHROPIC-'))
        return 'Claude';
    if (routeType === 'openai.subscription.app-server' || routeType === 'RT-OPENAI-SUBSCRIPTION-APPSERVER')
        return 'Codex';
    if (routeType === 'openai.subscription.responses' || routeType === 'RT-OPENAI-SUBSCRIPTION-RESPONSES')
        return 'ChatGPT';
    if (routeType.startsWith('openai.') || routeType.startsWith('RT-OPENAI-'))
        return 'OpenAI';
    if (routeType.startsWith('gemini.') || routeType.startsWith('RT-GEMINI-'))
        return 'Gemini';
    if (routeType.startsWith('ollama.') || routeType.startsWith('RT-OLLAMA-'))
        return 'Ollama';
    return routeType;
}
export function routeKind(routeType: string): string {
    if (routeType === 'ollama.local.proxy' || routeType === 'RT-OLLAMA-LOCAL-PROXY')
        return 'local';
    if (routeType === 'ollama.subscription.local-relay' || routeType === 'RT-OLLAMA-SUBSCRIPTION-LOCAL-RELAY')
        return 'cloud via local';
    if (routeType === 'openai.subscription.app-server' || routeType === 'RT-OPENAI-SUBSCRIPTION-APPSERVER')
        return 'native';
    if (routeType.includes('.subscription.') || routeType.includes('-SUBSCRIPTION-'))
        return 'subscription';
    if (routeType.includes('.api.') || routeType.includes('-API-'))
        return 'API';
    return '';
}
export function providerRouteState(route: ProviderTopologyRoute): PresentationState {
    if (!route.enabled || route.availability === 'disabled')
        return stateFor('unavailable');
    if (route.availability === 'unavailable' || route.readiness === 'needs_attention')
        return stateFor('unavailable');
    return route.readiness === 'ready' ? stateFor('healthy') : stateFor('pending');
}

export function providerRouteReadinessText(row: ProviderRouteRow): string {
    const { route, credential } = row;
    if (!row.accountEnabled)
        return 'Disabled · this account is turned off.';
    if (!route.enabled || route.availability === 'disabled')
        return 'Disabled · this route is turned off.';
    if (route.readiness === 'needs_attention')
        return `Needs attention · ${route.cause ?? 'Provider readiness could not be confirmed.'}`;
    if (route.readiness === 'not_checked')
        return 'Not checked yet';
    const signIn = credential?.source_class === 'sign_in_file' || route.route_type_id === 'RT-OPENAI-SUBSCRIPTION-RESPONSES' || route.route_type_id === 'openai.subscription.responses';
    // One Ollama account holds a local route and a cloud route on the same local endpoint: each says which it is.
    const ollamaCloud = route.route_type_id === 'RT-OLLAMA-SUBSCRIPTION-LOCAL-RELAY';
    const credentialText = signIn ? 'signed in' : ollamaCloud ? 'cloud models' : credential?.source_class === 'local_endpoint' ? 'local models' : 'credential resolved';
    const listingAt = route.evidence.last_listing_ok ? route.evidence.last_listing_at : undefined;
    const replyAt = route.evidence.last_reply_ok ? route.evidence.last_reply_at : undefined;
    if (replyAt && (!listingAt || Date.parse(replyAt) > Date.parse(listingAt)))
        return `Ready · ${credentialText} · last reply ${clockTime(replyAt)}`;
    if (listingAt) {
        const count = route.evidence.last_listing_model_count;
        const listed = count === undefined ? 'Models listed' : `${count} models listed`;
        return `Ready · ${credentialText} · ${listed} ${relativeTime(listingAt)}`;
    }
    return `Ready · ${credentialText}`;
}

function clockTime(value: string): string {
    const date = new Date(value);
    return Number.isNaN(date.getTime()) ? 'time unavailable' : new Intl.DateTimeFormat(undefined, { hour: 'numeric', minute: '2-digit' }).format(date);
}

function relativeTime(value: string): string {
    const seconds = Math.max(0, Math.floor((Date.now() - Date.parse(value)) / 1000));
    if (!Number.isFinite(seconds)) return 'at an unrecorded time';
    if (seconds < 60) return 'just now';
    if (seconds < 3600) return `${Math.floor(seconds / 60)} min${Math.floor(seconds / 60) === 1 ? '' : 's'} ago`;
    if (seconds < 86400) return `${Math.floor(seconds / 3600)} hr${Math.floor(seconds / 3600) === 1 ? '' : 's'} ago`;
    return `${Math.floor(seconds / 86400)} day${Math.floor(seconds / 86400) === 1 ? '' : 's'} ago`;
}

export function providerAccountRows(view: ProviderTopology): readonly ProviderAccountRow[] {
    const current = currentProviderTopology(view);
    return view.accounts.map(account => {
        const routes = view.routes.filter(route => route.account_id === account.account_id).map(route => {
            const lane = view.billing_lanes.find(item => item.billing_lane_id === route.billing_lane_id);
            const credential = view.credentials.find(item => item.credential_reference_id === route.credential_reference_id);
            const runtime = view.resources.find(item => item.route_instance_id === route.route_instance_id
                && item.generation === route.generation && item.active);
            const cause = route.availability === 'unavailable' ? route.unavailable_message ?? route.unavailable_cause : !route.enabled || route.availability === 'disabled' ? 'Account route is disabled.' : undefined;
            return {
                route, credential, credentialGeneration: runtime?.credential_generation,
                accountEnabled: account.enabled, payer: lane?.label ?? '', active: current && route.availability === 'active', state: providerRouteState(route), ...(cause ? {
                    cause
                } : {})
            };
        });
        const routeType = routes.length === 1 ? routes[0].route.route_type_id : '';
        const enabledRoutes = routes.filter(item => item.route.enabled && item.route.availability !== 'disabled');
        const needsAttention = enabledRoutes.some(item => item.route.readiness === 'needs_attention' || item.route.availability === 'unavailable');
        const allReady = enabledRoutes.length > 0 && enabledRoutes.every(item => item.route.readiness === 'ready');
        const allDisabled = routes.length > 0 && enabledRoutes.length === 0;
        const state = !account.enabled || allDisabled ? stateFor('unavailable') : needsAttention ? stateFor('unavailable')
            : allReady ? stateFor('healthy') : stateFor('pending');
        return {
            account, provider: vendorName(view.vendors.find(item => item.vendor_id === account.vendor_id)?.label, providerName(routeType)), kind: routeKind(routeType), payer: routes.length === 1 ? routes[0].payer : '', routes, state, models: [], ...(!account.enabled ? {
                note: 'Account is disabled.'
            } : {})
        };
    });
}
export function runtimeState(view: ProviderTopology | null, stale: boolean): PresentationState {
    if (!view)
        return stateFor('pending');
    if (stale)
        return stateFor('stale');
    if (view.runtime_state === 'active')
        return view.accounts.length === 0 ? stateFor('empty') : currentProviderTopology(view) ? stateFor('applied') : stateFor('stale');
    if (view.runtime_state === 'held')
        return stateFor('pending');
    if (view.runtime_state === 'revision_mismatch')
        return stateFor('stale');
    if (view.runtime_state === 'closed' || view.runtime_state === 'unavailable')
        return stateFor('unavailable');
    return stateFor('pending');
}
