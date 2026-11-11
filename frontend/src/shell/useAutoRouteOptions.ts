import { useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ProviderTopology } from '../bridge/generated/providers.gen';
import { AUTO_POOL_ID, autoRouteChoice, poolRouteChoice } from '../bridge/routeModelChoiceClient';
import { subscribeRouteModelInventory } from '../bridge/routeModelInventoryEvents';
import { modelDisplayName } from './modelDisplayName';
import type { RouteAutoView, RouteDeciderStatus } from '../bridge/routePoolsClient';
import type { ComposerModelOption, ComposerModelRowAction } from './composerModelOptionTypes';
import { autoPickerKey } from './modelPickerOrder';
import type { RouteModelChoice } from './routeModelChoice';

export const AUTO_LABEL = 'Auto';
export const AUTO_NEEDS_ACCOUNT = 'Auto needs a provider account: add one in Admin > Providers.';

/** One account route Auto can run on: its Auto choice, or only the route (its model list not read yet). */
export type AutoBase = { readonly key: string; readonly accountId: string; readonly routeId: string; readonly choice?: RouteModelChoice; readonly cause?: string };

type AutoRead = { readonly view?: RouteAutoView; readonly cause?: string };

const baseKey = (choice: RouteModelChoice) =>
  JSON.stringify([choice.account_id, choice.route_instance_id, choice.route_type_id, choice.billing_lane_id, choice.execution_mode]);

/** Auto per account route (Jeff, 2026-11-05: one account, Auto uses it; several, the operator picks the vendor/payer):
 * one base per account route and mode the menu lists a model on, plus the selected Auto's own route, plus every other
 * enabled route of an enabled account (shown disabled until its model list is read). No cross-account mixing. */
export function autoBases(options: readonly ComposerModelOption[], selected: RouteModelChoice | null, view: ProviderTopology | null): AutoBase[] {
  const bases = new Map<string, AutoBase>();
  const add = (choice: RouteModelChoice) => {
    const auto = autoRouteChoice(choice);
    const key = baseKey(auto);
    if (!bases.has(key)) bases.set(key, { key, accountId: auto.account_id, routeId: auto.route_instance_id, choice: auto });
  };
  if (selected?.pool_id === AUTO_POOL_ID && selected.account_id && selected.route_instance_id) add(selected);
  for (const option of options) {
    const choice = option.routeModel;
    if (choice && !choice.pool_id && !choice.explicit_unverified && !option.unavailableReason) add(choice);
  }
  for (const route of view?.routes ?? []) {
    const account = view?.accounts.find((item) => item.account_id === route.account_id);
    if (!account?.enabled || !route.enabled || [...bases.values()].some((base) => base.routeId === route.route_instance_id)) continue;
    bases.set(`route:${route.route_instance_id}`, { key: `route:${route.route_instance_id}`, accountId: route.account_id, routeId: route.route_instance_id,
      cause: route.unavailable_message || 'Auto needs this account’s model list, which has not been read yet.' });
  }
  return [...bases.values()];
}

/** How soon to read an Auto again while something outside the menu can change it: a download in progress (1 s), and,
 * only while that Auto is the selected choice, the decision model not ready (10 s) or ready (30 s, so the memory it holds
 * stays current in the row). A chat on a model never polls. */
function rereadMs(view: RouteAutoView | undefined, selected: boolean): number | undefined {
  if (!view) return undefined;
  if (view.decider.pull?.state === 'running') return 1000;
  if (!selected) return undefined;
  return view.decider.ready ? 30000 : 10000;
}

const downloadSize = (bytes: number) => (bytes >= 1_000_000_000 ? `${(bytes / 1e9).toFixed(1)} GB` : `${Math.floor(bytes / 1_000_000)} MB`);
/** Where the decision model's memory goes, from the host: it is asked to stay loaded (keep_alive -1), so Auto never pays the cold start. */
const residencyText = (decider: RouteDeciderStatus) => (decider.resident_bytes
  ? `The model stays loaded in Ollama, holding ${downloadSize(decider.resident_bytes)} of memory.`
  : `The model loads on the first message, then stays loaded in Ollama (more than its ${downloadSize(decider.download_bytes)} download).`);

function downloadAction(decider: RouteDeciderStatus, start: () => void): ComposerModelRowAction | undefined {
  const pull = decider.pull;
  if (pull?.state === 'running') {
    const done = pull.total_bytes ? ` ${Math.floor(((pull.completed_bytes ?? 0) * 100) / pull.total_bytes)}%` : '';
    return { label: `Downloading ${decider.model}… ${pull.status ?? ''}${done}`.trim(), busy: true, run: () => undefined };
  }
  return decider.can_download ? { label: `Download ${decider.model} (${downloadSize(decider.download_bytes)})`, run: start } : undefined;
}

function levelText(view: RouteAutoView): string {
  return view.pool.members.map((member) => `${member.level ?? '?'} ${modelDisplayName(member.route_model.vendor_model_id)}`).join(' · ');
}

