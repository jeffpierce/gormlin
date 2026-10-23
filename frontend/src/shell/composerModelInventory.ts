import type { HostClient } from '../bridge/client';
import type { ProviderTopologyPayload, ProviderTopologyRoute } from '../bridge/providerAdminWire';
import type { SourceModelsCause, SourceModelsReply } from '../bridge/sourceModelsWire';
import { modelInventoryCauseText, modelInventoryReuseText } from '../bridge/modelInventoryText';
export interface Inventory {
    readonly reply?: SourceModelsReply;
    /** Local time of the last successful list call, independent of provider clock. */
    readonly lastListedAt?: number;
    readonly unavailableReason?: string;
    readonly reuseNote?: string;
    readonly retry?: boolean;
}
export const successfulModelRefreshIntervalMs = 60_000;
export const inventoryScope = (view: ProviderTopologyPayload) => JSON.stringify({
    // Route identity only: a settings edit that leaves every route, generation and credential
    // unchanged must not read as "Provider routes changed" (gormlin:819).
    routes: view.routes.map(route => [route.account_id, route.route_instance_id, route.generation, route.credential_reference_id, route.enabled, route.billing_lane_id, route.execution_modes, route.availability, route.unavailable_cause])
});
export const failureText = (error: unknown) => error instanceof Error ? error.message : 'Model listing was not reached.';
/** The host's most specific listing cause; see bridge/modelInventoryText. */
export const causeText = (cause: SourceModelsCause | undefined, detail?: string) => modelInventoryCauseText(cause, detail);
export const routeCause = (route: ProviderTopologyRoute) => route.availability === 'unavailable' ? route.unavailable_message ?? `Provider route is unavailable (${route.unavailable_cause ?? 'cause not observed'}).` : route.availability === 'disabled' || !route.enabled ? 'Account route is disabled.' : undefined;
export function inventoryMatches(reply: SourceModelsReply, route: ProviderTopologyRoute, view: ProviderTopologyPayload): boolean {
    const resource = view.resources.find(item => item.route_instance_id === route.route_instance_id
        && item.generation === route.generation && item.active);
    // A listing stays valid across config revisions while its route, generation and credential
    // generation are unchanged; a settings edit no longer makes every list "could not be read".
    return reply.account_id === route.account_id
        && reply.route_instance_id === route.route_instance_id && reply.route_type_id === route.route_type_id
        && reply.route_generation === route.generation && reply.credential_reference_id === route.credential_reference_id
        && Boolean(reply.credential_generation && reply.observation_id)
        && (!resource?.credential_generation || resource.credential_generation === reply.credential_generation);
}
export function newerInventory(prior: Inventory | undefined, next: Inventory): Inventory {
    const a = prior?.reply, b = next.reply;
    const sameIdentity = a && b && a.account_id === b.account_id && a.route_instance_id === b.route_instance_id
        && a.route_type_id === b.route_type_id && a.route_generation === b.route_generation
        && a.config_revision === b.config_revision && a.credential_reference_id === b.credential_reference_id
        && a.credential_generation === b.credential_generation && a.source_id === b.source_id;
    if (sameIdentity && Date.parse(a.observed_at) > Date.parse(b.observed_at))
        return next.reuseNote ? { ...prior!, reuseNote: next.reuseNote } : prior!;
    return next;
}
export async function observeComposerModels(client: HostClient, refresh: () => Promise<unknown>, prior: ReadonlyMap<string, Inventory>, force = false) {
    const [fresh, config] = await Promise.all([refresh(), client.readConfig()]);
    const view = fresh as ProviderTopologyPayload;
    if (view.config_revision !== config.revision)
        throw Object.assign(new Error('Reading current provider settings…'), {
            cause_type: 'revision_moved'
        });
    const rows = await Promise.all(view.routes.map(async (route): Promise<readonly [
        string,
        Inventory
    ]> => {
        const old = prior.get(route.route_instance_id);
        const cause = routeCause(route);
        const enabled = view.accounts.some(account => account.account_id === route.account_id && account.enabled) && route.enabled;
        if (!enabled)
            return [route.route_instance_id, {
                    unavailableReason: 'Account route is disabled.'
                }];
        if (cause)
            return [route.route_instance_id, {
                    ...old, unavailableReason: cause, retry: true
                }];
        if (!force && old?.reply && !old.retry && inventoryMatches(old.reply, route, view)
            && old.lastListedAt !== undefined && Date.now() - old.lastListedAt < successfulModelRefreshIntervalMs)
            return [route.route_instance_id, old];
        try {
            const reply = await client.listSourceModels({
                command_id: crypto.randomUUID(), account_id: route.account_id, route_instance_id: route.route_instance_id,
                ...(force ? { force: true } : {})
            });
            if (!inventoryMatches(reply, route, view))
                return [route.route_instance_id, {
                        ...old, retry: true, reuseNote: modelInventoryReuseText(reply),
                        unavailableReason: 'Reading current route models…'
                    }];
            if (!reply.inventory_observed)
                return [route.route_instance_id, {
                        ...old, reply: old?.reply?.inventory_observed ? old.reply : reply, retry: true,
                        reuseNote: modelInventoryReuseText(reply), unavailableReason: causeText(reply.cause_type, reply.cause_detail)
                    }];
            return [route.route_instance_id, newerInventory(old, { reply, lastListedAt: Date.now(),
                reuseNote: modelInventoryReuseText(reply) })];
        }
        catch (error) {
            return [route.route_instance_id, {
                    ...old, retry: true, unavailableReason: failureText(error)
                }];
        }
    }));
    const inventories = new Map<string, Inventory>(rows);
    return {
        view, config, inventories, retry: rows.some(([, value]) => value.retry)
    };
}
