import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ProviderTopology } from '../bridge/generated/providers.gen';
import { AUTO_POOL_ID, autoRouteChoice } from '../bridge/routeModelChoiceClient';
import { subscribeRouteModelInventory } from '../bridge/routeModelInventoryEvents';
import { subscribeStateTopic } from '../bridge/stateTopic';
import { modelDisplayName } from './modelDisplayName';
import { ROUTE_POOLS_CHANGED, type RouteAutoView, type RouteDeciderStatus } from '../bridge/routePoolsClient';
import type { ComposerModelOption } from './composerModelOptionTypes';
import { autoPickerKey } from './modelPickerOrder';
import type { RouteModelChoice } from './routeModelChoice';

export const AUTO_LABEL = 'Auto';

/** One account route Auto could run on, with its Auto choice and the account name the menu's model rows use for it. */
export type AutoBase = { readonly key: string; readonly accountId: string; readonly routeId: string; readonly choice: RouteModelChoice; readonly shortname?: string };

type AutoRead = { readonly view?: RouteAutoView; readonly cause?: string };

const baseKey = (choice: RouteModelChoice) =>
  JSON.stringify([choice.account_id, choice.route_instance_id, choice.route_type_id, choice.billing_lane_id, choice.execution_mode]);

/** Auto per account route (one account, Auto uses it; several, the operator picks the vendor and payer): one base per
 * account route and mode the menu lists a model on, plus the selected Auto's own route. No cross-account mixing. */
export function autoBases(options: readonly ComposerModelOption[], selected: RouteModelChoice | null): AutoBase[] {
  const bases = new Map<string, AutoBase>();
  const add = (choice: RouteModelChoice, shortname?: string) => {
    const auto = autoRouteChoice(choice);
    const key = baseKey(auto);
    const old = bases.get(key);
    if (!old || (!old.shortname && shortname)) bases.set(key, { key, accountId: auto.account_id, routeId: auto.route_instance_id, choice: old?.choice ?? auto, shortname });
  };
  if (selected?.pool_id === AUTO_POOL_ID && selected.account_id && selected.route_instance_id) add(selected);
  for (const option of options) {
    const choice = option.routeModel;
    if (choice && !choice.pool_id && !choice.explicit_unverified && !option.unavailableReason) add(choice, option.shortname);
  }
  return [...bases.values()];
}

/** How soon to read an Auto again while something outside the menu can change it: a download in progress (1 s), and,
 * only while that Auto is the selected choice, the decision model not ready (10 s) or ready (30 s, so the memory it holds
 * stays current in the row). A chat on a model never polls; opening the menu reads every Auto again (refresh). */
function rereadMs(view: RouteAutoView | undefined, selected: boolean): number | undefined {
  if (!view) return undefined;
  if (view.decider.pull?.state === 'running') return 1000;
  if (!selected) return undefined;
  return view.decider.ready ? 30000 : 10000;
}

const sizeText = (bytes: number) => (bytes >= 1_000_000_000 ? `${(bytes / 1e9).toFixed(1)} GB` : `${Math.floor(bytes / 1_000_000)} MB`);
/** Where the decision model's memory goes, from the host: it is asked to stay loaded (keep_alive -1), so Auto never pays the cold start. */
const residencyText = (decider: RouteDeciderStatus) => (decider.resident_bytes
  ? `The model stays loaded in Ollama, holding ${sizeText(decider.resident_bytes)} of memory.`
  : `The model loads on the first message, then stays loaded in Ollama (more than its ${sizeText(decider.download_bytes)} download).`);

function levelText(view: RouteAutoView): string {
  return view.pool.members.map((member) => `${member.level ?? '?'} ${modelDisplayName(member.route_model.vendor_model_id)}`).join(' · ');
}


/** The menu lists what can be picked: an Auto row exists only when that Auto can run now. The one exception is the
 * chat's current choice, which stays listed (greyed, its cause in the tooltip) so the chip and the menu still name it. */
