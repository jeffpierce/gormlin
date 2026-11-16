import type { RowMenuChoice } from '../primitives/menu/rowMenuTypes';

export type RunRowMenuKey = 'open_run' | 'open_parent' | 'copy_run_id' | 'stop_run';

export interface RunRowFacts {
  readonly runId: string;
  /** The run is already open here, so Open run would do nothing. */
  readonly open: boolean;
  /** The parent conversation, when this surface can open conversations. */
  readonly parentConversationId?: string;
  /** The surface's own Stop for this run is available now (same rule as its button). */
  readonly canStop: boolean;
}

/** A run's menu (Jobs run list, Board stuck-run card): open it, its parent conversation, its id, and Stop when the surface's Stop applies. */
export function runRowMenu(facts: RunRowFacts): RowMenuChoice<RunRowMenuKey>[] {
  const items: RowMenuChoice<RunRowMenuKey>[] = [];
  if (!facts.open) items.push({ key: 'open_run', label: 'Open run', group: 'open', actedOn: facts.runId });
  if (facts.parentConversationId) items.push({ key: 'open_parent', label: 'Open parent conversation', group: 'open', actedOn: facts.parentConversationId });
  items.push({ key: 'copy_run_id', label: 'Copy run ID', group: 'copy', actedOn: facts.runId });
  if (facts.canStop) items.push({ key: 'stop_run', label: 'Stop run', group: 'danger', actedOn: facts.runId });
  return items;
}

export type ParkMenuKey = 'raise' | 'send_once' | 'open_conversation' | 'copy_id' | 'cancel';

export interface ParkFacts {
  readonly parkId: string;
  readonly state: string;
  /** A ruling is in flight or retained; the card's buttons are disabled meanwhile. */
  readonly locked: boolean;
  /** The card shows a ceiling that can be raised. */
  readonly raisable: boolean;
  readonly conversationId?: string;
}

/** A pending ceiling ruling's menu, with the card's own rules: raise and send once while parked, cancel while parked or ready. */
export function parkMenu(facts: ParkFacts): RowMenuChoice<ParkMenuKey>[] {
  const items: RowMenuChoice<ParkMenuKey>[] = [];
  const parked = facts.state === 'parked';
  if (parked && facts.raisable && !facts.locked) items.push({ key: 'raise', label: 'Raise the ceiling…', group: 'act', actedOn: facts.parkId });
  if (parked && !facts.locked) items.push({ key: 'send_once', label: 'Send once', group: 'act', actedOn: facts.parkId });
  if (facts.conversationId) items.push({ key: 'open_conversation', label: 'Open conversation', group: 'open', actedOn: facts.conversationId });
  items.push({ key: 'copy_id', label: 'Copy ruling ID', group: 'copy', actedOn: facts.parkId });
  if ((parked || facts.state === 'ready') && !facts.locked) items.push({ key: 'cancel', label: 'Cancel request', group: 'danger', actedOn: facts.parkId });
  return items;
}
