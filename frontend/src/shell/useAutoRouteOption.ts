import { useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ProviderTopology } from '../bridge/generated/providers.gen';
import { AUTO_POOL_ID, autoRouteChoice, poolRouteChoice } from '../bridge/routeModelChoiceClient';
import { subscribeRouteModelInventory } from '../bridge/routeModelInventoryEvents';
import type { RouteAutoView } from '../bridge/routePoolsClient';
import type { ComposerModelOption } from './composerModelOptionTypes';
import { AUTO_PICKER_KEY } from './modelPickerOrder';
import type { RouteModelChoice } from './routeModelChoice';

export const AUTO_LABEL = 'Auto';
export const AUTO_NEEDS_ACCOUNT = 'Auto stays on one account: choose a model on the account Auto should use, then choose Auto.';

/** The account route Auto stays on: the selected model's, or the selected Auto's. A saved pool or no choice names none. */
function autoBase(selected: RouteModelChoice | null): RouteModelChoice | null {
  if (!selected || (selected.pool_id && selected.pool_id !== AUTO_POOL_ID) || !selected.account_id || !selected.route_instance_id) return null;
  return autoRouteChoice(selected);
}

type AutoRead = { readonly key: string; readonly view?: RouteAutoView; readonly cause?: string };

function memberText(view: RouteAutoView): string {
  return view.pool.members.map((member) => `${member.tier ?? 'standard'} ${member.route_model.vendor_model_id}`).join(' · ');
}

function autoOption(base: RouteModelChoice | null, read: AutoRead | null, view: ProviderTopology | null): ComposerModelOption {
  const account = base ? view?.accounts.find((item) => item.account_id === base.account_id) : undefined;
  const route = base ? view?.routes.find((item) => item.route_instance_id === base.route_instance_id) : undefined;
  // With no account the row still carries the bare Auto reference, so the menu treats it as a pool row (no pin and
  // no per-model facts); its unavailable reason keeps it from being chosen.
  const row: ComposerModelOption = { key: AUTO_PICKER_KEY, accountId: base?.account_id ?? AUTO_POOL_ID,
    shortname: account?.label ?? base?.account_id ?? 'No account', routeId: base?.route_instance_id ?? AUTO_POOL_ID,
    routeLabel: route?.label ?? 'Automatic routing', modelId: AUTO_LABEL, label: AUTO_LABEL, mode: base?.execution_mode,
    routeModel: base ?? poolRouteChoice(AUTO_POOL_ID) };
  // Shown, never hidden: a row Auto cannot use says exactly why.
  if (!base) return { ...row, unavailableReason: AUTO_NEEDS_ACCOUNT };
  if (!read) return { ...row, modelNote: 'Reading this account’s models for Auto…', inventoryStatus: 'reading' };
  if (read.cause || !read.view) return { ...row, unavailableReason: `Auto could not be read: ${read.cause ?? 'no reply'}`, inventoryStatus: 'unavailable' };
  if (read.view.pool.members.length === 0) return { ...row, unavailableReason: read.view.unavailable || 'Auto has no model to choose from on this account.' };
  return { ...row, modelNote: `Picks one per message: ${memberText(read.view)} (tiers from ${read.view.tier_source})` };
}

/** The chat menu's Auto row for the selected account route. The host builds Auto (routing.Pools.Auto) from that
 * route's models with the declared tier table. It is re-read when the menu's model list for that route changes
 * (inventoryKey: its observation), when a listing reply arrives for the route, or when the configuration changes. */
export function useAutoRouteOption(client: HostClient, view: ProviderTopology | null, selected: RouteModelChoice | null,
  inventoryKey: string): ComposerModelOption {
  const base = autoBase(selected);
  const key = base ? JSON.stringify([base.account_id, base.route_instance_id, base.route_type_id, base.billing_lane_id, base.execution_mode]) : '';
  const baseRef = useRef(base);
  baseRef.current = base;
  const [read, setRead] = useState<AutoRead | null>(null);
  const generation = view?.routes.find((item) => item.route_instance_id === base?.route_instance_id)?.generation ?? 0;
  const revision = view?.config_revision ?? 0;
  useEffect(() => {
    if (!key) return undefined;
    let live = true;
    const load = () => {
      const choice = baseRef.current;
      if (!choice) return;
      void client.routePoolAuto(choice).then((auto) => { if (live) setRead({ key, view: auto }); })
        .catch((error: unknown) => { if (live) setRead({ key, cause: error instanceof Error ? error.message : 'host unavailable' }); });
    };
    load();
    const stop = subscribeRouteModelInventory((reply) => { if (reply.route_instance_id === baseRef.current?.route_instance_id) load(); });
    return () => { live = false; stop(); };
  }, [client, key, generation, revision, inventoryKey]);
  // eslint-disable-next-line react-hooks/exhaustive-deps
  return useMemo(() => autoOption(base, read?.key === key ? read : null, view), [key, read, view, selected]);
}
