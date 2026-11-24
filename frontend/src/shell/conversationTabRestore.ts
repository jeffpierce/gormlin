import type { Dispatch, MutableRefObject, SetStateAction } from 'react';
import type { HostClient, HostReady } from '../bridge/client';
import type { ConversationCatalogEntry } from '../bridge/generated/conversation.gen';
import type { ConversationMutationReply } from '../bridge/conversationClient';
import type { WindowConversationState } from '../bridge/generated/conversationContinuity.gen';
import { bootCoordinate, newController, type ConversationController } from './conversationControllerState';
import { attachEvent, markReady } from './attachTimeline';
import { typedErrorOf } from './transcriptModel';
import type { TabEffectGuard } from './conversationTabRecovery';
import { beginOpenTimings, takeOpenTimings } from './conversationOpenTimings';

export type MembershipIntent = { readonly kind: 'open' | 'close'; readonly id: string };
type Ref<T> = MutableRefObject<T>;
/** Everything the saved-tab restore reads or moves, handed over by useConversationWindowTabs. */
export interface TabRestoreDeps {
  readonly client: HostClient; readonly readyRef: Ref<HostReady | null>;
  readonly current: Ref<Record<string, ConversationController>>;
  readonly write: (update: (items: Record<string, ConversationController>) => Record<string, ConversationController>) => void;
  readonly hydrate: (id: string) => Promise<void>;
  readonly refresh: () => Promise<ConversationCatalogEntry[]>;
  readonly capture: () => TabEffectGuard;
  readonly openMutation: (mutation: ConversationMutationReply, title: string, activate: false, guard: TabEffectGuard) => Promise<void>;
  readonly save: (ids: readonly string[], active: string | null) => void;
  readonly setOrder: (ids: readonly string[]) => void;
  readonly setSettled: Dispatch<SetStateAction<boolean>>;
  readonly setStateError: Dispatch<SetStateAction<string>>;
  readonly setRestoreFailures: Dispatch<SetStateAction<Readonly<Record<string, string>>>>;
  readonly setActiveID: Dispatch<SetStateAction<string | null>>;
  readonly activeID: Ref<string | null>; readonly order: Ref<readonly string[]>;
  readonly selectionEpoch: Ref<number>; readonly membershipIntents: Ref<MembershipIntent[]>;
  readonly desiredActive: Ref<string | null>; readonly stateAvailable: Ref<boolean>; readonly restoring: Ref<boolean>;
}

const fallbackTitle = (id: string) => `Conversation ${id.slice(0, 8)}`;
const since = (start: number) => Math.round(performance.now() - start);

/** Applies membership changes made while the saved state was being read. */
function applyIntents(d: TabRestoreDeps, ids: string[], cursor: number): number {
  const pending = d.membershipIntents.current.slice(cursor);
  for (const intent of pending) {
    if (intent.kind === 'close') {
      const index = ids.indexOf(intent.id);
      if (index >= 0) ids.splice(index, 1);
    } else if (!ids.includes(intent.id)) ids.push(intent.id);
  }
  d.membershipIntents.current.splice(0, d.membershipIntents.current.length);
  return pending.length;
}

/** The catalog only names tabs now: it runs after the open chat has painted, and a failure is logged, not fatal. */
function refreshInBackground(d: TabRestoreDeps): Promise<ConversationCatalogEntry[] | null> {
  return d.refresh().catch((error) => {
    console.warn('conversation.catalog.refresh.failed', typedErrorOf(error)?.code ?? 'unavailable', 'restore',
      'effect: tab titles and conversation list may be stale');
    return null;
  });
}

