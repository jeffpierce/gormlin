import type { DAGHoldSnapshot, DAGTaskSnapshot } from '../bridge/generated/dag.gen';
import type { RowMenuChoice } from '../primitives/menu/rowMenuTypes';

export type HoldMenuKey = 'reply' | 'approve' | 'show_run' | 'open_conversation' | 'copy_hold_id' | 'cancel_task';

const activeHold = (hold: DAGHoldSnapshot): boolean => hold.state === 'open' || hold.state === 'ruled' || hold.state === 'cancel_requested';

export interface HoldFacts {
  readonly hold: DAGHoldSnapshot;
  /** A ruling is in flight or retained, or the hold's read is not current; the card's buttons are disabled meanwhile. */
  readonly locked: boolean;
  readonly canShowRun: boolean;
  readonly canOpenConversation: boolean;
}

/** A worker hold's menu: the rulings its card offers right now, its run and worker conversation, and its id. */
export function holdMenu({ hold, locked, canShowRun, canOpenConversation }: HoldFacts): RowMenuChoice<HoldMenuKey>[] {
  const items: RowMenuChoice<HoldMenuKey>[] = [];
  if (hold.can_reply && !locked) items.push({ key: 'reply', label: 'Reply to worker…', group: 'act', actedOn: hold.hold_id });
  if (activeHold(hold) && hold.proposal?.proposal_id && hold.can_approve && !locked) items.push({ key: 'approve', label: 'Approve as proposed', group: 'act', actedOn: hold.hold_id });
  if (canShowRun) items.push({ key: 'show_run', label: 'Show run details', group: 'open', actedOn: hold.run_id });
  if (canOpenConversation && hold.child.conversation_id) items.push({ key: 'open_conversation', label: 'Open worker conversation', group: 'open', actedOn: hold.child.conversation_id });
  items.push({ key: 'copy_hold_id', label: 'Copy hold ID', group: 'copy', actedOn: hold.hold_id });
  if (hold.can_cancel && !locked) items.push({ key: 'cancel_task', label: 'Cancel task', group: 'danger', actedOn: hold.task_id });
  return items;
}

/** A review hold's keys: accept_anyway, retry_at:<choice id>, copy_task_id, cancel_task. */
export type ReviewHoldMenuKey = string;

/** A review hold's menu: the rulings the host lists for it (one Retry per offered choice) and the task's id. */
export function reviewHoldMenu(task: DAGTaskSnapshot, busy: boolean): RowMenuChoice<ReviewHoldMenuKey>[] {
  const hold = task.review_hold;
  if (!hold) return [];
  const items: RowMenuChoice[] = [];
  const ready = !busy && Boolean(task.current_attempt_id);
  if (ready && hold.actions.includes('accept_anyway')) items.push({ key: 'accept_anyway', label: 'Accept anyway', group: 'act', actedOn: task.task_id });
  if (ready && hold.actions.includes('retry_at')) for (const choice of hold.retry_choices) items.push({ key: `retry_at:${choice.id}`, label: `Retry at ${choice.label}`, group: 'act', actedOn: task.task_id });
  items.push({ key: 'copy_task_id', label: 'Copy task ID', group: 'copy', actedOn: task.task_id });
  if (ready && hold.actions.includes('cancel_task')) items.push({ key: 'cancel_task', label: 'Cancel task', group: 'danger', actedOn: task.task_id });
  return items;
}