function autoOption(base: AutoBase | null, read: AutoRead | undefined, view: ProviderTopology | null, download: () => void, downloadError: string): ComposerModelOption {
  const account = base ? view?.accounts.find((item) => item.account_id === base.accountId) : undefined;
  const route = base ? view?.routes.find((item) => item.route_instance_id === base.routeId) : undefined;
  const row: ComposerModelOption = { key: base ? autoPickerKey(base.key) : autoPickerKey(''), accountId: base?.accountId ?? AUTO_POOL_ID,
    shortname: account?.label ?? base?.accountId ?? 'No account', routeId: base?.routeId ?? AUTO_POOL_ID,
    routeLabel: route?.label ?? 'Automatic routing', modelId: AUTO_LABEL, label: AUTO_LABEL, mode: base?.choice?.execution_mode,
    routeModel: base?.choice ?? poolRouteChoice(AUTO_POOL_ID),
    // Every Auto member declares effort "auto" (routing.Auto), so the chip says so even before or without a read.
    poolEffort: ['auto'] };
  // Shown, never hidden: an Auto that cannot run says exactly why.
  if (!base) return { ...row, unavailableReason: AUTO_NEEDS_ACCOUNT };
  if (!base.choice) return { ...row, unavailableReason: base.cause };
  if (!read) return { ...row, modelNote: 'Reading this account’s models for Auto…', inventoryStatus: 'reading' };
  if (read.cause || !read.view) return { ...row, unavailableReason: `Auto could not be read: ${read.cause ?? 'no reply'}`, inventoryStatus: 'unavailable' };
  const auto = read.view;
  if (auto.unavailable || auto.pool.members.length === 0) {
    const failed = downloadError ? ` The Download request failed: ${downloadError}.`
      : auto.decider.pull?.state === 'failed' ? ` The last download failed: ${auto.decider.pull.cause ?? 'no cause given'}.` : '';
    return { ...row, unavailableReason: (auto.unavailable || 'Auto has no model to choose from on this account.') + failed,
      detail: auto.decider.selection_why || undefined, rowAction: downloadAction(auto.decider, download) };
  }
  const poolEffort = auto.pool.members.map((member) => member.effort ?? '');
  // The row says what Auto does in a few words (Jeff, 2026-11-10: the menu showed a paragraph here). How it does it
  // is the row's tooltip: the levels, the decision model and why it is the active one, and the memory it holds.
  const decision = auto.decider.selection_why ? `${auto.decider.selection_why} ` : `Decision model: ${auto.decider.model}. `;
  const residency = auto.decider.selection_why && auto.decider.resident_bytes ? 'It stays loaded in Ollama.' : residencyText(auto.decider);
  return { ...row, poolEffort, modelNote: 'Picks a model for each message',
    detail: `A level (0 to 3) is decided for each message, then the cheapest model at or above it runs, cache counted. Levels: ${levelText(auto)}. ${decision}${residency}` };
}

/** The chat menu's Auto rows, one per account route (autoBases). The host builds each (routing.Pools.Auto) from that
 * route's models with Jeff's tier map. Each is re-read when the menu's model list changes (inventoryKey), when a
 * listing reply arrives for its route, when the configuration changes, after Download, and on a timer while
 * something outside the menu can change it. */
export function useAutoRouteOptions(client: HostClient, view: ProviderTopology | null, bases: readonly AutoBase[], selected: RouteModelChoice | null,
  inventoryKey: string): ComposerModelOption[] {
  const choices = bases.filter((base) => base.choice);
  const keys = JSON.stringify(choices.map((base) => base.key));
  const choicesRef = useRef(choices);
  choicesRef.current = choices;
  const selectedKey = selected?.pool_id === AUTO_POOL_ID ? baseKey(autoRouteChoice(selected)) : '';
  const selectedRef = useRef(selectedKey);
  selectedRef.current = selectedKey;
  const [reads, setReads] = useState<ReadonlyMap<string, AutoRead>>(new Map());
  const [nonce, setNonce] = useState(0);
  const [downloadError, setDownloadError] = useState('');
  const revision = view?.config_revision ?? 0;
  useEffect(() => {
    let live = true;
    const timers = new Map<string, ReturnType<typeof setTimeout>>();
    const load = (base: AutoBase) => {
      if (!base.choice) return;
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
    for (const base of choicesRef.current) load(base);
    const stop = subscribeRouteModelInventory((reply) => {
      for (const base of choicesRef.current) if (base.routeId === reply.route_instance_id) load(base);
    });
    return () => { live = false; for (const timer of timers.values()) clearTimeout(timer); stop(); };
  }, [client, keys, revision, inventoryKey, nonce, selectedKey]);
  const download = useMemo(() => () => {
    setDownloadError('');
    void client.routePoolPullDecisionModel()
      .catch((error: unknown) => setDownloadError(error instanceof Error ? error.message : 'host unavailable'))
      .finally(() => setNonce((n) => n + 1));
  }, [client]);
  return useMemo(() => bases.length === 0 ? [autoOption(null, undefined, view, download, downloadError)]
    : bases.map((base) => autoOption(base, reads.get(base.key), view, download, downloadError)),
  // eslint-disable-next-line react-hooks/exhaustive-deps
  [bases, reads, view, download, downloadError]);
}