function autoOption(base: AutoBase, read: AutoRead | undefined, view: ProviderTopology | null, selected: boolean): ComposerModelOption | null {
  const account = view?.accounts.find((item) => item.account_id === base.accountId);
  const route = view?.routes.find((item) => item.route_instance_id === base.routeId);
  const row: ComposerModelOption = { key: autoPickerKey(base.key), accountId: base.accountId, shortname: base.shortname ?? account?.label ?? base.accountId,
    routeId: base.routeId, routeLabel: route?.label ?? 'Automatic routing', modelId: AUTO_LABEL, label: AUTO_LABEL,
    mode: base.choice.execution_mode, routeModel: base.choice,
    // Every Auto member declares effort "auto" (routing.Auto), so the chip says so even before or without a read.
    poolEffort: ['auto'] };
  const auto = read?.view;
  if (auto && !auto.unavailable && auto.pool.members.length > 0) {
    // The row says what Auto does in a few words. How it does it is the row's tooltip: the levels, the decision model
    // and why it is the active one, and the memory it holds.
    const decision = auto.decider.selection_why ? `${auto.decider.selection_why} ` : `Decision model: ${auto.decider.model}. `;
    const residency = auto.decider.selection_why && auto.decider.resident_bytes ? 'It stays loaded in Ollama.' : residencyText(auto.decider);
    return { ...row, poolEffort: auto.pool.members.map((member) => member.effort ?? ''), modelNote: 'Picks a model for each message',
      detail: `A level (0 to 3) is decided for each message, then the cheapest model at or above it runs, cache counted. Levels: ${levelText(auto)}. ${decision}${residency}` };
  }
  if (!selected) return null;
  if (!read) return row;
  return { ...row, unavailableReason: 'Can’t run right now',
    detail: read.cause ? `Auto could not be read: ${read.cause}` : auto?.unavailable || 'Auto has no model to choose from on this account.' };
}

/** The chat menu's Auto rows, one per account route Auto can run on now (autoBases, autoOption). The host builds each
 * (routing.Pools.Auto) from that route's models with the tier map. Each is read again when the menu's model list
 * changes (inventoryKey), when a listing reply arrives for its route, when the configuration changes, when Admin
 * changes Auto's setup (ROUTE_POOLS_CHANGED), when the host pushes a new decision model status (routing.auto), when
 * the menu is opened (refresh), and on a timer while something outside the menu can change it. needsSetup is true when an account has models for Auto and only the decision model is missing. */
export function useAutoRouteOptions(client: HostClient, view: ProviderTopology | null, bases: readonly AutoBase[], selected: RouteModelChoice | null,
  inventoryKey: string): { readonly options: readonly ComposerModelOption[]; readonly needsSetup: boolean; readonly refresh: () => void } {
  const keys = JSON.stringify(bases.map((base) => base.key));
  const basesRef = useRef(bases);
  basesRef.current = bases;
  const selectedKey = selected?.pool_id === AUTO_POOL_ID ? baseKey(autoRouteChoice(selected)) : '';
  const selectedRef = useRef(selectedKey);
  selectedRef.current = selectedKey;
  const [reads, setReads] = useState<ReadonlyMap<string, AutoRead>>(new Map());
  const [nonce, setNonce] = useState(0);
  const refresh = useCallback(() => setNonce((n) => n + 1), []);
  const revision = view?.config_revision ?? 0;
  useEffect(() => {
    window.addEventListener(ROUTE_POOLS_CHANGED, refresh);
    return () => window.removeEventListener(ROUTE_POOLS_CHANGED, refresh);
  }, [refresh]);
  // The host answers Auto from the decision model status it holds and pushes routing.auto when that status moves.
  useEffect(() => subscribeStateTopic(client, 'routing.auto', refresh), [client, refresh]);
  useEffect(() => {
    let live = true;
    const timers = new Map<string, ReturnType<typeof setTimeout>>();
    const load = (base: AutoBase) => {
      clearTimeout(timers.get(base.key));
      void client.routePoolAuto(base.choice).then((auto) => {
        if (!live) return;
        setReads((old) => new Map(old).set(base.key, { view: auto }));
        const wait = rereadMs(auto, selectedRef.current === base.key);
        if (wait !== undefined) timers.set(base.key, setTimeout(() => load(base), wait));
      }).catch((error: unknown) => {
        if (live) setReads((old) => new Map(old).set(base.key, { cause: error instanceof Error ? error.message : 'host unavailable' }));
      });
    };
    for (const base of basesRef.current) load(base);
    const stop = subscribeRouteModelInventory((reply) => {
      for (const base of basesRef.current) if (base.routeId === reply.route_instance_id) load(base);
    });
    return () => { live = false; for (const timer of timers.values()) clearTimeout(timer); stop(); };
  }, [client, keys, revision, inventoryKey, nonce, selectedKey]);
  return useMemo(() => {
    const rows = bases.flatMap((base) => autoOption(base, reads.get(base.key), view, base.key === selectedKey) ?? []);
    // Two Auto rows under one account name (one account, two routes that can both run Auto) are told apart by their route.
    const perAccount = new Map<string, number>();
    for (const row of rows) perAccount.set(row.accountId, (perAccount.get(row.accountId) ?? 0) + 1);
    const options = rows.map((row) => ((perAccount.get(row.accountId) ?? 0) > 1 && row.modelNote ? { ...row, modelNote: `${row.routeLabel} · ${row.modelNote}` } : row));
    const needsSetup = bases.some((base) => {
      const auto = reads.get(base.key)?.view;
      return auto !== undefined && auto.pool.members.length > 0 && !auto.decider.ready;
    });
    return { options, needsSetup, refresh };
  }, [bases, reads, view, selectedKey, refresh]);
}
