import { useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ProviderTopology } from '../bridge/generated/providers.gen';
import { AUTO_POOL_ID, autoRouteChoice, poolRouteChoice } from '../bridge/routeModelChoiceClient';
import { subscribeRouteModelInventory } from '../bridge/routeModelInventoryEvents';
import type { RouteAutoView, RouteDeciderStatus } from '../bridge/routePoolsClient';
import type { ComposerModelOption, ComposerModelRowAction } from './composerModelOptionTypes';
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

/** How soon to read Auto again while something outside this menu can change it: a download in progress (1 s), and,
 * only while Auto is the selected choice, prices not read yet (3 s) or the decision model not ready (10 s: the
 * operator may start, update or fill Ollama). A chat on a specific model never polls the local Ollama. */
function rereadMs(view: RouteAutoView | undefined, autoSelected: boolean): number | undefined {
  if (!view) return undefined;
  if (view.decider.pull?.state === 'running') return 1000;
  if (!autoSelected) return undefined;
  if (view.cause === 'auto_no_priced_models' && view.unavailable?.includes('no_successful_pricing_snapshot')) return 3000;
  return view.decider.ready ? undefined : 10000;
}

function memberText(view: RouteAutoView): string {
  return view.pool.members.map((member) => `${member.role ?? 'efficient'} ${member.route_model.vendor_model_id}`).join(' · ');
}

const megabytes = (bytes: number) => `${Math.floor(bytes / 1_000_000)} MB`;

/** The disabled row's one action: download the pinned decision model, with its progress while it runs. */
function downloadAction(decider: RouteDeciderStatus, start: () => void): ComposerModelRowAction | undefined {
  const pull = decider.pull;
  if (pull?.state === 'running') {
    const done = pull.total_bytes ? ` ${Math.floor(((pull.completed_bytes ?? 0) * 100) / pull.total_bytes)}%` : '';
    return { label: `Downloading ${decider.model}… ${pull.status ?? ''}${done}`.trim(), busy: true, run: () => undefined };
  }
  if (!decider.can_download) return undefined;
  return { label: `Download ${decider.model} (${megabytes(decider.download_bytes)})`, run: start };
}

function autoOption(base: RouteModelChoice | null, read: AutoRead | null, view: ProviderTopology | null, download: () => void,
  downloadError: string): ComposerModelOption {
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
  const auto = read.view;
  if (auto.unavailable || auto.pool.members.length === 0) {
    const failed = downloadError ? ` The Download request failed: ${downloadError}.`
      : auto.decider.pull?.state === 'failed' ? ` The last download failed: ${auto.decider.pull.cause ?? 'no cause given'}.` : '';
    return { ...row, unavailableReason: (auto.unavailable || 'Auto has no model to choose from on this account.') + failed,
      rowAction: downloadAction(auto.decider, download) };
  }
  return { ...row, modelNote: `${auto.decider.model} decides each message: ${memberText(auto)} (by published price)` };
}

/** The chat menu's Auto row for the selected account route. The host builds Auto (routing.Pools.Auto) from that
 * route's models and their published prices, with the decision model's status. It is re-read when the menu's model
 * list for that route changes (inventoryKey: its observation), when a listing reply arrives for the route, when the
 * configuration changes, after the Download action, and on a timer while something outside the menu can change it. */
export function useAutoRouteOption(client: HostClient, view: ProviderTopology | null, selected: RouteModelChoice | null,
  inventoryKey: string): ComposerModelOption {
  const base = autoBase(selected);
  const key = base ? JSON.stringify([base.account_id, base.route_instance_id, base.route_type_id, base.billing_lane_id, base.execution_mode]) : '';
  const baseRef = useRef(base);
  baseRef.current = base;
  const autoSelected = selected?.pool_id === AUTO_POOL_ID;
  const autoSelectedRef = useRef(autoSelected);
  autoSelectedRef.current = autoSelected;
  const [read, setRead] = useState<AutoRead | null>(null);
  const [nonce, setNonce] = useState(0);
  const [downloadError, setDownloadError] = useState('');
  const generation = view?.routes.find((item) => item.route_instance_id === base?.route_instance_id)?.generation ?? 0;
  const revision = view?.config_revision ?? 0;
  useEffect(() => {
    if (!key) return undefined;
    let live = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const load = () => {
      const choice = baseRef.current;
      if (!choice) return;
      if (timer) clearTimeout(timer);
      void client.routePoolAuto(choice).then((auto) => {
        if (!live) return;
        setRead({ key, view: auto });
        const wait = rereadMs(auto, autoSelectedRef.current);
        if (wait !== undefined) timer = setTimeout(load, wait);
      }).catch((error: unknown) => { if (live) setRead({ key, cause: error instanceof Error ? error.message : 'host unavailable' }); });
    };
    load();
    const stop = subscribeRouteModelInventory((reply) => { if (reply.route_instance_id === baseRef.current?.route_instance_id) load(); });
    return () => { live = false; if (timer) clearTimeout(timer); stop(); };
  }, [client, key, generation, revision, inventoryKey, nonce, autoSelected]);
  const download = useMemo(() => () => {
    setDownloadError('');
    void client.routePoolPullDecisionModel()
      .catch((error: unknown) => setDownloadError(error instanceof Error ? error.message : 'host unavailable'))
      .finally(() => setNonce((n) => n + 1));
  }, [client]);
  // eslint-disable-next-line react-hooks/exhaustive-deps
  return useMemo(() => autoOption(base, read?.key === key ? read : null, view, download, downloadError), [key, read, view, selected, download, downloadError]);
}
