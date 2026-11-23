import type { ComposerOperationState } from './composerTypes';
import { hasActiveConversationWork, type ConversationController, type TabSignal } from './conversationControllerState';

/** What an inactive chat tab shows: work still running, a turn waiting on the
 * operator, or an unseen outcome. A tab with none of these shows the idle glyph. */
export type ChatTabState = 'working' | 'waiting' | 'failed' | 'finished';

export type OperationStates = ReadonlyMap<string, ComposerOperationState>;

export function operationStates(item: ConversationController): Map<string, ComposerOperationState> {
  return new Map(item.operations.map((op) => [op.operationId ?? `request:${op.requestId}`, op.state]));
}

/** A transition observed after the tab's baseline. A turn that started and
 * settled between two polls appears for the first time already settled; it
 * still happened while the tab was in the background. Cancelled and
 * interrupted states are not outcomes to announce. */
export function signalFor(previous: ComposerOperationState | undefined, next: ComposerOperationState): TabSignal | null {
  if (previous === next) return null;
  switch (next) {
    case 'completed': return 'finished';
    case 'failed': return 'failed';
    case 'held': return 'waiting';
    default: return null;
  }
}

const rank: Record<TabSignal, number> = { finished: 1, waiting: 2, failed: 3 };

export function strongerSignal(a: TabSignal | null, b: TabSignal | null): TabSignal | null {
  if (a === null) return b;
  if (b === null) return a;
  return rank[b] > rank[a] ? b : a;
}

/**
 * The one place a tab's glyph is decided, for an opened tab and a dormant one (named in the strip, never opened
 * this session). A tab with no controller yet has no glyph. A host-pushed per-conversation turn-state topic would
 * plug in here, in dormantTabState, and nowhere else.
 */
export function chatTabState(item: ConversationController | null | undefined): ChatTabState | null {
  if (!item) return null;
  return item.hydrated ? openTabState(item) : dormantTabState(item);
}

/**
 * A tab nobody opened has no frames, so its glyph comes only from what the host already pushes: global-work
 * liveOperations (queued/running/cancelling = working, operator_wait = waiting) plus any outcome signal seen while
 * the tab was open. It cannot show finished/failed for a turn that ended while it was dormant: global work lists
 * active work only, and the turn's outcome lives in the transcript this tab has not loaded.
 */
function dormantTabState(item: ConversationController): ChatTabState | null {
  if (item.liveOperations.some((op) => op.state === 'operator_wait')) return 'waiting';
  if (item.signal === 'failed') return 'failed';
  if (item.liveOperations.length > 0) return 'working';
  if (item.signal === 'finished' || item.signal === 'waiting') return 'finished';
  return null;
}

/** A live wait outranks everything, an unseen failure outranks running work, and a finished turn shows once nothing else is happening. */
function openTabState(item: ConversationController): ChatTabState | null {
  // Same proof as Stop: a held turn waits only while the host reports it.
  const operatorWaits = new Set(item.liveOperations.filter((op) => op.state === 'operator_wait').map((op) => op.operation_id));
  if (item.operations.some((op) => op.state === 'held' && op.operationId !== null && operatorWaits.has(op.operationId))) return 'waiting';
  if (item.signal === 'failed') return 'failed';
  if (hasActiveConversationWork(item)) return 'working';
  if (item.signal === 'finished' || item.signal === 'waiting') return 'finished';
  return null;
}

export function chatTabStateWord(state: ChatTabState): string {
  switch (state) {
    case 'working': return 'working';
    case 'waiting': return 'waiting for you';
    case 'failed': return 'failed';
    case 'finished': return 'finished';
  }
}

export function signalAnnouncement(title: string, signal: TabSignal): string {
  const name = title.replace(/ · Main$/, '') || 'A conversation';
  switch (signal) {
    case 'finished': return `${name} finished in a background tab.`;
    case 'failed': return `${name} failed in a background tab.`;
    case 'waiting': return `${name} is waiting for you in a background tab.`;
  }
}
