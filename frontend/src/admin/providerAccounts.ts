import type { ProviderTopologyAccount, ProviderTopologyBinding, ProviderTopologyPayload, ProviderTopologyRoute, ProviderTopologyRuntimeBinding, } from '../bridge/providerAdminWire';
import { currentProviderTopology } from '../bridge/providerCatalog';
import { stateFor, type PresentationState } from '../state-vocab';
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
export function providerRouteState(route: ProviderTopologyRoute, current = true): PresentationState {
    if (!current)
        return stateFor('pending');
    if (!route.enabled || route.availability === 'disabled')
        return stateFor('unavailable');
    return stateFor(route.availability === 'active' ? 'unknown' : route.availability === 'unavailable' ? 'unavailable' : 'pending');
}
export function providerAccountRows(view: ProviderTopologyPayload): readonly ProviderAccountRow[] {
    const current = currentProviderTopology(view);
    return view.accounts.map(account => {
        const routes = view.routes.filter(route => route.account_id === account.account_id).map(route => {
            const lane = view.billing_lanes.find(item => item.billing_lane_id === route.billing_lane_id);
            const cause = route.availability === 'unavailable' ? route.unavailable_message ?? route.unavailable_cause : !route.enabled || route.availability === 'disabled' ? 'Account route is disabled.' : undefined;
            return {
                route, payer: lane?.label ?? '', active: current && route.availability === 'active', state: providerRouteState(route, current), ...(cause ? {
                    cause
                } : {})
            };
        });
        const routeType = routes.length === 1 ? routes[0].route.route_type_id : '';
        const unavailable = routes.find(item => item.route.availability === 'unavailable');
        const confirmed = routes.some(item => item.active && item.state.kind === 'healthy');
        const activeUnverified = routes.some(item => item.active && item.state.kind === 'unknown');
        const state = !account.enabled ? stateFor('unavailable') : confirmed ? stateFor('healthy')
            : unavailable ? stateFor('unavailable') : activeUnverified ? stateFor('unknown') : stateFor('pending');
        return {
            account, provider: view.vendors.find(item => item.vendor_id === account.vendor_id)?.label ?? providerName(routeType), kind: routeKind(routeType), payer: routes.length === 1 ? routes[0].payer : '', routes, state, models: [], ...(!account.enabled ? {
                note: 'Account is disabled.'
            } : unavailable?.cause ? {
                note: unavailable.cause
            } : {})
        };
    });
}
export function runtimeState(view: ProviderTopologyPayload | null, stale: boolean): PresentationState {
    if (!view)
        return stateFor('unknown');
    if (stale)
        return stateFor('stale');
    if (view.runtime_state === 'active')
        return currentProviderTopology(view) ? stateFor('unknown') : stateFor('stale');
    if (view.runtime_state === 'held')
        return stateFor('pending');
    if (view.runtime_state === 'revision_mismatch')
        return stateFor('stale');
    if (view.runtime_state === 'closed' || view.runtime_state === 'unavailable')
        return stateFor('unavailable');
    return stateFor('unknown');
}