async function installState(d: TabRestoreDeps, saved: WindowConversationState, epoch: number, guard: TabEffectGuard,
  ready: HostReady, started: number): Promise<void> {
  guard.check();
  d.stateAvailable.current = true; d.setStateError('');
  if (epoch === d.selectionEpoch.current) d.desiredActive.current = saved.active_conversation_id;
  const ids = saved.tabs.map((tab) => tab.conversation_id);
  const intents = applyIntents(d, ids, 0);
  d.setOrder(ids);
  if (intents > 0) d.save(ids, d.desiredActive.current);
  d.setRestoreFailures({});
  const activeSaved = d.desiredActive.current;
  const first = activeSaved !== null && ids.includes(activeSaved) ? activeSaved : null;
  const opened = first === null ? 0 : 1;
  // Every saved tab is in the strip by name now (saved state, then catalog titles). Only the active one is opened;
  // the others stay dormant until clicked, so no transcript the person did not open is read (gormlin:153, gormlin_bugs:167).
  attachEvent(d.client, ready, 'chat.restore.tabs_listed', { tabs: ids.length, opened, ms: since(started) });
  const missing: string[] = [];
  const resumeTab = async (id: string, onResumed?: () => void): Promise<boolean> => {
    guard.check();
    if (!d.order.current.includes(id)) return false;
    try {
      if (d.current.current[id]?.attachment == null) {
        const mutation = await d.client.conversationResume({ conversation_id: id });
        guard.check(); if (!d.order.current.includes(id)) return false;
        onResumed?.();
        await d.openMutation(mutation, d.current.current[id]?.title || fallbackTitle(id), false, guard); guard.check();
      } else {
        onResumed?.();
        if (d.current.current[id]?.hydrated !== true) await d.hydrate(id);
        guard.check();
      }
      d.setRestoreFailures((failures) => { const next = { ...failures }; delete next[id]; return next; });
      return true;
    } catch (error) {
      guard.check();
      // A saved tab whose conversation is gone names nothing: drop it from
      // the saved window instead of reopening it with an error every boot.
      if (typedErrorOf(error)?.code === 'ERR-CONVERSATION-MISSING') { missing.push(id); return false; }
      d.setRestoreFailures((failures) => ({ ...failures,
        [id]: typedErrorOf(error)?.message ?? (error instanceof Error ? error.message : 'Conversation could not be reopened.') }));
      return false;
    }
  };
  if (first !== null) {
    const begun = performance.now();
    let msResume = 0;
    beginOpenTimings(first);
    const ok = await resumeTab(first, () => { msResume = since(begun);
      attachEvent(d.client, ready, 'chat.restore.active_resumed', { ms: since(started) }, first); });
    if (ok && epoch === d.selectionEpoch.current && d.desiredActive.current === first && d.current.current[first]?.attachment) {
      d.activeID.current = first; d.setActiveID(first);
    }
    // ms is the whole open; the split says whether it went to the resume call, the hydrate read or the frame/choice/notice reads.
    attachEvent(d.client, ready, 'chat.restore.active_hydrated', { ok, transcript_messages: d.current.current[first]?.messages.length ?? 0,
      ms: since(begun), ...takeOpenTimings(first, msResume) }, first);
  }
  if (missing.length > 0) {
    const kept = d.order.current.filter((id) => !missing.includes(id));
    missing.forEach((id) => d.membershipIntents.current.push({ kind: 'close', id }));
    d.write((items) => { const next = { ...items }; missing.forEach((id) => { delete next[id]; }); return next; });
    d.setOrder(kept);
    if (d.desiredActive.current !== null && missing.includes(d.desiredActive.current)) d.desiredActive.current = null;
    d.save(kept, d.desiredActive.current);
  }
  d.setSettled(true);
  const active = d.desiredActive.current;
  if (epoch === d.selectionEpoch.current && active && d.current.current[active]?.attachment) {
    d.activeID.current = active; d.setActiveID(active);
  } else if (epoch === d.selectionEpoch.current) {
    d.activeID.current = null; d.setActiveID(null);
  }
  // The catalog only names the dormant tabs and gives them a controller (coordinate, title) for the glyph and the later open.
  const rest = performance.now();
  const rows = await refreshInBackground(d); guard.check();
  if (rows !== null) {
    const byID = new Map(rows.map((row) => [row.conversation_id, row]));
    d.write((items) => {
      const next = { ...items };
      for (const id of d.order.current) {
        const row = byID.get(id);
        if (next[id] === undefined && row) next[id] = newController(row, null, row.title || fallbackTitle(id));
      }
      return next;
    });
  }
  attachEvent(d.client, ready, 'chat.restore.rest_done', { tabs: ids.length, opened, missing: missing.length, ms: since(rest) });
}

/** Reads the window's saved tabs and reopens them, the saved active tab first so it paints before the rest. */
export async function restoreTabs(d: TabRestoreDeps): Promise<void> {
  const guard = d.capture();
  const value = d.readyRef.current;
  if (!value || d.restoring.current) return;
  d.restoring.current = true;
  const epoch = d.selectionEpoch.current;
  const boot = bootCoordinate(value);
  markReady(value);
  const started = performance.now();
  attachEvent(d.client, value, 'chat.restore.started', {
    path: 'window', chat_only: value.chat_only === true,
    host_incarnation: value.host_incarnation ?? null, endpoint_id: value.endpoint?.endpoint_id ?? null,
  });
  d.write((items) => items[boot.conversation_id] === undefined ? { ...items,
    [boot.conversation_id]: newController(boot, value.attachment ?? null, 'Main') } : items);
  d.activeID.current = null; d.setActiveID(null);
  try {
    const saved = await d.client.conversationWindowStateRead();
    guard.check();
    if (saved.initialized) { await installState(d, saved, epoch, guard, value, started); return; }
    d.stateAvailable.current = true;
    const ids = [boot.conversation_id];
    applyIntents(d, ids, 0);
    d.setOrder(ids); d.setSettled(true);
    attachEvent(d.client, value, 'chat.restore.tabs_listed', { tabs: ids.length, opened: value.attachment ? 1 : 0, ms: since(started), fresh_window: true });
    if (epoch === d.selectionEpoch.current) d.desiredActive.current = boot.conversation_id;
    const active = d.desiredActive.current;
    if (active && d.current.current[active]?.attachment) { d.activeID.current = active; d.setActiveID(active); }
    if (value.attachment && ids.includes(boot.conversation_id)) d.save(ids, active);
    if (value.attachment) {
      attachEvent(d.client, value, 'chat.restore.active_resumed', { ms: since(started), fresh_window: true }, boot.conversation_id);
      const begun = performance.now();
      beginOpenTimings(boot.conversation_id);
      // Main still needs its transcript even when an explicit early close removed it from tab membership.
      await d.hydrate(boot.conversation_id);
      attachEvent(d.client, value, 'chat.restore.active_hydrated', { ok: true, fresh_window: true,
        transcript_messages: d.current.current[boot.conversation_id]?.messages.length ?? 0, ms: since(begun),
        ...takeOpenTimings(boot.conversation_id, 0) }, boot.conversation_id);
    }
    const rest = performance.now();
    await refreshInBackground(d);
    attachEvent(d.client, value, 'chat.restore.rest_done', { tabs: ids.length, missing: 0, ms: since(rest), fresh_window: true });
  } catch (error) {
    if (!guard.isCurrent()) return;
    d.stateAvailable.current = false;
    d.setStateError(error instanceof Error ? error.message : 'Saved chat tabs could not be read; the saved state was kept.');
    void d.refresh().catch(() => undefined);
  } finally { d.restoring.current = false; }
}
