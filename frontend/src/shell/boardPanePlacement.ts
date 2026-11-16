/**
 * Which open conversation each Board pane shows in place of its own content.
 *
 * The Board has two panes: the run view ("board") and the "What changes"
 * review region ("review"), which is present only while the Board layout is
 * stacked or side by side. A pane shows at most one conversation, and a
 * conversation is shown in at most one pane: showing it in a second pane moves
 * it there. Nothing about the conversation is copied; the pane holds its id.
 */
export type BoardPaneId = 'board' | 'review';
export const BOARD_PANES: readonly BoardPaneId[] = ['board', 'review'];
export type BoardPanePlacements = Readonly<Partial<Record<BoardPaneId, string>>>;
export const NO_PLACEMENTS: BoardPanePlacements = Object.freeze({});

export type PlaceDecision = 'placed' | 'replaced' | 'moved' | 'unchanged';
export interface PlaceResult {
  readonly placements: BoardPanePlacements;
  readonly decision: PlaceDecision;
  /** The conversation the pane showed before, when the placement replaced one. */
  readonly replaced?: string;
  /** The pane the conversation left, when the placement moved it. */
  readonly movedFrom?: BoardPaneId;
}

const MAX_ID_LENGTH = 128;
const validId = (value: unknown): value is string => typeof value === 'string' && value.length > 0 && value.length <= MAX_ID_LENGTH;

export function paneShowing(placements: BoardPanePlacements, conversationId: string): BoardPaneId | undefined {
  return BOARD_PANES.find((pane) => placements[pane] === conversationId);
}

/** Shows the conversation in the pane, replacing what the pane showed and leaving any other pane it was in. */
export function placeOnPane(placements: BoardPanePlacements, pane: BoardPaneId, conversationId: string): PlaceResult {
  if (placements[pane] === conversationId) return { placements, decision: 'unchanged' };
  const movedFrom = paneShowing(placements, conversationId);
  const replaced = placements[pane];
  const next: Partial<Record<BoardPaneId, string>> = { ...placements, [pane]: conversationId };
  if (movedFrom !== undefined) delete next[movedFrom];
  return { placements: next, decision: movedFrom !== undefined ? 'moved' : replaced !== undefined ? 'replaced' : 'placed',
    ...(replaced === undefined ? {} : { replaced }), ...(movedFrom === undefined ? {} : { movedFrom }) };
}

/** Gives the pane back to its own content; the conversation it showed is returned for the receipt. */
export function giveBackPane(placements: BoardPanePlacements, pane: BoardPaneId): { readonly placements: BoardPanePlacements; readonly conversationId?: string } {
  const conversationId = placements[pane];
  if (conversationId === undefined) return { placements };
  const next: Partial<Record<BoardPaneId, string>> = { ...placements };
  delete next[pane];
  return { placements: next, conversationId };
}

export interface RemovedPlacement { readonly pane: BoardPaneId; readonly conversationId: string }

/**
 * A pane shows only a conversation that is open in the window. Archive and
 * delete close a conversation's tab, as Close tab does, so every one of them
 * gives the pane back. `open` is null until the window's saved tabs have been
 * restored; nothing is given back before then, so a restart keeps placements.
 */
export function dropClosedConversations(placements: BoardPanePlacements, open: ReadonlySet<string> | null): { readonly placements: BoardPanePlacements; readonly removed: readonly RemovedPlacement[] } {
  if (open === null) return { placements, removed: [] };
  const removed = BOARD_PANES.flatMap((pane) => {
    const conversationId = placements[pane];
    return conversationId !== undefined && !open.has(conversationId) ? [{ pane, conversationId }] : [];
  });
  if (removed.length === 0) return { placements, removed };
  const next: Partial<Record<BoardPaneId, string>> = { ...placements };
  for (const item of removed) delete next[item.pane];
  return { placements: next, removed };
}

/** Reads placements from the saved layout; anything unrecognised is left out, and a conversation saved twice keeps the first pane. */
export function readBoardPanePlacements(raw: unknown): BoardPanePlacements {
  if (typeof raw !== 'object' || raw === null || Array.isArray(raw)) return NO_PLACEMENTS;
  const saved = raw as Record<string, unknown>;
  const next: Partial<Record<BoardPaneId, string>> = {};
  for (const pane of BOARD_PANES) {
    const value = saved[pane];
    if (validId(value) && !Object.values(next).includes(value)) next[pane] = value;
  }
  return next;
}
