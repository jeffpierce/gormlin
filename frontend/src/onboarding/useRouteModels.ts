import { useCallback, useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { DiscoveredModel } from '../bridge/providerModelsWire';
import type { SourceModelsReply } from '../bridge/sourceModelsWire';
import { modelInventoryReuseText } from '../bridge/modelInventoryText';
import { createUIEventReporter } from '../diagnostic/uiEvent';
import { releaseDateOf } from '../shell/modelLineGroups';
import { setupCause } from './setupDiagnostics';
import { subscribeProviderModelInvalidation } from '../bridge/providerModelInvalidationEvents';

export interface RouteModelChoice { readonly id: string; readonly label: string }
export interface RouteModels {
  readonly choices: readonly RouteModelChoice[]; readonly listing: boolean; readonly observed: boolean;
  readonly failure: string | null; readonly inventory?: SourceModelsReply; readonly refresh: () => void; readonly stale: boolean;
}
type RouteModelsState = Omit<RouteModels, 'refresh' | 'stale'>;
export const modelChoice = (model: DiscoveredModel): RouteModelChoice => ({ id: model.id, label: model.display_name || model.id });
const releaseTime = (model: DiscoveredModel): number | undefined => {
  const parsed = Date.parse(releaseDateOf({ releasedAt: model.released_at, createdAt: model.created_at }) ?? '');
  return Number.isFinite(parsed) ? parsed : undefined;
};
/** Chat-capable rows, newest first by the composer's release-date rule, so the preselected
 * default is the newest chat model rather than the provider's first-listed one. Undated rows
 * (Ollama, Codex) keep the provider's order after any dated rows. */
export const modelChoices = (models: readonly DiscoveredModel[]): readonly RouteModelChoice[] =>
  models.filter((model) => !model.unavailable_reason).sort((a, b) => {
    const x = releaseTime(a), y = releaseTime(b);
    return x === undefined ? (y === undefined ? 0 : 1) : y === undefined ? -1 : y - x;
  }).map(modelChoice);
/** Every list uses one enrolled account/route. Failed observations heal in place. */
export function useRouteModels(client: HostClient, target: { readonly accountId: string; readonly routeInstanceId: string; readonly revision?: number } | null): RouteModels {
  const [state, setState] = useState<RouteModelsState>({ choices: [], listing: false, observed: false, failure: null });
  const epoch = useRef(0);
  const [refreshSequence, setRefreshSequence] = useState(0);
  const forceNext = useRef(false);
  const refresh = useCallback(() => { forceNext.current = true; setRefreshSequence((old) => old + 1); }, []);
  useEffect(() => {
    const current = ++epoch.current;
    const valid = () => epoch.current === current;
    const report = createUIEventReporter((event) => client.uiEvent(event));
    const force = forceNext.current;
    forceNext.current = false;
    const read = async () => {
      if (!target || !valid()) return;
      setState((old) => ({ ...old, listing: true }));
      try {
        const reply = await client.listSourceModels({ command_id: crypto.randomUUID(), account_id: target.accountId,
          route_instance_id: target.routeInstanceId, ...(force ? { force: true } : {}) });
        if (!valid()) return;
        if (reply.account_id !== target.accountId || reply.route_instance_id !== target.routeInstanceId) throw { code: 'source_models_identity_mismatch' };
        setState({ choices: modelChoices(reply.models), listing: false, observed: reply.inventory_observed,
          failure: reply.inventory_observed ? null : reply.cause_type ?? 'inventory_not_observed', inventory: reply });
        if (!reply.inventory_observed) {
          report.report({ level: 'warn', event: 'onboarding.models_failed', surface: 'onboarding', cause: reply.cause_type ?? 'inventory_not_observed', fields: { route: target.routeInstanceId } });
        }
      } catch (error) {
        if (!valid()) return;
        const cause = setupCause(error); setState({ choices: [], listing: false, observed: false, failure: cause });
        report.report({ level: 'warn', event: 'onboarding.models_failed', surface: 'onboarding', cause, fields: { route: target.routeInstanceId } });
      }
    };
    if (target) {
      setState({ choices: [], listing: false, observed: false, failure: null });
      void read();
    } else setState({ choices: [], listing: false, observed: false, failure: null });
    return () => { epoch.current += 1; report.dispose(); };
  }, [client, target?.accountId, target?.routeInstanceId, refreshSequence]);
  useEffect(() => {
    if (!target) return;
    return subscribeProviderModelInvalidation((event) => {
      if (event.accountId !== target.accountId) return;
      if (event.cause === 'account_removed') {
        epoch.current += 1;
        setState({ choices: [], listing: false, observed: false, failure: 'account_removed' });
      } else {
        forceNext.current = false;
        setRefreshSequence((old) => old + 1);
      }
    });
  }, [target?.accountId, target?.routeInstanceId]);
  return { ...state, refresh, stale: Boolean(target && state.inventory && target.revision !== undefined
    && state.inventory.config_revision !== target.revision) };
}
