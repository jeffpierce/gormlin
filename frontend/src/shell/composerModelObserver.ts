import type { HostClient } from '../bridge/client';
import { observeComposerModels, newerInventory, type Inventory } from './composerModelInventory';
import { ReadInvalidated } from '../bridge/stateTopic';
import { transportDropCause } from '../bridge/transportDropCause';
export type ComposerObservation = Awaited<ReturnType<typeof observeComposerModels>>;
/** One mounted picker owns its initial listing and explicit operator refreshes. */
export class ComposerModelObserver {
    private readonly client: HostClient;
    private readonly refreshTopology: () => Promise<unknown>;
    private inventories: ReadonlyMap<string, Inventory>;
    private readonly observed: (value: ComposerObservation) => void;
    private readonly failed: (cause: unknown) => void;
    private readonly busy: (value: boolean) => void;
    private live = false;
    private working = false;
    private rerun = false;
    private rerunForce = false;
    private condition = '';
    private occurrences = 0;
    private firstObservedAt = '';
    constructor(client: HostClient, refreshTopology: () => Promise<unknown>, inventories: ReadonlyMap<string, Inventory>, observed: (value: ComposerObservation) => void, failed: (cause: unknown) => void, busy: (value: boolean) => void) {
        this.client = client;
        this.refreshTopology = refreshTopology;
        this.inventories = inventories;
        this.observed = observed;
        this.failed = failed;
        this.busy = busy;
    }
    start(): void {
        this.live = true;
        void this.refresh(false);
    }
    stop(): void {
        this.live = false;
    }
    accept(value: ReadonlyMap<string, Inventory>): void {
        this.inventories = value;
    }
    async refresh(force = true): Promise<void> {
        if (!this.live)
            return;
        if (this.working) { this.rerun = true; this.rerunForce = this.rerunForce || force; return; }
        this.working = true;
        this.busy(true);
        try {
            const next = await observeComposerModels(this.client, this.refreshTopology, this.inventories, force);
            if (!this.live)
                return;
            for (const [id, value] of next.inventories) {
                const prior = this.inventories.get(id);
                if (prior?.reply && value.reply && prior.reply.config_revision === value.reply.config_revision && prior.reply.route_generation === value.reply.route_generation)
                    next.inventories.set(id, newerInventory(prior, value));
            }
            this.inventories = next.inventories;
            this.observed(next);
            if (next.retry) {
                const failedRoutes = next.view.routes.filter(route => next.inventories.get(route.route_instance_id)?.retry)
                    .map(route => [route.route_instance_id, route.generation, route.unavailable_cause ??
                        next.inventories.get(route.route_instance_id)?.reply?.cause_type ?? 'listing_unavailable']);
                this.warn('route_inventory_unavailable', JSON.stringify(failedRoutes));
            } else this.recovered();
        }
        catch (cause) {
            if (this.live) {
                // A newer refresh owns the listing now (ReadInvalidated), or the socket dropped and
                // the reconnect re-runs this read: neither is a failure this listing should report.
                // The picker still leaves busy(false) below, so a live listing never hangs.
                if (!(cause instanceof ReadInvalidated) && transportDropCause(cause) === null) {
                    this.failed(cause);
                    this.warn(this.cause(cause));
                }
            }
        }
        finally {
            this.working = false;
            if (this.live) {
                this.busy(false);
                if (this.rerun) {
                    const rerunForce = this.rerunForce;
                    this.rerun = false; this.rerunForce = false;
                    void this.refresh(rerunForce);
                }
            }
        }
    }
    private cause(value: unknown): string {
        const row = value && typeof value === 'object' ? value as Record<string, unknown> : {};
        const cause = row.cause_type ?? row.code;
        return typeof cause === 'string' && /^[a-zA-Z0-9_-]{1,96}$/.test(cause) ? cause : 'provider_observation_unavailable';
    }
    private warn(cause: string, scope = ''): void {
        const condition = JSON.stringify([cause, scope]);
        const changed = condition !== this.condition;
        if (changed) {
            this.condition = condition;
            this.occurrences = 0;
            this.firstObservedAt = new Date().toISOString();
        }
        this.occurrences += 1;
        // Keep the first warning visible. Repeated observations retain counts
        // in debug summaries instead of adding the same warning every poll.
        if (!changed && (this.occurrences & (this.occurrences - 1)) !== 0) return;
        void this.client.uiEvent({
            level: changed ? 'warn' : 'debug', event: 'model_inventory.refresh_needed', surface: 'chat', cause, fields: {
                occurrences: this.occurrences,
                route_scope: scope,
                first_observed_at: this.firstObservedAt, last_observed_at: new Date().toISOString()
            }
        }).catch(() => undefined);
    }
    private recovered(): void {
        if (!this.condition) return;
        void this.client.uiEvent({ level: 'info', event: 'model_inventory.recovered', surface: 'chat', fields: {
            occurrences: this.occurrences, first_observed_at: this.firstObservedAt,
            recovered_at: new Date().toISOString()
        } }).catch(() => undefined);
        this.condition = ''; this.occurrences = 0; this.firstObservedAt = '';
    }
}
