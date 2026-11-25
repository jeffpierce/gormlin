import { useCallback, useRef } from 'react';
import type { HostClient, HostReady } from '../bridge/client';
import { ReconnectFailure, type RecoveryContext } from '../bridge/reconnectController';
import { typedErrorOf } from './transcriptModel';
import { SchemaStateChanged } from '../bridge/generated/stateChanged.gen';
import { isFullReadyUpgrade } from './desktopHostReady';
import { markAttached, reportConnectTiming } from '../bridge/connectTiming';
import { afterPaint } from './viewerResume';
export type RecoveryView = 'board' | 'jobs' | 'admin';
export type RefreshVisibleView = (epoch: number, context: RecoveryContext) => Promise<void>;
/** B12 supplies all three readers and the current mounted/visible set.
 * Readers fence local effects after awaits, reject required read failures and
 * drain dirty reads. Wrapping a failure-swallowing API does not meet this contract.
 * readyForEpoch returns HostReady captured by the exact connection.ready attempt;
 * reject mismatched/absent epochs, never substitute an unqualified lastReady().
 */
export interface HostViewRecovery {
  readyForEpoch(epoch: number, context: RecoveryContext): Promise<{ epoch: number; hostIncarnation: string; ready: HostReady }>;
  mountedViews(): readonly RecoveryView[];
  refresh: Record<RecoveryView, RefreshVisibleView>;
}
async function waitForFullReady(client: HostClient, early: HostReady, context: RecoveryContext): Promise<HostReady> {
  let unsubscribe = () => {};
  let abort = () => {};
  try {
    return await new Promise<HostReady>((resolve, reject) => {
      abort = () => reject(new ReconnectFailure('transient', 'Connection expired before full host readiness.'));
      const ready = () => {
        if (context.signal.aborted || !context.isCurrent()) { abort(); return; }
        const current = client.lastReady();
        if (isFullReadyUpgrade(early, current)) resolve(current);
      };
      context.signal.addEventListener('abort', abort, { once: true });
      unsubscribe = client.subscribeHostReady(ready);
      ready();
    });
  } finally {
    context.signal.removeEventListener('abort', abort);
    unsubscribe();
  }
}

const causeOf = (error: unknown): string => error instanceof ReconnectFailure ? error.kind : typedErrorOf(error)?.code ?? 'required-read-failed';

export function useHostConnection(options: {
  client: HostClient; views?: HostViewRecovery;
  installReady(ready: HostReady): void;
  prepareRecovery(context: RecoveryContext): void;
  recoverTabs(context: RecoveryContext): Promise<void>;
  /** Saves the tab list and settles the strip; runs after the chat has painted, beside the other reads. */
  finishTabs?(context: RecoveryContext): Promise<void>;
  refreshCatalog(context: RecoveryContext): Promise<unknown>;
  finishRecovery(): void;
  drainJournal(context: RecoveryContext): Promise<void>;
}) {
  const latest = useRef(options); latest.current = options;
  const refreshViews = useCallback(async (epoch: number, context: RecoveryContext): Promise<void> => {
    const check = () => {
      if (epoch !== context.epoch || context.signal.aborted || !context.isCurrent())
        throw new ReconnectFailure('transient', 'View recovery epoch expired.');
    };
    check();
    const owner = latest.current, views = owner.views;
    if (!views || ['board', 'jobs', 'admin'].some(name => typeof views.refresh[name as RecoveryView] !== 'function'))
      throw new ReconnectFailure('protocol', 'Required visible-view recovery readers are not installed.');
    let dirty = 0;
    const stop = owner.client.subscribeEvents(event => { if (event.schema_version === SchemaStateChanged) dirty++; });
    let stage = 'ready';
    try {
      const captured = await views.readyForEpoch(epoch, context); check();
      if (captured.epoch !== epoch || captured.hostIncarnation !== context.hostIncarnation)
        throw new ReconnectFailure('protocol', 'Recovery HostReady identity mismatched.');
      const ready = captured.ready;
      if (!ready.endpoint?.endpoint_id) throw new ReconnectFailure('protocol', 'Recovery HostReady has no endpoint.');
      owner.installReady(ready);
      owner.prepareRecovery(context);
      // The chat attaches first (full hydrate or a resume from the cursor); everything else waits for it to paint.
      stage = 'tabs'; await owner.recoverTabs(context); check();
      markAttached(epoch);
      stage = 'paint'; await afterPaint(); check();
      reportConnectTiming(owner.client, epoch);
      let finish = owner.finishTabs;
      if (ready.chat_only) {
        // The chat-only host cannot answer model-choice reads yet: the tab list is saved before waiting for the full host.
        stage = 'window-state'; await finish?.(context); check(); finish = undefined;
        stage = 'full-ready';
        const full = await waitForFullReady(owner.client, ready, context);
        check();
        owner.installReady(full);
      }
      let observed: number, mounted: string;
      do {
        observed = dirty;
        const names = [...new Set(views.mountedViews())]; mounted = names.join(',');
        // Model choice and notices (the journal drain), the saved tab list, the catalog and every mounted view read
        // in parallel. Each one that fails is logged with its stage; the first failure fails the recovery.
        const reads: Array<[string, () => Promise<unknown>]> = [['journal', () => owner.drainJournal(context)],
          ['catalog', () => owner.refreshCatalog(context)], ...names.map((name): [string, () => Promise<unknown>] =>
            [name, () => views.refresh[name](epoch, context)])];
        // finish is taken out before the reads start: the closure runs later, when it would read undefined.
        const saveTabs = finish; finish = undefined;
        if (saveTabs) reads.push(['window-state', () => saveTabs(context)]);
        const results = await Promise.allSettled(reads.map(([, read]) => read()));
        const failures = results.flatMap((result, index) => result.status === 'rejected' ? [{ stage: reads[index][0], error: result.reason }] : []);
        for (const failed of failures.slice(1)) console.warn('host.views.recovery_failed', { epoch, stage: failed.stage, cause: causeOf(failed.error) });
        if (failures.length > 0) { stage = failures[0].stage; throw failures[0].error; }
        check();
      } while (observed !== dirty || mounted !== [...new Set(views.mountedViews())].join(','));
      check(); owner.finishRecovery();
      console.info('host.views.recovered', { epoch, hostIncarnation: context.hostIncarnation });
    } catch (error) {
      console.warn('host.views.recovery_failed', { epoch, stage, cause: causeOf(error) });
      throw error;
    } finally { stop(); }
  }, []);
  return { refreshViews };
}
