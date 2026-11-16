import { useBoardPaneContext } from './boardPaneContext';
import { paneShowing, type BoardPaneId } from './boardPanePlacement';
import { readShellLayout } from './shellLayoutPreferences';

/** Each pane by where it sits in the Board's current layout; with one pane there is nothing to choose. */
function paneChoices(panes: readonly BoardPaneId[]): Record<BoardPaneId, string> {
  if (panes.length < 2) return { board: 'Show on Board', review: 'Show on Board' };
  return readShellLayout().reviewLayout === 'side'
    ? { board: 'Show on Board, left', review: 'Show on Board, right' }
    : { board: 'Show on Board, top', review: 'Show on Board, bottom' };
}

/**
 * The tab menu's way to do what dragging the tab onto a Board pane does, for
 * the keyboard and for anyone who cannot drag. Nothing is offered when the
 * Board has no pane to give (the narrow shell, or a Board that did not render).
 */
export function ChatTabBoardMenuItems({ conversationId, onDone }: { readonly conversationId: string; readonly onDone: () => void }) {
  const panes = useBoardPaneContext();
  if (panes === null || !panes.enabled || panes.panes.length === 0) return null;
  const shownIn = paneShowing(panes.placements, conversationId);
  const choices = paneChoices(panes.panes);
  return <>
    {panes.panes.filter((pane) => pane !== shownIn).map((pane) => <button key={pane} type="button" role="menuitem" className="target-size"
      onClick={() => { onDone(); panes.place(pane, conversationId, 'menu'); }}>{choices[pane]}</button>)}
    {shownIn !== undefined && <button type="button" role="menuitem" className="target-size"
      onClick={() => { onDone(); panes.giveBack(shownIn, 'menu'); }}>Take off Board</button>}
  </>;
}
